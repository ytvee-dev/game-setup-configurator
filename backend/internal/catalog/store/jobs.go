package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// EnqueueJob records server-assigned work. Scheduling decides which object to visit and when.
func EnqueueJob(app core.App, assignment JobAssignment) error {
	if strings.TrimSpace(assignment.RunID) == "" || !assignment.Source.Valid() || assignment.SchemaVersion != SchemaVersion {
		return errors.New("invalid catalog import assignment")
	}
	switch assignment.Source {
	case WhiteWind:
		if len(assignment.Sections) == 0 || len(assignment.Models) != 0 {
			return errors.New("whiteWind assignment requires sections")
		}
		for _, section := range assignment.Sections {
			if strings.TrimSpace(section) == "" {
				return errors.New("whiteWind assignment contains an empty section")
			}
		}
	case Manufacturer:
		if len(assignment.Models) == 0 || len(assignment.Sections) != 0 {
			return errors.New("manufacturer assignment requires models")
		}
		for _, model := range assignment.Models {
			if strings.TrimSpace(model.ManufacturerCode) == "" || strings.TrimSpace(model.Revision) == "" {
				return errors.New("manufacturer assignment contains an incomplete model key")
			}
		}
	}
	if assignment.Sections == nil {
		assignment.Sections = []string{}
	}
	if assignment.Models == nil {
		assignment.Models = []ModelKey{}
	}

	record, err := newRecord(app, JobsCollection)
	if err != nil {
		return err
	}
	record.Set("runId", assignment.RunID)
	record.Set("source", string(assignment.Source))
	record.Set("schemaVersion", assignment.SchemaVersion)
	record.Set("state", queued)
	record.Set("cursor", assignment.Cursor)
	record.Set("sections", assignment.Sections)
	record.Set("models", assignment.Models)
	return app.Save(record)
}

// ClaimJob resumes the worker's current job before claiming new work of the same source.
func ClaimJob(app core.App, source Source, workerID string) (*JobAssignment, error) {
	var assignment *JobAssignment
	err := app.RunInTransaction(func(tx core.App) error {
		job, err := tx.FindFirstRecordByFilter(JobsCollection, "source = {:source} && state = {:state} && workerId = {:worker}",
			dbx.Params{"source": string(source), "state": claimed, "worker": workerID})
		if errors.Is(err, sql.ErrNoRows) {
			queue, queueErr := tx.FindRecordsByFilter(JobsCollection, "source = {:source} && state = {:state}",
				"created,id", 1, 0, dbx.Params{"source": string(source), "state": queued})
			if queueErr != nil || len(queue) == 0 {
				return queueErr
			}
			job = queue[0]
			job.Set("state", claimed)
			job.Set("workerId", workerID)
			err = tx.Save(job)
		}
		if err != nil {
			return err
		}
		assignment, err = readAssignment(job)
		return err
	})
	return assignment, err
}

func readAssignment(job *core.Record) (*JobAssignment, error) {
	assignment := &JobAssignment{
		RunID: job.GetString("runId"), Source: Source(job.GetString("source")), SchemaVersion: job.GetInt("schemaVersion"),
	}
	if err := job.UnmarshalJSONField("cursor", &assignment.Cursor); err != nil {
		return nil, err
	}
	if err := job.UnmarshalJSONField("sections", &assignment.Sections); err != nil {
		return nil, err
	}
	if err := job.UnmarshalJSONField("models", &assignment.Models); err != nil {
		return nil, err
	}
	return assignment, nil
}

func findJob(app core.App, ref JobRef) (*core.Record, error) {
	record, err := app.FindFirstRecordByData(JobsCollection, "runId", ref.RunID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrJobNotFound
	}
	if err != nil {
		return nil, err
	}
	if record.GetString("source") != string(ref.Source) {
		return nil, ErrSourceDenied
	}
	if record.GetInt("schemaVersion") != ref.SchemaVersion {
		return nil, ErrJobConflict
	}
	return record, nil
}

func newRecord(app core.App, name string) (*core.Record, error) {
	collection, err := app.FindCollectionByNameOrId(name)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", name, err)
	}
	return core.NewRecord(collection), nil
}
