package catalog

import (
	"fmt"

	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
)

func init() {
	core.AppMigrations.Register(createImportCollections, deleteImportCollections, "1797595000_catalog_import.go")
}

func createImportCollections(app core.App) error {
	// New base collections have nil API rules. Collectors use the service routes.
	models := core.NewBaseCollection(store.ModelsCollection)
	models.Fields.Add(
		sourceField(),
		&core.TextField{Name: "brand"},
		&core.TextField{Name: "variant"},
		&core.TextField{Name: "manufacturerCode", Required: true},
		&core.TextField{Name: "revision", Required: true},
	)
	models.AddIndex("catalog_model_identity", true, "source, manufacturerCode, revision, brand, variant", "")
	models.AddIndex("catalog_model_code_revision", false, "manufacturerCode, revision", "")

	offers := core.NewBaseCollection(store.OffersCollection)
	offers.Fields.Add(sourceField(), &core.TextField{Name: "sku", Required: true})
	offers.AddIndex("catalog_offer_source_sku", true, "source, sku", "")

	jobs := core.NewBaseCollection(store.JobsCollection)
	jobs.Fields.Add(
		&core.TextField{Name: "runId", Required: true},
		sourceField(),
		&core.NumberField{Name: "schemaVersion", OnlyInt: true, Required: true},
		&core.SelectField{Name: "state", Values: []string{"queued", "claimed", "staged"}, Required: true},
		&core.TextField{Name: "workerId"},
		&core.AutodateField{Name: "created", OnCreate: true},
		jsonField("cursor"),
		jsonField("sections"),
		jsonField("models"),
		&core.NumberField{Name: "accepted", OnlyInt: true},
		jsonField("finishReport"),
	)
	jobs.AddIndex("catalog_import_run", true, "runId", "")
	jobs.AddIndex("catalog_import_claim", false, "source, state, created, id", "")
	jobs.AddIndex("catalog_import_worker", true, "source, workerId", "state = 'claimed'")

	batches := core.NewBaseCollection(store.BatchesCollection)
	batches.Fields.Add(
		relation("job", jobs, true),
		&core.TextField{Name: "batchId", Required: true},
		&core.TextField{Name: "checksum", Required: true},
		&core.TextField{Name: "observedAt", Required: true},
		&core.NumberField{Name: "accepted", OnlyInt: true},
		jsonField("cursor"),
		jsonField("errors"),
	)
	batches.AddIndex("catalog_import_batch", true, "job, batchId", "")

	observations := core.NewBaseCollection(store.ObservationsCollection)
	observations.Fields.Add(
		relation("job", jobs, true),
		relation("batch", batches, true),
		relation("offer", offers, false),
		relation("model", models, false),
		sourceField(),
		&core.NumberField{Name: "position", OnlyInt: true},
		&core.TextField{Name: "observedAt", Required: true},
		&core.TextField{Name: "checksum", Required: true},
		jsonField("payload"),
	)
	observations.AddIndex("catalog_observation_run_payload", true, "job, checksum, observedAt", "")
	observations.AddIndex("catalog_observation_offer", false, "offer", "")
	observations.AddIndex("catalog_observation_model", false, "model", "")

	for _, collection := range []*core.Collection{models, offers, jobs, batches, observations} {
		if err := app.Save(collection); err != nil {
			return fmt.Errorf("create %s: %w", collection.Name, err)
		}
	}
	return nil
}

func deleteImportCollections(app core.App) error {
	for _, name := range []string{
		store.ObservationsCollection, store.BatchesCollection, store.JobsCollection,
		store.OffersCollection, store.ModelsCollection,
	} {
		collection, err := app.FindCollectionByNameOrId(name)
		if err != nil {
			return err
		}
		if err := app.Delete(collection); err != nil {
			return fmt.Errorf("delete %s: %w", name, err)
		}
	}
	return nil
}

func sourceField() *core.SelectField {
	return &core.SelectField{
		Name: "source", Values: []string{string(store.WhiteWind), string(store.Manufacturer)}, Required: true,
	}
}

func relation(name string, collection *core.Collection, required bool) *core.RelationField {
	return &core.RelationField{Name: name, CollectionId: collection.Id, MaxSelect: 1, Required: required}
}

func jsonField(name string) *core.JSONField {
	// The existing PocketBase HTTP body limit also bounds each raw JSON value.
	return &core.JSONField{Name: name, MaxSize: 32 << 20}
}
