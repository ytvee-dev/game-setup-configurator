package catalog_test

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/manufacturers"
	jobs "github.com/ytvee-dev/gaming-setup-configurator-backend/internal/jobs/catalog"
)

func TestRetailerPriceAuditStaysOutsidePublication(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	const run = "audit-retailer-prices-fixture"
	active := seedLegacy(t, server.PocketBase, at)
	before := server.list(t, "old")
	if err := store.EnqueueJob(server, store.JobAssignment{
		RunID: run, Source: store.WhiteWind, SchemaVersion: store.SchemaVersion, Sections: []string{"gpu"},
	}); err != nil {
		t.Fatal(err)
	}
	job := server.claim(t, store.WhiteWind)
	if job.RunID != run {
		t.Fatalf("claimed %q, want %q", job.RunID, run)
	}
	offer := fixtureOffer(at, "gpu", "Legacy SKU", "legacy-sku", "", "old", "440")
	offer["stocks"] = []any{}
	offer["fields"] = []any{}
	offer["priceEvidence"] = map[string]string{"currency": "KZT", "type": "national_estimate", "availabilitySignal": "InStock"}
	for range 2 {
		server.sendBatch(t, job, "observation-1", "", fixtureDate, []any{offer}, []any{})
	}
	requireStatus(t, server.finish(t, job, "", true, 2, []any{}), http.StatusUnprocessableEntity)
	requireStatus(t, server.finish(t, job, "", true, 1, []any{}), http.StatusOK)
	record, err := server.FindFirstRecordByData(store.JobsCollection, "runId", run)
	if err != nil {
		t.Fatal(err)
	}
	if record.GetString("state") != "staged" || record.GetInt("accepted") != 1 {
		t.Fatalf("unexpected audit receipt: %s (%d)", record.GetString("state"), record.GetInt("accepted"))
	}
	if version, err := jobs.Prepare(server, fixturePolicy(), at, manufacturers.VerifiedMissing); version != "" || err != nil {
		t.Fatalf("audit entered publication: %q, %v", version, err)
	}
	if _, err := publish.Rollback(server, run); !errors.Is(err, publish.ErrPublicationChanged) {
		t.Fatalf("rollback of never activated audit: %v", err)
	}
	if after := server.list(t, "old"); after.Version != active || !reflect.DeepEqual(before, after) {
		t.Fatal("audit changed the public catalog")
	}
}
