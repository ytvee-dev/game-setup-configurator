package feedback

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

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

func save(app core.App, input submission) (string, *failure) {
	// A fixed array makes the persisted fingerprint independent of Go field names.
	body, _ := json.Marshal([6]string{input.Type, input.Rating, input.Comment, input.SKU, input.RuleID, input.AnswerID})
	sum := sha256.Sum256(body)
	fingerprint := hex.EncodeToString(sum[:])
	var id string
	var problem *failure

	err := app.RunInTransaction(func(tx core.App) error {
		previous, err := tx.FindFirstRecordByData(collectionName, "requestId", input.RequestID)
		if err == nil {
			if previous.GetString("fingerprint") == fingerprint {
				id = previous.Id
			} else {
				problem = reject(409, "request_conflict", "Этот идентификатор уже использован для другого обращения.", "requestId")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		now := types.NowDateTime()
		cutoff := now.Add(-time.Minute)
		recent, err := tx.FindRecordsByFilter(collectionName, "created > {:cutoff}", "-created", maxPerMinute, 0,
			dbx.Params{"cutoff": cutoff.String()})
		if err != nil {
			return err
		}
		if len(recent) == maxPerMinute {
			left := recent[len(recent)-1].GetDateTime("created").Add(time.Minute).Sub(now)
			problem = reject(429, "feedback_limit", "Слишком много обращений. Повторите отправку позже.", "")
			problem.Retryable = true
			problem.RetryAfterSeconds = max(1, int((left+time.Second-1)/time.Second))
			return nil
		}

		collection, err := tx.FindCollectionByNameOrId(collectionName)
		if err != nil {
			return err
		}
		record := core.NewRecord(collection)
		record.Set("requestId", input.RequestID)
		record.Set("fingerprint", fingerprint)
		record.Set("type", input.Type)
		record.Set("rating", input.Rating)
		record.Set("comment", input.Comment)
		record.Set("sku", input.SKU)
		record.Set("ruleId", input.RuleID)
		record.Set("answerId", input.AnswerID)
		if err := tx.Save(record); err != nil {
			return err
		}
		id = record.Id
		return nil
	})
	if err != nil {
		problem = reject(503, "feedback_unavailable", "Не удалось подтвердить отправку. Повторите попытку.", "")
		problem.Retryable = true
		return "", problem
	}
	return id, problem
}
