package store

import (
	"bytes"
	"database/sql"
	"errors"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

func AcceptBatch(app core.App, batch Batch) (int, error) {
	var accepted int
	err := app.RunInTransaction(func(tx core.App) error {
		job, err := findJob(tx, batch.JobRef)
		if err != nil {
			return err
		}
		receipt, err := tx.FindFirstRecordByFilter(BatchesCollection, "job = {:job} && batchId = {:batch}",
			dbx.Params{"job": job.Id, "batch": batch.BatchID})
		if err == nil {
			if receipt.GetString("checksum") != batch.Checksum {
				return ErrBatchConflict
			}
			accepted = receipt.GetInt("accepted")
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if job.GetString("state") != claimed {
			return ErrJobConflict
		}
		if batch.Source == Manufacturer {
			assigned, err := assignedModelKeys(job)
			if err != nil {
				return err
			}
			for _, record := range batch.Records {
				if _, ok := assigned[record.Model.ModelKey]; !ok {
					return ErrModelDenied
				}
			}
		}

		accepted = len(batch.Records)
		receipt, err = saveReceipt(tx, job.Id, batch)
		if err != nil {
			return err
		}
		for position, record := range batch.Records {
			if err := saveObservation(tx, batch.Source, job.Id, receipt.Id, position, record); err != nil {
				return err
			}
		}
		job.Set("cursor", batch.Cursor)
		job.Set("accepted", job.GetInt("accepted")+accepted)
		return tx.Save(job)
	})
	return accepted, err
}

func FinishJob(app core.App, finish FinishReport) error {
	var incomplete bool
	err := app.RunInTransaction(func(tx core.App) error {
		job, err := findJob(tx, finish.JobRef)
		if err != nil {
			return err
		}
		switch job.GetString("state") {
		case staged:
			if bytes.Equal([]byte(job.GetString("finishReport")), finish.Payload) {
				return nil
			}
			return ErrJobConflict
		case claimed:
		default:
			return ErrJobConflict
		}

		var acceptedCursor *string
		if err := job.UnmarshalJSONField("cursor", &acceptedCursor); err != nil {
			return err
		}
		incomplete = !finish.Complete || finish.Incomplete || finish.Count == 0 ||
			finish.Count != job.GetInt("accepted") || !sameCursor(finish.Cursor, acceptedCursor)
		if !incomplete && finish.Source == Manufacturer {
			covered, err := manufacturerCoverageComplete(tx, job)
			if err != nil {
				return err
			}
			incomplete = !covered
		}
		job.Set("finishReport", []byte(finish.Payload))
		if !incomplete {
			job.Set("state", staged)
		}
		return tx.Save(job)
	})
	if err != nil {
		return err
	}
	if incomplete {
		// Commit the report and keep the last accepted checkpoint available for retry.
		return ErrIncomplete
	}
	return nil
}

func assignedModelKeys(job *core.Record) (map[ModelKey]struct{}, error) {
	var models []ModelKey
	if err := job.UnmarshalJSONField("models", &models); err != nil {
		return nil, err
	}
	keys := make(map[ModelKey]struct{}, len(models))
	for _, model := range models {
		keys[model] = struct{}{}
	}
	return keys, nil
}

func manufacturerCoverageComplete(app core.App, job *core.Record) (bool, error) {
	missing, err := assignedModelKeys(job)
	if err != nil || len(missing) == 0 {
		return false, err
	}

	// Even an unavailable result records an attempt for this exact model and revision.
	var observed []ModelKey
	err = app.DB().Select("model.manufacturerCode AS manufacturer_code", "model.revision").
		Distinct(true).
		From(ObservationsCollection+" observation").
		InnerJoin(ModelsCollection+" model", dbx.NewExp("model.id = observation.model")).
		Where(dbx.HashExp{"observation.job": job.Id, "model.source": string(Manufacturer)}).
		All(&observed)
	if err != nil {
		return false, err
	}
	for _, model := range observed {
		delete(missing, model)
	}
	return len(missing) == 0, nil
}

func saveReceipt(app core.App, jobID string, batch Batch) (*core.Record, error) {
	record, err := newRecord(app, BatchesCollection)
	if err != nil {
		return nil, err
	}
	record.Set("job", jobID)
	record.Set("batchId", batch.BatchID)
	record.Set("checksum", batch.Checksum)
	record.Set("accepted", len(batch.Records))
	record.Set("observedAt", batch.ObservedAt)
	record.Set("cursor", batch.Cursor)
	record.Set("errors", []byte(batch.Errors))
	return record, app.Save(record)
}

func saveObservation(app core.App, source Source, jobID, batchID string, position int, data Record) error {
	// A record seen again after resuming a page retains its first occurrence in this run.
	_, err := app.FindFirstRecordByFilter(ObservationsCollection, "job = {:job} && checksum = {:checksum} && observedAt = {:observedAt}",
		dbx.Params{"job": jobID, "checksum": data.Checksum, "observedAt": data.ObservedAt})
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	modelID, err := findOrCreateModel(app, source, data.Model)
	if err != nil {
		return err
	}
	offerID, err := findOrCreateOffer(app, source, data.SKU)
	if err != nil {
		return err
	}
	record, err := newRecord(app, ObservationsCollection)
	if err != nil {
		return err
	}
	record.Set("job", jobID)
	record.Set("batch", batchID)
	record.Set("offer", offerID)
	record.Set("model", modelID)
	record.Set("source", string(source))
	record.Set("position", position)
	record.Set("observedAt", data.ObservedAt)
	record.Set("checksum", data.Checksum)
	record.Set("payload", []byte(data.Payload))
	return app.Save(record)
}

func findOrCreateModel(app core.App, source Source, model ModelIdentity) (string, error) {
	// Partial identity remains in the observation and cannot match a different revision.
	if model.ManufacturerCode == "" || model.Revision == "" {
		return "", nil
	}
	// Identical codes can belong to different suppliers. A cross-source match
	// requires evidence about the manufacturer and the exact variant.
	record, err := app.FindFirstRecordByFilter(ModelsCollection,
		"source = {:source} && manufacturerCode = {:code} && revision = {:revision} && brand = {:brand} && variant = {:variant}",
		dbx.Params{"source": string(source), "code": model.ManufacturerCode, "revision": model.Revision, "brand": model.Brand, "variant": model.Variant})
	if errors.Is(err, sql.ErrNoRows) {
		record, err = newRecord(app, ModelsCollection)
		if err != nil {
			return "", err
		}
		record.Set("manufacturerCode", model.ManufacturerCode)
		record.Set("revision", model.Revision)
		record.Set("source", string(source))
		record.Set("brand", model.Brand)
		record.Set("variant", model.Variant)
		err = app.Save(record)
	}
	if err != nil {
		return "", err
	}
	return record.Id, nil
}

func findOrCreateOffer(app core.App, source Source, sku string) (string, error) {
	if sku == "" {
		return "", nil
	}
	record, err := app.FindFirstRecordByFilter(OffersCollection, "source = {:source} && sku = {:sku}",
		dbx.Params{"source": string(source), "sku": sku})
	if errors.Is(err, sql.ErrNoRows) {
		record, err = newRecord(app, OffersCollection)
		if err != nil {
			return "", err
		}
		record.Set("source", string(source))
		record.Set("sku", sku)
		err = app.Save(record)
	}
	if err != nil {
		return "", err
	}
	return record.Id, nil
}

func sameCursor(first, second *string) bool {
	if first == nil || second == nil {
		return first == second
	}
	return *first == *second
}
