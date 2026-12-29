package publish

import (
	"errors"

	"github.com/pocketbase/pocketbase/core"
)

const (
	releasesCollection  = "catalog_releases"
	passportsCollection = "catalog_release_passports"
)

func init() {
	// Keep the import collection migration last on a clean database. Neither
	// collection here requires an import or projection schema foreign key.
	core.AppMigrations.Register(createCollections, deleteCollections, "1797594975_catalog_publication.go")
}

func createCollections(app core.App) error {
	releases := core.NewBaseCollection(releasesCollection)
	releases.Fields.Add(
		&core.TextField{Name: "version", Required: true},
		&core.TextField{Name: "retailerRun", Required: true},
		&core.TextField{Name: "digest", Required: true},
		&core.SelectField{Name: "state", Required: true, Values: []string{prepared, published, rolledBack}},
		&core.JSONField{Name: "snapshot", Required: true},
		&core.JSONField{Name: "previous"},
	)
	releases.AddIndex("catalog_release_version", true, "version", "")
	releases.AddIndex("catalog_release_retailer_run", false, "retailerRun, state", "")

	passports := core.NewBaseCollection(passportsCollection)
	passports.Fields.Add(
		&core.RelationField{Name: "release", CollectionId: releases.Id, MaxSelect: 1, Required: true},
		&core.TextField{Name: "sku", Required: true},
		&core.JSONField{Name: "input", Required: true, MaxSize: 32 << 20},
		&core.JSONField{Name: "result", MaxSize: 32 << 20},
	)
	passports.AddIndex("catalog_release_passport", true, "release, sku", "")

	if err := app.Save(releases); err != nil {
		return err
	}
	return app.Save(passports)
}

func deleteCollections(app core.App) error {
	rows, err := app.FindRecordsByFilter(releasesCollection, "", "", 1, 0)
	if err != nil {
		return err
	}
	if len(rows) != 0 {
		return errors.New("catalog release history exists; use catalog-rollback for an operational rollback")
	}
	for _, name := range []string{passportsCollection, releasesCollection} {
		collection, err := app.FindCollectionByNameOrId(name)
		if err != nil {
			return err
		}
		if err := app.Delete(collection); err != nil {
			return err
		}
	}
	return nil
}
