package catalog_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

func TestTargetedRetailerAuditIsAtomicAndDoesNotClaimQueue(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	seedLegacy(t, server.PocketBase, at)
	before := server.list(t, "old")
	const queued = "unrelated-retailer-run"
	if err := store.EnqueueJob(server, store.JobAssignment{
		RunID: queued, Source: store.WhiteWind, SchemaVersion: store.SchemaVersion, Sections: []string{"gpu"},
	}); err != nil {
		t.Fatal(err)
	}
	const run = store.RetailerAuditPrefix + "fixture-targeted"
	batch := func(price string) map[string]any {
		offer := fixtureOffer(at, "gpu", "Legacy SKU", "legacy-sku", "", "old", price)
		offer["stocks"] = []any{}
		raw := marshal(t, map[string]any{
			"runId": run, "source": "whiteWind", "schemaVersion": 1, "batchId": "audit-first",
			"cursor": nil, "observedAt": fixtureDate, "records": []any{offer}, "errors": []any{},
		})
		sum, err := protocol.PacketChecksum(raw)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"packet": json.RawMessage(raw), "sha256": sum}
	}
	const path = "/api/internal/stageRetailerAudit"
	body := batch("440")
	requireStatus(t, server.request(t, http.MethodPost, path, body, false).Code, http.StatusUnauthorized)
	hook := server.OnRecordUpdate(store.JobsCollection).BindFunc(func(e *core.RecordEvent) error {
		if e.Record.GetString("state") == "staged" {
			return errors.New("fixture finalization failure")
		}
		return e.Next()
	})
	requireStatus(t, server.request(t, http.MethodPost, path, body, true).Code, http.StatusInternalServerError)
	server.OnRecordUpdate(store.JobsCollection).Unbind(hook)
	if len(records(t, server.PocketBase, store.JobsCollection)) != 1 ||
		len(records(t, server.PocketBase, store.BatchesCollection)) != 0 ||
		len(records(t, server.PocketBase, store.ObservationsCollection)) != 0 {
		t.Fatal("failed audit left partial data")
	}
	parallel(t, func() error {
		if response := server.request(t, http.MethodPost, path, body, true); response.Code != http.StatusOK {
			return errors.New(response.Body.String())
		}
		return nil
	})
	requireStatus(t, server.request(t, http.MethodPost, path, batch("441"), true).Code, http.StatusConflict)
	if len(records(t, server.PocketBase, store.ObservationsCollection)) != 1 {
		t.Fatal("replayed audit produced duplicate observations")
	}
	if next := server.claim(t, store.WhiteWind); next.RunID != queued {
		t.Fatalf("ordinary claimant got %q", next.RunID)
	}
	if !reflect.DeepEqual(before, server.list(t, "old")) {
		t.Fatal("audit changed public catalog")
	}
}
