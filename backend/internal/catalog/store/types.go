package store

import (
	"encoding/json"
	"errors"
)

const (
	ModelsCollection       = "catalog_models"
	OffersCollection       = "catalog_offers"
	ObservationsCollection = "catalog_observations"
	JobsCollection         = "catalog_import_jobs"
	BatchesCollection      = "catalog_import_batches"

	SchemaVersion = 1
)

const (
	queued  = "queued"
	claimed = "claimed"
	staged  = "staged"
)

var (
	ErrJobNotFound   = errors.New("catalog import job not found")
	ErrSourceDenied  = errors.New("catalog import job belongs to another source")
	ErrModelDenied   = errors.New("catalog import model and revision are not assigned to this job")
	ErrJobConflict   = errors.New("catalog import job state or schema version conflicts")
	ErrBatchConflict = errors.New("catalog import batch checksum conflicts")
	ErrIncomplete    = errors.New("catalog import job is incomplete")
)

type Source string

const (
	WhiteWind    Source = "whiteWind"
	Manufacturer Source = "manufacturer"
)

func (source Source) Valid() bool {
	return source == WhiteWind || source == Manufacturer
}

type ModelKey struct {
	ManufacturerCode string `json:"manufacturerCode"`
	Revision         string `json:"revision"`
}

type JobAssignment struct {
	RunID         string     `json:"runId"`
	Source        Source     `json:"source"`
	SchemaVersion int        `json:"schemaVersion"`
	Cursor        *string    `json:"cursor"`
	Sections      []string   `json:"sections"`
	Models        []ModelKey `json:"models"`
}

type JobRef struct {
	RunID         string `json:"runId"`
	Source        Source `json:"source"`
	SchemaVersion int    `json:"schemaVersion"`
}

type ModelIdentity struct {
	ModelKey
	Brand   string
	Variant string
}

type Record struct {
	SKU        string
	Model      ModelIdentity
	ObservedAt string
	Payload    json.RawMessage
	Checksum   string
}

type Batch struct {
	JobRef
	BatchID    string
	Checksum   string
	Cursor     *string
	ObservedAt string
	Records    []Record
	Errors     json.RawMessage
}

type FinishReport struct {
	JobRef
	Cursor     *string
	Complete   bool
	Count      int
	Incomplete bool
	Payload    json.RawMessage
}
