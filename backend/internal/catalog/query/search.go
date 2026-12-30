package query

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
)

const (
	PriceAsc  = "priceAsc"
	PriceDesc = "priceDesc"
)

var (
	ErrInvalidCategory = errors.New("unknown catalog category")
	ErrUnknownCity     = errors.New("unknown catalog city")
	ErrInvalidCursor   = errors.New("cursor does not match the catalog query")
	ErrCatalogChanged  = errors.New("catalog cursor version is no longer published")
)

type Criteria struct {
	Category        string
	CityID          string
	Text            string
	Filters         map[string][]string
	Sort            string
	Limit           int
	PurchasableOnly bool
}

type Facet struct {
	ID     string   `json:"id"`
	Values []string `json:"values"`
}

type Page struct {
	Items      []Product
	Filters    []Facet
	NextCursor *string
}

type cursor struct {
	Version  string
	Scope    string
	AfterSKU string
}

// Search reads only the requested version and category. The HTTP entry point
// supplies the version read from the published pointer.
func Search(app core.App, snapshot index.Snapshot, criteria Criteria, token string) (Page, error) {
	if criteria.Limit < 1 {
		return Page{}, errors.New("catalog page limit must be positive")
	}
	criteria.Text = strings.ToLower(strings.TrimSpace(criteria.Text))
	criteria.Filters = normalizeFilters(criteria.Filters)
	scope, err := cursorScope(criteria)
	if err != nil {
		return Page{}, err
	}
	afterSKU, err := readCursor(token, snapshot.Version, scope)
	if err != nil {
		return Page{}, err
	}

	if !ValidCategory(criteria.Category) {
		return Page{}, ErrInvalidCategory
	}
	if criteria.CityID != "" && !slices.ContainsFunc(snapshot.Cities, func(city index.City) bool {
		return city.ID == criteria.CityID
	}) {
		return Page{}, ErrUnknownCity
	}

	// Search only needs the stored projection. Avoid building a PocketBase
	// record with collection metadata and field values for every matching SKU.
	var rows []struct {
		ID      string `db:"id"`
		SKU     string `db:"sku"`
		Product string `db:"product"`
	}
	err = app.RecordQuery(collectionName).Select("id", "sku", "product").
		Where(dbx.HashExp{"version": snapshot.Version, "category": criteria.Category}).
		All(&rows)
	if err != nil {
		return Page{}, fmt.Errorf("read catalog projections: %w", err)
	}
	items := make([]Product, 0)
	facets := make(map[string]map[string]struct{})
	for _, row := range rows {
		product := Projection{SKU: row.SKU, Category: criteria.Category}
		if err := json.Unmarshal([]byte(row.Product), &product); err != nil {
			return Page{}, fmt.Errorf("decode catalog projection %q: %w", row.ID, err)
		}
		if !product.matchesText(criteria.Text) {
			continue
		}
		// Keep the options from the text search when choices are selected.
		for id, values := range product.Facets {
			for _, value := range values {
				if facets[id] == nil {
					facets[id] = make(map[string]struct{})
				}
				facets[id][value] = struct{}{}
			}
		}
		if product.matchesFilters(criteria.Filters) {
			item := product.forCity(criteria.CityID)
			if !criteria.PurchasableOnly || item.Selectable {
				items = append(items, item)
			}
		}
	}
	slices.SortFunc(items, func(a, b Product) int { return compareProducts(a, b, criteria.Sort) })
	if afterSKU != "" {
		position := slices.IndexFunc(items, func(item Product) bool { return item.SKU == afterSKU })
		if position == -1 {
			return Page{}, ErrInvalidCursor
		}
		items = items[position+1:]
	}

	page := Page{Items: items, Filters: sortedFacets(facets)}
	if len(items) > criteria.Limit {
		page.Items = items[:criteria.Limit]
		next, err := json.Marshal(cursor{Version: snapshot.Version, Scope: scope, AfterSKU: page.Items[len(page.Items)-1].SKU})
		if err != nil {
			return Page{}, err
		}
		token := base64.RawURLEncoding.EncodeToString(next)
		page.NextCursor = &token
	}
	return page, nil
}

func compareProducts(a, b Product, sort string) int {
	if sort != "" {
		switch {
		case a.PriceKzt == nil && b.PriceKzt != nil:
			return 1
		case a.PriceKzt != nil && b.PriceKzt == nil:
			return -1
		case a.PriceKzt != nil && b.PriceKzt != nil:
			order := cmp.Compare(*a.PriceKzt, *b.PriceKzt)
			if order != 0 {
				if sort == PriceDesc {
					return -order
				}
				return order
			}
		}
	}
	return cmp.Compare(a.SKU, b.SKU)
}

func (product Projection) matchesText(text string) bool {
	code := ""
	if product.ManufacturerCode != nil {
		code = *product.ManufacturerCode
	}
	return strings.Contains(strings.ToLower(product.SKU), text) ||
		strings.Contains(strings.ToLower(product.Title), text) ||
		strings.Contains(strings.ToLower(code), text)
}

func (product Projection) matchesFilters(filters map[string][]string) bool {
	for id, wanted := range filters {
		if !slices.ContainsFunc(product.Facets[id], func(value string) bool { return slices.Contains(wanted, value) }) {
			return false
		}
	}
	return true
}

func normalizeFilters(filters map[string][]string) map[string][]string {
	normalized := make(map[string][]string)
	for id, values := range filters {
		if len(values) > 0 {
			values := slices.Clone(values)
			slices.Sort(values)
			normalized[id] = slices.Compact(values)
		}
	}
	return normalized
}

func sortedFacets(facets map[string]map[string]struct{}) []Facet {
	result := make([]Facet, 0, len(facets))
	for id, values := range facets {
		facet := Facet{ID: id, Values: make([]string, 0, len(values))}
		for value := range values {
			facet.Values = append(facet.Values, value)
		}
		slices.Sort(facet.Values)
		result = append(result, facet)
	}
	slices.SortFunc(result, func(a, b Facet) int { return cmp.Compare(a.ID, b.ID) })
	return result
}

func cursorScope(criteria Criteria) (string, error) {
	encoded, err := json.Marshal(criteria)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

func readCursor(token, version, scope string) (string, error) {
	if token == "" {
		return "", nil
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", ErrInvalidCursor
	}
	var decoded cursor
	if err := json.Unmarshal(data, &decoded); err != nil || decoded.Version == "" ||
		decoded.Scope == "" || decoded.AfterSKU == "" {
		return "", ErrInvalidCursor
	}
	if decoded.Version != version {
		return "", ErrCatalogChanged
	}
	if decoded.Scope != scope {
		return "", ErrInvalidCursor
	}
	return decoded.AfterSKU, nil
}
