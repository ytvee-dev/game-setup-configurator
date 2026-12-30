package publish

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

const estimateValidity = 24 * time.Hour

type estimateObservation struct {
	SKU               string `json:"sku"`
	Category          string `json:"category"`
	URL               string `json:"url"`
	UID               string `json:"uid"`
	RetailerProductID string `json:"retailerProductId"`
	ManufacturerCode  string `json:"manufacturerCode"`
	Brand             string `json:"brand"`
	Variant           string `json:"variant"`
	PriceKzt          *int64 `json:"priceKzt"`
	PriceEvidence     struct {
		Type               string    `json:"type"`
		Currency           string    `json:"currency"`
		AvailabilitySignal string    `json:"availabilitySignal"`
		RawSHA256          string    `json:"rawSha256"`
		PreviousPriceKzt   *int64    `json:"previousPriceKzt"`
		PreviousObservedAt time.Time `json:"previousObservedAt"`
	} `json:"priceEvidence"`
}

func estimateJob(app core.App, run string) (*core.Record, error) {
	if !strings.HasPrefix(run, store.RetailerAuditPrefix) {
		return nil, ErrPublicationChanged
	}
	job, err := app.FindFirstRecordByData(store.JobsCollection, "runId", run)
	if err != nil {
		return nil, err
	}
	if job.GetString("state") != "staged" || job.GetString("workerId") != "retailer-audit" ||
		job.GetString("source") != string(store.WhiteWind) {
		return nil, ErrPublicationChanged
	}
	return job, nil
}

// StageEstimateRefresh prepares a complete version without reattesting any component.
// The operator supplies the reviewed base version and the exact audit run.
func StageEstimateRefresh(app core.App, expected, run string, now time.Time) (string, error) {
	var version string
	err := app.RunInTransaction(func(tx core.App) error {
		active, err := currentSnapshot(tx)
		if err != nil {
			return err
		}
		if active == nil || active.Version != expected {
			return ErrPublicationChanged
		}
		job, err := estimateJob(tx, run)
		if err != nil {
			return err
		}
		from, err := findRelease(tx, expected)
		if err != nil {
			return err
		}
		rows, err := tx.FindRecordsByFilter(passportsCollection, "release = {:id}", "sku", 0, 0, dbx.Params{"id": from.Id})
		if err != nil {
			return err
		}
		bySKU := make(map[string]*core.Record, len(rows))
		for _, row := range rows {
			bySKU[row.GetString("sku")] = row
		}
		products, err := query.ReadProjections(tx, expected)
		if err != nil {
			return err
		}
		observations, err := tx.FindRecordsByFilter(store.ObservationsCollection, "job = {:id}", "position", 0, 0, dbx.Params{"id": job.Id})
		if err != nil {
			return err
		}
		if len(observations) == 0 || len(observations) != job.GetInt("accepted") || len(products) == 0 {
			return ErrIncompleteSnapshot
		}
		updates := make(map[string]string, len(observations))
		for _, observed := range observations {
			var data estimateObservation
			if err := observed.UnmarshalJSONField("payload", &data); err != nil {
				return err
			}
			product := products[data.SKU]
			row := bySKU[data.SKU]
			if product == nil || row == nil || updates[data.SKU] != "" {
				return fmt.Errorf("%w: %q", ErrIncompleteSnapshot, data.SKU)
			}
			if err := applyEstimate(tx, product, row, observed, data, now); err != nil {
				return fmt.Errorf("estimate %q: %w", data.SKU, err)
			}
			updates[data.SKU] = observed.Id
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte("estimate\x00"+expected+"\x00"+job.Id)))
		version = "catalog-" + digest
		if existing, err := findRelease(tx, version); err == nil {
			if existing.GetString("state") != prepared {
				return ErrPublicationChanged
			}
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		next := *active
		next.Version = version
		build := candidate{RunID: run, Snapshot: next, Previous: active}
		list := make([]query.Projection, 0, len(products))
		for _, product := range products {
			list = append(list, *product)
		}
		if err := persist(tx, version, digest, build, list); err != nil {
			return err
		}
		release, err := findRelease(tx, version)
		if err != nil {
			return err
		}
		for _, old := range rows {
			row := core.NewRecord(old.Collection())
			sku := old.GetString("sku")
			row.Set("sku", sku)
			row.Set("release", release.Id)
			row.Set("result", old.Get("result"))
			var input map[string]json.RawMessage
			if err := old.UnmarshalJSONField("input", &input); err != nil || input == nil {
				return ErrIncompleteSnapshot
			}
			if id := updates[sku]; id != "" {
				input["EstimateObservation"], _ = json.Marshal(id)
			}
			row.Set("input", input)
			if err := tx.Save(row); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return version, nil
}

func applyEstimate(app core.App, product *query.Projection, row, record *core.Record, data estimateObservation, now time.Time) error {
	evidence := data.PriceEvidence
	raw, err := hex.DecodeString(evidence.RawSHA256)
	at := record.GetDateTime("observedAt").Time()
	if err != nil || len(raw) != sha256.Size || evidence.Type != "national_estimate" ||
		evidence.Currency != "KZT" || evidence.AvailabilitySignal != "InStock" ||
		!freshEstimate(at, now) || !at.After(product.ObservedAt) ||
		!product.EstimateOnly || product.SoldOut || product.StockComplete || len(product.CityOffers) != 0 ||
		product.PriceKzt == nil || evidence.PreviousPriceKzt == nil || *product.PriceKzt != *evidence.PreviousPriceKzt ||
		!product.ObservedAt.Equal(evidence.PreviousObservedAt) || data.PriceKzt == nil ||
		*data.PriceKzt <= 0 || *data.PriceKzt == *product.PriceKzt ||
		product.Category != data.Category || product.URL != data.URL || product.ManufacturerCode == nil ||
		*product.ManufacturerCode != data.ManufacturerCode {
		return errors.New("unverified, stale or inconsistent price observation")
	}
	var input struct{ SelectedRetailer, EstimateObservation string }
	if err := row.UnmarshalJSONField("input", &input); err != nil {
		return err
	}
	original, err := app.FindRecordById(store.ObservationsCollection, input.SelectedRetailer)
	if err != nil {
		return err
	}
	var prior estimateObservation
	if err := original.UnmarshalJSONField("payload", &prior); err != nil {
		return err
	}
	uid := prior.UID
	if uid == "" {
		uid = prior.RetailerProductID
	}
	if original.GetString("source") != string(store.WhiteWind) || uid == "" || uid != data.UID ||
		prior.SKU != data.SKU || prior.URL != data.URL || prior.ManufacturerCode != data.ManufacturerCode ||
		prior.Brand == "" || prior.Brand != data.Brand || prior.Variant == "" || prior.Variant != data.Variant {
		return errors.New("price observation does not match the admitted retailer identity")
	}
	if input.EstimateObservation != "" {
		previous, err := app.FindRecordById(store.ObservationsCollection, input.EstimateObservation)
		if err != nil || !at.After(previous.GetDateTime("observedAt").Time()) {
			return errors.New("price observation is not newer than the last price update")
		}
	}
	product.PriceKzt = data.PriceKzt
	return nil
}

func freshEstimate(at, now time.Time) bool {
	return !at.After(now) && now.Sub(at) <= estimateValidity
}
