package publish

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

type Observation struct {
	ID      string
	BatchID string
	Record  store.Record
	Time    time.Time
}

type SourceIssue struct {
	Code    string `json:"code"`
	Section string `json:"section"`
	Page    int    `json:"page"`
	SKU     string `json:"sku"`
	store.ModelKey
	RetryNotBefore *time.Time `json:"retryNotBefore"`
}

func Receipts(app core.App, jobID string) ([]*core.Record, error) {
	return app.FindRecordsByFilter(store.BatchesCollection, "job = {:job}", "", 0, 0, dbx.Params{"job": jobID})
}

// Observations joins only immutable observations already accepted by the import
// service. Keep the database IDs alongside the domain input for the audit.
func Observations(app core.App, job *core.Record, source store.Source) ([]Observation, error) {
	var rows []struct {
		ID         string
		BatchID    string `db:"batch_id"`
		Source     store.Source
		SKU        string
		Code       string
		Revision   string
		Brand      string
		Variant    string
		ObservedAt string `db:"observed_at"`
		Checksum   string
		Payload    string
	}
	err := app.DB().Select(
		"o.id", "o.batch AS batch_id", "o.source", "COALESCE(f.sku,'') AS sku",
		"COALESCE(m.manufacturerCode,'') AS code", "COALESCE(m.revision,'') AS revision",
		"COALESCE(m.brand,'') AS brand", "COALESCE(m.variant,'') AS variant",
		"o.observedAt AS observed_at", "o.checksum", "o.payload",
	).From(store.ObservationsCollection+" o").
		LeftJoin(store.OffersCollection+" f", dbx.NewExp("f.id = o.offer AND f.source = o.source")).
		LeftJoin(store.ModelsCollection+" m", dbx.NewExp("m.id = o.model AND m.source = o.source")).
		Where(dbx.HashExp{"o.job": job.Id}).
		OrderBy("o.id").
		All(&rows)
	if err != nil {
		return nil, err
	}
	observations := make([]Observation, 0, len(rows))
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row.ObservedAt)
		if err != nil || row.Source != source || row.Checksum == "" {
			return nil, fmt.Errorf("invalid catalog observation %q in run %q", row.ID, job.GetString("runId"))
		}
		observations = append(observations, Observation{
			ID: row.ID, BatchID: row.BatchID, Time: at.UTC(),
			Record: store.Record{
				SKU: row.SKU, ObservedAt: row.ObservedAt, Checksum: row.Checksum, Payload: json.RawMessage(row.Payload),
				Model: store.ModelIdentity{ModelKey: store.ModelKey{ManufacturerCode: row.Code, Revision: row.Revision}, Brand: row.Brand, Variant: row.Variant},
			},
		})
	}
	return observations, nil
}

// CheckFinish checks the staged state and the report retained by the T002
// protocol. A staged designation by itself is not a completeness proof.
func CheckFinish(job *core.Record, source store.Source) (*string, error) {
	var report struct {
		store.JobRef
		Cursor   *string       `json:"cursor"`
		Complete bool          `json:"complete"`
		Count    int           `json:"count"`
		Errors   []SourceIssue `json:"errors"`
	}
	if err := job.UnmarshalJSONField("finishReport", &report); err != nil {
		return nil, err
	}
	var cursor *string
	if err := job.UnmarshalJSONField("cursor", &cursor); err != nil {
		return nil, err
	}
	if job.GetString("state") != "staged" || job.GetString("source") != string(source) ||
		job.GetInt("schemaVersion") != store.SchemaVersion || report.Source != source ||
		report.SchemaVersion != store.SchemaVersion || report.RunID != job.GetString("runId") ||
		!report.Complete || report.Count <= 0 || report.Count != job.GetInt("accepted") ||
		report.Cursor == nil || cursor == nil || *report.Cursor != *cursor || report.Errors == nil || len(report.Errors) != 0 {
		return nil, errors.New("catalog import finish report does not prove completeness")
	}
	return cursor, nil
}

type OfficialObservation struct {
	Observation
	Status         normalize.CheckStatus
	RetryNotBefore time.Time
}

func ReadOfficial(observation Observation) (OfficialObservation, error) {
	var payload struct {
		Status    normalize.CheckStatus `json:"status"`
		URL       string                `json:"url"`
		Documents []struct {
			Status   normalize.CheckStatus `json:"status"`
			URL      string                `json:"url"`
			Identity *struct {
				store.ModelKey
				Brand            string `json:"brand"`
				Variant          string `json:"variant"`
				DocumentRevision string `json:"documentRevision"`
			} `json:"identity"`
			RetryNotBefore *time.Time `json:"retryNotBefore"`
		} `json:"documents"`
	}
	if err := json.Unmarshal(observation.Record.Payload, &payload); err != nil {
		return OfficialObservation{}, err
	}
	switch payload.Status {
	case normalize.Found, normalize.FieldMissing, normalize.Unavailable:
	default:
		return OfficialObservation{}, fmt.Errorf("invalid official observation %q status", observation.ID)
	}
	result := OfficialObservation{Observation: observation, Status: payload.Status}
	if payload.Status != normalize.Unavailable && (len(payload.Documents) == 0 || payload.Documents[0].URL != payload.URL) {
		return OfficialObservation{}, fmt.Errorf("official observation %q has no primary verified document", observation.ID)
	}
	for _, doc := range payload.Documents {
		if payload.Status != normalize.Unavailable {
			docURL, err := url.Parse(doc.URL)
			identity := doc.Identity
			model := observation.Record.Model
			if err != nil || docURL.Scheme != "https" || docURL.Hostname() == "" || docURL.User != nil || docURL.Fragment != "" ||
				(doc.Status != normalize.Found && doc.Status != normalize.FieldMissing) ||
				identity == nil || strings.TrimSpace(identity.DocumentRevision) == "" ||
				identity.ModelKey != model.ModelKey || identity.Brand != model.Brand || identity.Variant != model.Variant ||
				!exactModel(model) {
				return OfficialObservation{}, fmt.Errorf("official observation %q has an unverified document identity", observation.ID)
			}
		}
		if doc.RetryNotBefore != nil && doc.RetryNotBefore.After(result.RetryNotBefore) {
			result.RetryNotBefore = doc.RetryNotBefore.UTC()
		}
	}
	return result, nil
}
