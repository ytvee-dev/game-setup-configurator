package app

import (
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

func init() {
	core.AppMigrations.Register(migrateFoundationUp, migrateFoundationDown, "1797552000_foundation.go")
}

func migrateFoundationUp(app core.App) error {
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		return err
	}
	users.CreateRule = nil
	if err := app.Save(users); err != nil {
		return err
	}

	// The nil access rules restrict the internal collection to PocketBase superusers.
	state := core.NewBaseCollection("service_state")
	state.Fields.Add(&core.TextField{Name: "value", Required: true})
	return app.Save(state)
}

func migrateFoundationDown(app core.App) error {
	state, err := app.FindCollectionByNameOrId("service_state")
	if err != nil {
		return err
	}
	if err := app.Delete(state); err != nil {
		return err
	}
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		return err
	}
	users.CreateRule = types.Pointer("")
	return app.Save(users)
}
