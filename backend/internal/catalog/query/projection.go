package query

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
)

var categories = [...]string{
	"gpu", "memory", "cpu", "motherboard", "cooling", "storage",
	"case", "psu", "sound", "accessories", "peripherals",
}

const baseCategoryCount = 8

func BaseCategories() []string {
	return slices.Clone(categories[:baseCategoryCount])
}

func Categories() []string {
	return slices.Clone(categories[:])
}

func ValidCategory(category string) bool {
	return slices.Contains(categories[:], category)
}

// CityOffer describes confirmed stock in one city. A nil price leaves that city's
// price unconfirmed even if the general offer has a price.
type CityOffer struct {
	CityID   string `json:"cityId"`
	PriceKzt *int64 `json:"priceKzt"`
}

// Projection carries one already admitted SKU and its published offer data.
// CityOffers contains only cities with confirmed stock. Their IDs must be in the
// future snapshot's Cities. Set StockComplete only when nationwide observations
// can establish a sellout.
type Projection struct {
	SKU              string              `json:"-"`
	Category         string              `json:"-"`
	Title            string              `json:"title"`
	ManufacturerCode *string             `json:"manufacturerCode"`
	URL              string              `json:"url"`
	Images           []string            `json:"images"`
	PriceKzt         *int64              `json:"priceKzt"`
	CityOffers       []CityOffer         `json:"cityOffers"`
	StockComplete    bool                `json:"stockComplete"`
	SoldOut          bool                `json:"soldOut,omitzero"`
	EstimateOnly     bool                `json:"estimateOnly,omitzero"`
	ReviewRequired bool `json:"reviewRequired,omitzero"`
	Specs map[string]string `json:"specs,omitempty"`
	ObservedAt       time.Time           `json:"observedAt"`
	Facets           map[string][]string `json:"facets"`
}

var ErrVersionExists = errors.New("catalog version already exists")

// ReadProjections reads the complete private projection for a known version.
func ReadProjections(app core.App, version string) (map[string]*Projection, error) {
	rows, err := app.FindRecordsByFilter(collectionName, "version = {:version}", "sku", 0, 0, dbx.Params{"version": version})
	if err != nil {
		return nil, err
	}
	products := make(map[string]*Projection, len(rows))
	for _, row := range rows {
		product := &Projection{SKU: row.GetString("sku"), Category: row.GetString("category")}
		if err := row.UnmarshalJSONField("product", product); err != nil {
			return nil, err
		}
		products[product.SKU] = product
	}
	return products, nil
}

// MissingSKU returns the first published SKU and category absent from a candidate.
// Compare the stored projections so older versions without a release ledger are covered.
func MissingSKU(app core.App, previous, candidate string) (string, error) {
	var sku string
	err := app.DB().NewQuery("SELECT old.sku FROM " + collectionName + " AS old " +
		"WHERE old.version = {:previous} AND NOT EXISTS (" +
		"SELECT 1 FROM " + collectionName + " AS next " +
		"WHERE next.version = {:candidate} AND next.sku = old.sku AND next.category = old.category" +
		") ORDER BY old.sku LIMIT 1").
		Bind(dbx.Params{"previous": previous, "candidate": candidate}).Row(&sku)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return sku, err
}

// StageVersion inserts a complete read projection for a new version. The caller
// separately switches index.PublishedID to that version after validating the
// import. Keep earlier projections for in-flight reads and rollback. When using
// an existing PocketBase transaction, return any error to its caller to roll it back.
func StageVersion(app core.App, version string, products []Projection) error {
	if strings.TrimSpace(version) == "" || len(products) == 0 {
		return errors.New("catalog projection requires a version and at least one product")
	}
	skus := make(map[string]struct{}, len(products))
	for _, product := range products {
		if _, exists := skus[product.SKU]; exists {
			return fmt.Errorf("duplicate catalog SKU %q", product.SKU)
		}
		skus[product.SKU] = struct{}{}
		if err := validateProjection(product); err != nil {
			return fmt.Errorf("invalid catalog projection for SKU %q: %w", product.SKU, err)
		}
	}

	return app.RunInTransaction(func(tx core.App) error {
		published, err := index.ReadPublished(tx)
		if err != nil && !errors.Is(err, index.ErrNotPublished) {
			return err
		}
		if published.Version == version {
			return fmt.Errorf("%w: %q", ErrVersionExists, version)
		}

		collection, err := tx.FindCollectionByNameOrId(collectionName)
		if err != nil {
			return err
		}
		_, err = tx.FindFirstRecordByFilter(collection, "version = {:version}", dbx.Params{"version": version})
		if err == nil {
			return fmt.Errorf("%w: %q", ErrVersionExists, version)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		for _, product := range products {
			record := core.NewRecord(collection)
			record.Set("version", version)
			record.Set("sku", product.SKU)
			record.Set("category", product.Category)
			record.Set("product", product)
			if err := tx.Save(record); err != nil {
				return fmt.Errorf("stage catalog version %q SKU %q: %w", version, product.SKU, err)
			}
		}
		return nil
	})
}

func validateProjection(product Projection) error {
	if strings.TrimSpace(product.SKU) == "" || !ValidCategory(product.Category) ||
		strings.TrimSpace(product.Title) == "" || product.ObservedAt.IsZero() {
		return errors.New("SKU, category, title and observation time are required")
	}
	if !validURL(product.URL) {
		return errors.New("invalid product URL")
	}
	if !validPrice(product.PriceKzt) {
		return errors.New("invalid offer price")
	}
	cityIDs := make(map[string]struct{}, len(product.CityOffers))
	for _, city := range product.CityOffers {
		if strings.TrimSpace(city.CityID) == "" || !validPrice(city.PriceKzt) {
			return errors.New("invalid city offer")
		}
		if _, exists := cityIDs[city.CityID]; exists {
			return errors.New("duplicate city offer")
		}
		cityIDs[city.CityID] = struct{}{}
	}
	for _, image := range product.Images {
		if !validURL(image) {
			return errors.New("invalid image URL")
		}
	}
	for id, values := range product.Facets {
		if strings.TrimSpace(id) == "" {
			return errors.New("empty facet ID")
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("empty value for facet %q", id)
			}
		}
	}
	return nil
}

func validURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func validPrice(price *int64) bool {
	const maxSafeJSONInteger = 1<<53 - 1
	return price == nil || (*price >= 0 && *price <= maxSafeJSONInteger)
}
