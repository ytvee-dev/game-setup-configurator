package index

import "github.com/pocketbase/pocketbase/core"

func init() {
	core.AppMigrations.Register(createCollection, deleteCollection, "1797594900_catalog_entry_snapshots.go")
}

func createCollection(app core.App) error {
	// Nil API rules keep both published and staging rows restricted to superusers.
	collection := core.NewBaseCollection(CollectionName)
	collection.Fields.Add(
		&core.TextField{Name: "version", Required: true},
		&core.DateField{Name: "observedAt", Required: true},
		&core.JSONField{Name: "cities", Required: true},
	)
	return app.Save(collection)
}

func deleteCollection(app core.App) error {
	collection, err := app.FindCollectionByNameOrId(CollectionName)
	if err != nil {
		return err
	}
	return app.Delete(collection)
}
