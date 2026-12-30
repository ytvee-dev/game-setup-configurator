package publish

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

// ReviewEstimate returns a digest for the exact prepared data, including its
// evidence and predecessor. The caller must review it before activation.
func ReviewEstimate(app core.App, version string) (string, error) {
	var digest string
	err := app.RunInTransaction(func(tx core.App) error {
		var err error
		digest, err = estimateReviewDigest(tx, version)
		return err
	})
	return digest, err
}

func ActivateReviewedEstimate(app core.App, version, digest string, now time.Time) error {
	return app.RunInTransaction(func(tx core.App) error {
		actual, err := estimateReviewDigest(tx, version)
		if err != nil {
			return err
		}
		if actual != digest {
			return ErrPublicationChanged
		}
		return ActivateEstimateRefresh(tx, version, now)
	})
}

func RollbackEstimate(app core.App, version string) (string, error) {
	var target string
	err := app.RunInTransaction(func(tx core.App) error {
		release, err := findRelease(tx, version)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(release.GetString("retailerRun"), store.RetailerAuditPrefix) {
			return ErrPublicationChanged
		}
		target, err = Rollback(tx, version)
		return err
	})
	return target, err
}

func estimateReviewDigest(app core.App, version string) (string, error) {
	release, err := findRelease(app, version)
	if err != nil {
		return "", err
	}
	job, err := estimateJob(app, release.GetString("retailerRun"))
	if err != nil {
		return "", err
	}
	var previous index.Snapshot
	if err := release.UnmarshalJSONField("previous", &previous); err != nil || previous.Version == "" {
		return "", ErrIncompleteSnapshot
	}
	observations, err := app.FindRecordsByFilter(store.ObservationsCollection, "job = {:id}", "position,id", 0, 0, dbx.Params{"id": job.Id})
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if err := encoder.Encode([]any{job.FieldsData(), reviewRows(observations), release.Get("snapshot"), previous}); err != nil {
		return "", err
	}
	for _, version := range []string{previous.Version, version} {
		row, err := findRelease(app, version)
		if err != nil {
			return "", err
		}
		passports, err := app.FindRecordsByFilter(passportsCollection, "release = {:id}", "sku,id", 0, 0, dbx.Params{"id": row.Id})
		if err != nil {
			return "", err
		}
		projections, err := query.ReadProjections(app, version)
		if err != nil {
			return "", err
		}
		categories := make(map[string]string, len(projections))
		for sku, projection := range projections {
			categories[sku] = projection.Category
		}
		if err := encoder.Encode([]any{version, reviewRows(passports), projections, categories}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func reviewRows(records []*core.Record) []map[string]any {
	rows := make([]map[string]any, 0, len(records))
	for _, record := range records {
		rows = append(rows, record.FieldsData())
	}
	return rows
}
