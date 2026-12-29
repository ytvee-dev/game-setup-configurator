package catalog

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

const (
	manufacturerWork   = "catalog_manufacturer_work"
	manufacturerPrefix = "gsc-mfg-"
	recheckInterval    = 30 * 24 * time.Hour
	retryInterval      = 30 * time.Minute
	maxModelAssignment = 48 << 10
)

func init() {
	core.AppMigrations.Register(createWorkCollection, deleteWorkCollection, "1797594980_catalog_manufacturer_work.go")
}

func createWorkCollection(app core.App) error {
	work := core.NewBaseCollection(manufacturerWork)
	work.Fields.Add(&core.TextField{Name: "run", Required: true}, &core.JSONField{Name: "models", Required: true})
	work.AddIndex("catalog_manufacturer_work_run", true, "run", "")
	return app.Save(work)
}

func deleteWorkCollection(app core.App) error {
	work, err := app.FindCollectionByNameOrId(manufacturerWork)
	if err != nil {
		return err
	}
	jobs, err := app.FindRecordsByFilter(work, "", "", 1, 0)
	if err != nil {
		return err
	}
	if len(jobs) != 0 {
		return errors.New("catalog manufacturer assignments exist")
	}
	return app.Delete(work)
}

func QueueDaily(app core.App, policy publish.Policy, now time.Time) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	run := publish.RetailerRunPrefix + now.UTC().Format("2006-01-02")
	return app.RunInTransaction(func(tx core.App) error {
		existing, err := tx.FindFirstRecordByData(store.JobsCollection, "runId", run)
		switch {
		case err == nil:
			var sections []string
			if err := existing.UnmarshalJSONField("sections", &sections); err != nil {
				return err
			}
			if existing.GetString("source") != string(store.WhiteWind) ||
				existing.GetInt("schemaVersion") != store.SchemaVersion || !slices.Equal(sections, policy.SectionIDs()) {
				return fmt.Errorf("daily catalog run %q conflicts with its configuration", run)
			}
			return nil
		case errors.Is(err, sql.ErrNoRows):
			return store.EnqueueJob(tx, store.JobAssignment{
				RunID: run, Source: store.WhiteWind, SchemaVersion: store.SchemaVersion, Sections: policy.SectionIDs(),
			})
		default:
			return err
		}
	})
}

// Prepare checks manufacturer assignments from the last complete retailer run.
// A newer unfinished retailer run keeps the public pointer on its old version.
func Prepare(app core.App, policy publish.Policy, now time.Time, verify publish.MissingVerifier) (string, error) {
	if err := policy.Validate(); err != nil {
		return "", err
	}
	latest, err := publish.LatestRetailerJob(app, false)
	if err != nil || latest == nil {
		return "", err
	}
	job := latest
	if latest.GetString("state") != "staged" {
		job, err = publish.LatestRetailerJob(app, true)
		if err != nil || job == nil {
			return "", err
		}
	}
	retail, err := publish.ReadRetailer(app, job, policy)
	if err != nil {
		return "", err
	}
	official, waiting, err := planManufacturer(app, policy, retail, now.UTC())
	if err != nil || waiting || job.Id != latest.Id {
		return "", err
	}
	version, err := publish.Stage(app, policy, retail, official, verify)
	if errors.Is(err, publish.ErrAwaitingManufacturer) {
		return "", nil
	}
	return version, err
}

type modelHistory struct {
	latest      publish.OfficialObservation
	confirmedAt time.Time
}

func (history modelHistory) due(now time.Time) bool {
	if history.latest.ID == "" {
		return true
	}
	atLeast := history.latest.Time.Add(retryInterval)
	if until := history.latest.RetryNotBefore; until.After(atLeast) {
		atLeast = until
	}
	if !history.confirmedAt.IsZero() {
		atLeast = maxTime(atLeast, history.confirmedAt.Add(recheckInterval))
	}
	return !now.Before(atLeast)
}

func maxTime(first, second time.Time) time.Time {
	if second.After(first) {
		return second
	}
	return first
}

func planManufacturer(app core.App, policy publish.Policy, retail publish.RetailerSnapshot, now time.Time) (map[store.ModelIdentity]publish.OfficialObservation, bool, error) {
	needed := make(map[store.ModelIdentity]bool)
	for _, offer := range retail.Offers {
		if policy.CanCheck(offer) {
			needed[offer.Model()] = true
		}
	}
	official := make(map[store.ModelIdentity]publish.OfficialObservation)
	if len(needed) == 0 {
		return official, false, nil
	}
	work, err := app.FindRecordsByFilter(manufacturerWork, "", "run", 0, 0)
	if err != nil {
		return nil, false, err
	}
	history, pending, cooldown, err := manufacturerHistory(app, work, needed)
	if err != nil {
		return nil, false, err
	}
	for model, state := range history {
		official[model] = state.latest
	}
	if pending || now.Before(cooldown) {
		return official, pending, nil
	}

	due := dueModels(needed, history, now)
	if len(due) == 0 {
		return official, false, nil
	}

	// Observation history is read outside the write transaction. Verify its
	// assignment watermark and the retailer input before recording new work.
	err = app.RunInTransaction(func(tx core.App) error {
		latest, err := publish.LatestRetailerJob(tx, true)
		if err != nil {
			return err
		}
		if latest == nil || latest.GetString("runId") != retail.RunID || latest.GetString("state") != "staged" {
			return publish.ErrPublicationChanged
		}
		workCount, err := tx.CountRecords(manufacturerWork)
		if err != nil || workCount != int64(len(work)) {
			return err
		}
		return enqueueManufacturer(tx, now, due)
	})
	return official, true, err
}

func dueModels(needed map[store.ModelIdentity]bool, history map[store.ModelIdentity]modelHistory, now time.Time) []store.ModelIdentity {
	due := make([]store.ModelIdentity, 0, len(needed))
	for model := range needed {
		if history[model].due(now) {
			due = append(due, model)
		}
	}
	slices.SortFunc(due, func(a, b store.ModelIdentity) int {
		return cmp.Or(history[a].latest.Time.Compare(history[b].latest.Time),
			cmp.Compare(a.ManufacturerCode, b.ManufacturerCode), cmp.Compare(a.Revision, b.Revision))
	})
	return due
}

func manufacturerHistory(app core.App, work []*core.Record, needed map[store.ModelIdentity]bool) (map[store.ModelIdentity]modelHistory, bool, time.Time, error) {
	result := make(map[store.ModelIdentity]modelHistory)
	var pending bool
	var cooldown time.Time
	for _, assignment := range work {
		job, err := app.FindFirstRecordByData(store.JobsCollection, "runId", assignment.GetString("run"))
		if err != nil {
			return nil, false, time.Time{}, err
		}
		if job.GetString("source") != string(store.Manufacturer) || job.GetInt("schemaVersion") != store.SchemaVersion {
			return nil, false, time.Time{}, errors.New("invalid catalog manufacturer assignment")
		}
		switch job.GetString("state") {
		case "queued", "claimed":
			pending = true
			continue
		case "staged":
		default:
			return nil, false, time.Time{}, errors.New("invalid catalog manufacturer job state")
		}
		var models []store.ModelIdentity
		if err := assignment.UnmarshalJSONField("models", &models); err != nil {
			return nil, false, time.Time{}, err
		}
		outcomes, retry, err := readManufacturerJob(app, job, models)
		if err != nil {
			return nil, false, time.Time{}, fmt.Errorf("read manufacturer run %q: %w", job.GetString("runId"), err)
		}
		cooldown = maxTime(cooldown, retry)
		for model, outcome := range outcomes {
			if !needed[model] {
				continue
			}
			state := result[model]
			if !outcome.Time.Before(state.latest.Time) {
				state.latest = outcome
			}
			if outcome.Record.Model == model && (outcome.Status == normalize.Found || outcome.Status == normalize.FieldMissing) {
				state.confirmedAt = maxTime(state.confirmedAt, outcome.Time)
			}
			result[model] = state
		}
	}
	return result, pending, cooldown, nil
}

type manufacturerCheckpoint struct {
	Version    int                  `json:"v"`
	Assignment string               `json:"assignment"`
	Next       int                  `json:"next"`
	Cooldowns  map[string]time.Time `json:"cooldowns"`
}

func readManufacturerJob(tx core.App, job *core.Record, models []store.ModelIdentity) (map[store.ModelIdentity]publish.OfficialObservation, time.Time, error) {
	cursor, err := publish.CheckFinish(job, store.Manufacturer)
	if err != nil {
		return nil, time.Time{}, err
	}
	var keys []store.ModelKey
	if err := job.UnmarshalJSONField("models", &keys); err != nil {
		return nil, time.Time{}, err
	}
	if len(models) == 0 || len(models) != len(keys) || len(models) != job.GetInt("accepted") {
		return nil, time.Time{}, errors.New("manufacturer job does not cover its exact assignments")
	}
	receipts, err := publish.Receipts(tx, job.Id)
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(receipts) != len(models) {
		return nil, time.Time{}, errors.New("manufacturer receipts do not cover all assignments")
	}
	byID := make(map[string]*core.Record, len(receipts))
	for _, row := range receipts {
		byID[row.GetString("batchId")] = row
	}
	observations, err := publish.Observations(tx, job, store.Manufacturer)
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(observations) != len(models) {
		return nil, time.Time{}, errors.New("manufacturer observations do not cover all assignments")
	}
	byBatch := make(map[string]publish.Observation, len(observations))
	for _, observation := range observations {
		byBatch[observation.BatchID] = observation
	}
	result := make(map[store.ModelIdentity]publish.OfficialObservation, len(models))
	assignment := ""
	var cooldown time.Time
	for i, model := range models {
		receipt := byID["model-"+strconv.Itoa(i+1)]
		if receipt == nil || receipt.GetInt("accepted") != 1 || keys[i] != model.ModelKey {
			return nil, time.Time{}, errors.New("manufacturer receipt does not match its assignment")
		}
		var position manufacturerCheckpoint
		var batchCursor *string
		if err := receipt.UnmarshalJSONField("cursor", &batchCursor); err != nil {
			return nil, time.Time{}, err
		}
		if batchCursor == nil || json.Unmarshal([]byte(*batchCursor), &position) != nil || position.Version != 1 ||
			position.Next != i+1 || position.Assignment == "" || (i > 0 && position.Assignment != assignment) ||
			(i == len(models)-1 && *batchCursor != *cursor) {
			return nil, time.Time{}, errors.New("manufacturer receipt has an inconsistent checkpoint")
		}
		assignment = position.Assignment
		for _, until := range position.Cooldowns {
			cooldown = maxTime(cooldown, until)
		}
		observation, found := byBatch[receipt.Id]
		if !found || observation.Record.Model.ModelKey != model.ModelKey {
			return nil, time.Time{}, errors.New("manufacturer observation key does not match its assignment")
		}
		outcome, err := publish.ReadOfficial(observation)
		if err != nil {
			return nil, time.Time{}, err
		}
		var issues []publish.SourceIssue
		if err := receipt.UnmarshalJSONField("errors", &issues); err != nil {
			return nil, time.Time{}, err
		}
		for _, issue := range issues {
			if issue.ModelKey != model.ModelKey || issue.Code == "" || issue.Code == "pagination_incomplete" {
				return nil, time.Time{}, errors.New("manufacturer issue does not match its assignment")
			}
			if issue.RetryNotBefore != nil {
				outcome.RetryNotBefore = maxTime(outcome.RetryNotBefore, *issue.RetryNotBefore)
			}
		}
		cooldown = maxTime(cooldown, outcome.RetryNotBefore)
		result[model] = outcome
	}
	return result, cooldown, nil
}

func enqueueManufacturer(tx core.App, now time.Time, due []store.ModelIdentity) error {
	run := manufacturerPrefix + now.Format("20060102T150405.000000000")
	keys := make([]store.ModelKey, 0, len(due))
	size := 0
	for _, model := range due {
		encoded, err := json.Marshal(model.ModelKey)
		if err != nil {
			return err
		}
		size += len(encoded) + 1
		if size > maxModelAssignment {
			break
		}
		keys = append(keys, model.ModelKey)
	}
	if len(keys) == 0 {
		return errors.New("manufacturer assignment exceeds the service response limit")
	}
	collection, err := tx.FindCollectionByNameOrId(manufacturerWork)
	if err != nil {
		return err
	}
	work := core.NewRecord(collection)
	work.Set("run", run)
	work.Set("models", due[:len(keys)])
	if err := tx.Save(work); err != nil {
		return err
	}
	return store.EnqueueJob(tx, store.JobAssignment{
		RunID: run, Source: store.Manufacturer, SchemaVersion: store.SchemaVersion, Models: keys,
	})
}
