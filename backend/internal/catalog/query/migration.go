package query

import "github.com/pocketbase/pocketbase/core"

const collectionName = "catalog_product_projections"

func init() {
	core.AppMigrations.Register(createCollection, deleteCollection, "1797594950_catalog_product_projections.go")
}

func createCollection(app core.App) error {
	// Nil API rules keep published and staged projections restricted to superusers.
	collection := core.NewBaseCollection(collectionName)
	collection.Fields.Add(
		&core.TextField{Name: "version", Required: true},
		&core.TextField{Name: "sku", Required: true},
		&core.TextField{Name: "category", Required: true},
		&core.JSONField{Name: "product", Required: true},
	)
	collection.AddIndex("catalog_projection_version_sku", true, "version, sku", "")
	collection.AddIndex("catalog_projection_version_category", false, "version, category", "")
	return app.Save(collection)
}

func deleteCollection(app core.App) error {
	collection, err := app.FindCollectionByNameOrId(collectionName)
	if err != nil {
		return err
	}
	return app.Delete(collection)
}
