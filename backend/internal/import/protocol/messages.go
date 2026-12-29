package protocol

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

type claimRequest struct {
	Source   store.Source `json:"source"`
	WorkerID string       `json:"workerId"`
}

type batchRequest struct {
	Packet   json.RawMessage `json:"packet"`
	Checksum string          `json:"sha256"`
}

type packet struct {
	store.JobRef
	BatchID    string            `json:"batchId"`
	Cursor     json.RawMessage   `json:"cursor"`
	ObservedAt string            `json:"observedAt"`
	Records    []json.RawMessage `json:"records"`
	Errors     json.RawMessage   `json:"errors"`
}

type batchResponse struct {
	RunID    string `json:"runId"`
	BatchID  string `json:"batchId"`
	Accepted int    `json:"accepted"`
}

type finishRequest struct {
	store.JobRef
	Cursor   json.RawMessage `json:"cursor"`
	Complete *bool           `json:"complete"`
	Count    *int            `json:"count"`
	Errors   json.RawMessage `json:"errors"`
}

type finishResponse struct {
	RunID string `json:"runId"`
	State string `json:"state"`
}

type sourceRecord struct {
	store.ModelKey
	Brand      string            `json:"brand"`
	Variant    string            `json:"variant"`
	SKU        string            `json:"sku"`
	Category   string            `json:"category"`
	Title      string            `json:"title"`
	URL        string            `json:"url"`
	Status     string            `json:"status"`
	ObservedAt string            `json:"observedAt"`
	Fields     []json.RawMessage `json:"fields"`
}

type sourceField struct {
	Section    *string         `json:"section"`
	Order      *int            `json:"order"`
	Name       string          `json:"name"`
	Value      json.RawMessage `json:"value"`
	Unit       json.RawMessage `json:"unit"`
	Source     string          `json:"source"`
	ObservedAt string          `json:"observedAt"`
}

type sourceError struct {
	Code string `json:"code"`
}

func (prepared packet) batch(checksum string) (store.Batch, error) {
	if !validJob(prepared.JobRef) || !present(prepared.BatchID) ||
		!validTime(prepared.ObservedAt) || prepared.Records == nil {
		return store.Batch{}, errors.New("invalid packet")
	}
	cursor, err := decodeNullableString(prepared.Cursor)
	if err != nil {
		return store.Batch{}, err
	}
	if _, err := readErrors(prepared.Errors); err != nil {
		return store.Batch{}, err
	}
	records := make([]store.Record, 0, len(prepared.Records))
	for _, raw := range prepared.Records {
		record, err := readRecord(raw, prepared.Source, prepared.ObservedAt)
		if err != nil {
			return store.Batch{}, err
		}
		records = append(records, record)
	}
	return store.Batch{
		JobRef: prepared.JobRef, BatchID: prepared.BatchID, Checksum: checksum, Cursor: cursor,
		ObservedAt: prepared.ObservedAt, Records: records, Errors: prepared.Errors,
	}, nil
}

func (request finishRequest) report(raw json.RawMessage) (store.FinishReport, error) {
	if !validJob(request.JobRef) || request.Complete == nil || request.Count == nil || *request.Count < 0 {
		return store.FinishReport{}, errors.New("invalid finish report")
	}
	cursor, err := decodeNullableString(request.Cursor)
	if err != nil {
		return store.FinishReport{}, err
	}
	incomplete, err := readErrors(request.Errors)
	if err != nil {
		return store.FinishReport{}, err
	}
	payload, err := canonicalJSON(raw)
	if err != nil {
		return store.FinishReport{}, err
	}
	return store.FinishReport{
		JobRef: request.JobRef, Cursor: cursor, Complete: *request.Complete, Count: *request.Count,
		Incomplete: incomplete, Payload: payload,
	}, nil
}

func readRecord(raw json.RawMessage, source store.Source, batchObservedAt string) (store.Record, error) {
	var record sourceRecord
	if err := jsonv2.Unmarshal(raw, &record); err != nil {
		return store.Record{}, err
	}
	if record.Fields == nil {
		return store.Record{}, errors.New("invalid source fields")
	}
	switch source {
	case store.WhiteWind:
		if !present(record.SKU) || !present(record.Category) || !present(record.Title) || !present(record.URL) {
			return store.Record{}, errors.New("invalid retailer record")
		}
	case store.Manufacturer:
		if record.SKU != "" || !present(record.ManufacturerCode) || !present(record.Revision) || !validManufacturerStatus(record) {
			return store.Record{}, errors.New("invalid manufacturer record")
		}
	}
	for _, rawField := range record.Fields {
		var field sourceField
		if err := jsonv2.Unmarshal(rawField, &field); err != nil {
			return store.Record{}, err
		}
		if field.Section == nil || field.Order == nil || *field.Order < 0 || !present(field.Name) ||
			len(field.Value) == 0 || !present(field.Source) || !validTime(field.ObservedAt) {
			return store.Record{}, errors.New("invalid source field")
		}
		if _, err := decodeNullableString(field.Unit); err != nil {
			return store.Record{}, err
		}
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		return store.Record{}, err
	}
	model := store.ModelIdentity{}
	if present(record.ManufacturerCode) && present(record.Revision) {
		model = store.ModelIdentity{ModelKey: record.ModelKey, Brand: record.Brand, Variant: record.Variant}
	}
	observedAt := record.ObservedAt
	if observedAt == "" {
		observedAt = batchObservedAt
	}
	if !validTime(observedAt) {
		return store.Record{}, errors.New("invalid record timestamp")
	}
	return store.Record{
		SKU: record.SKU, Model: model, ObservedAt: observedAt, Payload: canonical, Checksum: checksum(canonical),
	}, nil
}

func validManufacturerStatus(record sourceRecord) bool {
	switch record.Status {
	case "found", "field_missing":
		return present(record.URL)
	case "unavailable":
		return true
	default:
		return false
	}
}

func validJob(job store.JobRef) bool {
	return present(job.RunID) && job.Source.Valid() && job.SchemaVersion > 0
}

func validTime(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func present(value string) bool {
	return strings.TrimSpace(value) != ""
}

func decodeNullableString(raw json.RawMessage) (*string, error) {
	var value *string
	err := jsonv2.Unmarshal(raw, &value)
	return value, err
}

func readErrors(raw json.RawMessage) (bool, error) {
	var entries []sourceError
	if err := jsonv2.Unmarshal(raw, &entries); err != nil || entries == nil {
		return false, errors.New("invalid error list")
	}
	var incomplete bool
	for _, entry := range entries {
		if !present(entry.Code) {
			return false, errors.New("invalid error record")
		}
		if entry.Code == "pagination_incomplete" {
			incomplete = true
		}
	}
	return incomplete, nil
}
