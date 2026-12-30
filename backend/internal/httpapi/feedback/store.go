package feedback

import "github.com/pocketbase/pocketbase/core"

const (
	collectionName = "pilot_feedback"
	maxComment     = 1000
	maxReference   = 128
	maxPerMinute   = 60
)

func init() {
	core.AppMigrations.Register(createCollection, deleteCollection, "1798632000_pilot_feedback.go")
}

func createCollection(app core.App) error {
	// Nil API access rules reserve direct access for PocketBase superusers.
	collection := core.NewBaseCollection(collectionName)
	collection.Fields.Add(
		&core.TextField{Name: "requestId", Required: true, Max: 128},
		&core.TextField{Name: "fingerprint", Required: true, Max: 64, Hidden: true},
		&core.SelectField{Name: "type", Required: true, Values: []string{"rating", "specification", "compatibility"}},
		&core.SelectField{Name: "rating", Values: []string{"helpful", "not_helpful"}},
		&core.TextField{Name: "comment", Max: maxComment},
		&core.TextField{Name: "sku", Max: maxReference},
		&core.TextField{Name: "ruleId", Max: maxReference},
		&core.TextField{Name: "answerId", Max: maxReference},
		&core.AutodateField{Name: "created", OnCreate: true},
	)
	collection.AddIndex("pilot_feedback_request", true, "requestId", "")
	collection.AddIndex("pilot_feedback_created", false, "created", "")
	return app.Save(collection)
}

func deleteCollection(app core.App) error {
	collection, err := app.FindCollectionByNameOrId(collectionName)
	if err != nil {
		return err
	}
	return app.Delete(collection)
}

func ProtectLegacy(app core.App) {
	deny := func(e *core.RecordRequestEvent) error { return e.ForbiddenError("", nil) }
	app.OnRecordsListRequest(collectionName).BindFunc(func(e *core.RecordsListRequestEvent) error {
		return e.ForbiddenError("", nil)
	})
	app.OnRecordViewRequest(collectionName).BindFunc(deny)
	app.OnRecordCreateRequest(collectionName).BindFunc(deny)
	app.OnRecordUpdateRequest(collectionName).BindFunc(deny)
	app.OnRecordDeleteRequest(collectionName).BindFunc(deny)
}
