// Package publish prepares immutable catalog versions and owns the active pointer.
package publish

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/normalize"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

const (
	prepared          = "prepared"
	published         = "published"
	rolledBack        = "rolled_back"
	RetailerRunPrefix = "gsc-ww-"
)

var (
	ErrAwaitingManufacturer = errors.New("catalog is waiting for an assigned manufacturer check")
	ErrEmptySnapshot        = errors.New("catalog has no admitted offers")
	ErrIncompleteSnapshot   = errors.New("catalog candidate would lose a published SKU")
	ErrPublicationChanged   = errors.New("catalog publication changed")
)

type PassportInput struct {
	Sections                []string
	RetailerObservations    []string
	SelectedRetailer        string
	ManufacturerObservation string
	PreviousVersion         string
	VerifiedMissing         []normalize.FieldKey
	Profile                 *normalize.Profile
	Exclusion               string
}

type passportRow struct {
	SKU        string
	Input      PassportInput
	Result     *normalize.Result
	Projection *query.Projection
}

type candidate struct {
	Policy   Policy
	RunID    string
	Snapshot index.Snapshot
	Previous *index.Snapshot
	Rows     []passportRow
}

func LatestRetailerJob(app core.App, stagedOnly bool) (*core.Record, error) {
	filter := "source = {:source} && runId ~ {:prefix}"
	if stagedOnly {
		filter += " && state = 'staged'"
	}
	jobs, err := app.FindRecordsByFilter(store.JobsCollection, filter, "-runId", 1, 0,
		dbx.Params{"source": store.WhiteWind, "prefix": RetailerRunPrefix + "%"})
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	return jobs[0], nil
}

func (policy Policy) Profile(category string) *normalize.Profile {
	for i := range policy.Profiles {
		if policy.Profiles[i].Category == category {
			return &policy.Profiles[i]
		}
	}
	return nil
}

func (policy Policy) CanCheck(offer Offer) bool {
	profile := policy.Profile(offer.Projection.Category)
	return offer.Exclusion == "" && profile != nil && slices.Contains(profile.AllowedBrands, offer.Model().Brand)
}

type MissingVerifier func(store.Record) ([]normalize.FieldKey, error)

// Stage materializes passports and the public projection in one transaction.
// An empty version means this retailer run was already activated or superseded.
func Stage(app core.App, policy Policy, retail RetailerSnapshot, official map[store.ModelIdentity]OfficialObservation, verify MissingVerifier) (string, error) {
	if verify == nil {
		return "", errors.New("catalog requires the manufacturer evidence verifier")
	}
	if err := policy.Validate(); err != nil {
		return "", err
	}
	done, err := runWasPublished(app, retail.RunID)
	if err != nil || done {
		return "", err
	}
	build, err := prepare(app, policy, retail, official, verify)
	if err != nil {
		return "", err
	}
	digest, err := fingerprint(build)
	if err != nil {
		return "", err
	}
	version := "catalog-" + digest
	build.Snapshot.Version = version

	products := make([]query.Projection, 0, len(build.Rows))
	for _, row := range build.Rows {
		if row.Projection != nil {
			products = append(products, *row.Projection)
		}
	}
	if len(products) == 0 {
		return "", ErrEmptySnapshot
	}

	err = app.RunInTransaction(func(tx core.App) error {
		done, err := runWasPublished(tx, build.RunID)
		if err != nil || done {
			version = ""
			return err
		}
		current, err := currentSnapshot(tx)
		if err != nil {
			return err
		}
		if !sameSnapshot(current, build.Previous) {
			return ErrPublicationChanged
		}
		release, err := findRelease(tx, version)
		switch {
		case err == nil:
			if release.GetString("digest") == digest && release.GetString("retailerRun") == build.RunID &&
				release.GetString("state") == prepared {
				return nil
			}
			return ErrPublicationChanged
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		return persist(tx, version, digest, build, products)
	})
	if err != nil {
		return "", err
	}
	return version, nil
}

func prepare(app core.App, policy Policy, retail RetailerSnapshot, official map[store.ModelIdentity]OfficialObservation, verify MissingVerifier) (candidate, error) {
	previous, err := currentSnapshot(app)
	if err != nil {
		return candidate{}, err
	}
	build := candidate{Policy: policy, RunID: retail.RunID, Previous: previous, Snapshot: index.Snapshot{
		ObservedAt: retail.ObservedAt, Cities: policy.Cities,
	}}
	previousPassports, err := readPassports(app, previous)
	if err != nil {
		return candidate{}, err
	}
	for _, offer := range retail.Offers {
		row := passportRow{SKU: offer.SKU, Input: PassportInput{
			Sections: offer.Sections, RetailerObservations: offer.Observations,
			SelectedRetailer: offer.Observation.ID, Exclusion: offer.Exclusion,
		}}
		if offer.Exclusion == "" {
			err = buildPassport(&row, policy, offer, official, previousPassports[offer.SKU], previous, verify)
			if err != nil {
				return candidate{}, fmt.Errorf("prepare catalog SKU %q: %w", offer.SKU, err)
			}
		}
		build.Rows = append(build.Rows, row)
	}
	return build, nil
}

func buildPassport(row *passportRow, policy Policy, offer Offer, official map[store.ModelIdentity]OfficialObservation,
	prior *normalize.Passport, previous *index.Snapshot, verify MissingVerifier) error {
	profile := policy.Profile(offer.Projection.Category)
	if profile == nil {
		return errors.New("catalog category lacks an admission profile")
	}
	row.Input.Profile = profile
	// T003 stores the assigned section ID in category. Keep that raw
	// observation in the store and give the normalizer its canonical category.
	retailer := offer.Observation.Record
	if retailerCategory := offer.Projection.Category; len(offer.Sections) != 1 || offer.Sections[0] != retailerCategory {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(retailer.Payload, &payload); err != nil {
			return err
		}
		category, err := json.Marshal(retailerCategory)
		if err != nil {
			return err
		}
		payload["category"] = category
		retailer.Payload, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	input := normalize.Input{WhiteWind: retailer, Profile: *profile}
	if prior != nil && prior.Model == offer.Model() && prior.Category == profile.Category {
		input.Previous = prior
		row.Input.PreviousVersion = previous.Version
	}
	if policy.CanCheck(offer) {
		checked, ok := official[offer.Model()]
		if !ok {
			return ErrAwaitingManufacturer
		}
		input.Manufacturer = &checked.Record
		row.Input.ManufacturerObservation = checked.ID
		missing, err := verify(checked.Record)
		if err != nil {
			return err
		}
		input.VerifiedMissing, row.Input.VerifiedMissing = missing, missing
	}
	result, err := normalize.Normalize(input)
	if err != nil {
		return err
	}
	row.Result = &result
	if result.Admitted() && result.ManufacturerStatus != normalize.Mismatch {
		projection := offer.Projection
		projection.Specs = publicCoolingSpecs(result.Passport)
		projection.Facets = map[string][]string{"brand": {offer.Model().Brand}}
		if result.Passport.Color != nil {
			projection.Facets["color"] = result.Passport.Color.Values
		}
		row.Projection = &projection
	}
	return nil
}

// These cooling keys are already displayed from the public pilot projection.
// Only unconditional values confirmed by the official source are projected.
func publicCoolingSpecs(passport normalize.Passport) map[string]string {
	if passport.Category != "cooling" {
		return nil
	}
	var specs map[string]string
	for _, field := range passport.Fields {
		if field.Reason != normalize.OfficialValue || field.Key.Condition != "" {
			continue
		}
		switch field.Key.Name {
		case "Intel sockets", "AMD sockets", "Product Dimensions", "Heatsink Dimensions",
			"Net Weight", "Heatpipe", "Bearing Type", "Fan Motor", "Fan Dimensions",
			"Fan Speed", "Fan Airflow", "Fan Air Pressure", "Fan Noise", "Fan Connector",
			"Fan Rated Voltage", "Fan Rated Current", "Fan Power Consumption":
		default:
			continue
		}
		var value string
		if err := json.Unmarshal(field.Value.Data, &value); err != nil {
			var number json.Number
			if err := json.Unmarshal(field.Value.Data, &number); err != nil {
				continue
			}
			value = number.String()
		}
		if value == "" {
			continue
		}
		if field.Value.Unit != "" {
			value += " " + field.Value.Unit
		}
		if specs == nil {
			specs = make(map[string]string)
		}
		specs[field.Key.Name] = value
	}
	return specs
}

func fingerprint(build candidate) (string, error) {
	encoded, err := json.Marshal(build)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(encoded)), nil
}

func persist(tx core.App, version, digest string, build candidate, products []query.Projection) error {
	if err := query.StageVersion(tx, version, products); err != nil {
		return err
	}
	collection, err := tx.FindCollectionByNameOrId(releasesCollection)
	if err != nil {
		return err
	}
	release := core.NewRecord(collection)
	release.Set("version", version)
	release.Set("retailerRun", build.RunID)
	release.Set("digest", digest)
	release.Set("state", prepared)
	release.Set("snapshot", build.Snapshot)
	if build.Previous != nil {
		release.Set("previous", build.Previous)
	}
	if err := tx.Save(release); err != nil {
		return err
	}

	passports, err := tx.FindCollectionByNameOrId(passportsCollection)
	if err != nil {
		return err
	}
	for _, row := range build.Rows {
		record := core.NewRecord(passports)
		record.Set("release", release.Id)
		record.Set("sku", row.SKU)
		record.Set("input", row.Input)
		if row.Result != nil {
			record.Set("result", row.Result)
		}
		if err := tx.Save(record); err != nil {
			return err
		}
	}
	return nil
}

func readPassports(app core.App, previous *index.Snapshot) (map[string]*normalize.Passport, error) {
	if previous == nil {
		return nil, nil
	}
	release, err := findRelease(app, previous.Version)
	if errors.Is(err, sql.ErrNoRows) {
		// The older entry index can predate the T006 passport ledger.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records, err := app.FindRecordsByFilter(passportsCollection, "release = {:release}", "", 0, 0, dbx.Params{"release": release.Id})
	if err != nil {
		return nil, err
	}
	passports := make(map[string]*normalize.Passport, len(records))
	for _, record := range records {
		var result *normalize.Result
		if err := record.UnmarshalJSONField("result", &result); err != nil {
			return nil, err
		}
		if result != nil && result.ManufacturerStatus != normalize.Mismatch {
			passports[record.GetString("sku")] = &result.Passport
		}
	}
	return passports, nil
}

func findRelease(app core.App, version string) (*core.Record, error) {
	return app.FindFirstRecordByData(releasesCollection, "version", version)
}

func runWasPublished(app core.App, run string) (bool, error) {
	releases, err := app.FindRecordsByFilter(releasesCollection,
		"retailerRun >= {:run} && state != {:prepared}", "", 1, 0,
		dbx.Params{"run": run, "prepared": prepared})
	return len(releases) != 0, err
}

func currentSnapshot(app core.App) (*index.Snapshot, error) {
	current, err := index.ReadPublished(app)
	if errors.Is(err, index.ErrNotPublished) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &current, nil
}

func sameSnapshot(a, b *index.Snapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Version == b.Version && a.ObservedAt.Equal(b.ObservedAt) && slices.Equal(a.Cities, b.Cities)
}

// Activate exposes an already complete projection and its publication ledger
// in a short transaction. Published or rolled-back releases are immutable.
func Activate(app core.App, version string) error {
	return activate(app, version, false, time.Time{})
}

// ActivateEstimateRefresh is an explicit operator action, outside scheduled publication.
func ActivateEstimateRefresh(app core.App, version string, now time.Time) error {
	return activate(app, version, true, now)
}

func activate(app core.App, version string, estimate bool, now time.Time) error {
	return app.RunInTransaction(func(tx core.App) error {
		release, err := findRelease(tx, version)
		if err != nil {
			return err
		}
		run := release.GetString("retailerRun")
		if estimate != strings.HasPrefix(run, store.RetailerAuditPrefix) {
			return ErrPublicationChanged
		}
		if state := release.GetString("state"); state != prepared {
			if !estimate {
				return nil
			}
			current, err := currentSnapshot(tx)
			if err != nil {
				return err
			}
			if state == published && current != nil && current.Version == version {
				return nil
			}
			return ErrPublicationChanged
		}
		if estimate {
			job, err := estimateJob(tx, run)
			if err != nil {
				return err
			}
			observations, err := tx.FindRecordsByFilter(store.ObservationsCollection, "job = {:id}", "", 0, 0, dbx.Params{"id": job.Id})
			if err != nil {
				return err
			}
			if len(observations) == 0 || len(observations) != job.GetInt("accepted") {
				return ErrIncompleteSnapshot
			}
			for _, observation := range observations {
				if !freshEstimate(observation.GetDateTime("observedAt").Time(), now) {
					return ErrPublicationChanged
				}
			}
		} else {
			done, err := runWasPublished(tx, run)
			if err != nil || done {
				return err
			}
			latest, err := LatestRetailerJob(tx, false)
			if err != nil {
				return err
			}
			if latest == nil || latest.GetString("runId") != run || latest.GetString("state") != "staged" {
				return ErrPublicationChanged
			}
		}
		var snapshot index.Snapshot
		if err := release.UnmarshalJSONField("snapshot", &snapshot); err != nil {
			return err
		}
		var previous *index.Snapshot
		if err := release.UnmarshalJSONField("previous", &previous); err != nil {
			return err
		}
		current, err := currentSnapshot(tx)
		if err != nil {
			return err
		}
		if snapshot.Version != version || !sameSnapshot(current, previous) {
			return ErrPublicationChanged
		}
		if previous != nil {
			missingSKU, err := query.MissingSKU(tx, previous.Version, version)
			if err != nil {
				return err
			}
			if missingSKU != "" {
				return fmt.Errorf("%w: %q", ErrIncompleteSnapshot, missingSKU)
			}
		}
		if err := savePointer(tx, snapshot); err != nil {
			return err
		}
		release.Set("state", published)
		return tx.Save(release)
	})
}

// Rollback requires the caller to identify the snapshot they inspected. An old
// command cannot roll back a newer publication or be applied twice.
func Rollback(app core.App, expected string) (string, error) {
	var target string
	err := app.RunInTransaction(func(tx core.App) error {
		current, err := currentSnapshot(tx)
		if err != nil {
			return err
		}
		if current == nil || current.Version != expected {
			return ErrPublicationChanged
		}
		release, err := findRelease(tx, expected)
		if err != nil {
			return err
		}
		var previous *index.Snapshot
		if err := release.UnmarshalJSONField("previous", &previous); err != nil {
			return err
		}
		if release.GetString("state") != published || previous == nil || previous.Version == expected {
			return errors.New("catalog has no previous snapshot to restore")
		}
		if err := savePointer(tx, *previous); err != nil {
			return err
		}
		release.Set("state", rolledBack)
		if err := tx.Save(release); err != nil {
			return err
		}
		target = previous.Version
		return nil
	})
	if err != nil {
		return "", err
	}
	return target, nil
}

func savePointer(app core.App, snapshot index.Snapshot) error {
	record, err := app.FindRecordById(index.CollectionName, index.PublishedID)
	if errors.Is(err, sql.ErrNoRows) {
		collection, findErr := app.FindCollectionByNameOrId(index.CollectionName)
		if findErr != nil {
			return findErr
		}
		record = core.NewRecord(collection)
		record.Id = index.PublishedID
	} else if err != nil {
		return err
	}
	record.Set("version", snapshot.Version)
	record.Set("observedAt", snapshot.ObservedAt)
	record.Set("cities", snapshot.Cities)
	return app.Save(record)
}
