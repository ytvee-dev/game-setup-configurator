package catalog_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/publish"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/store"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

func TestEstimateOperatorAuthorizesOnlySuperusers(t *testing.T) {
	server := openServer(t, "")
	const path = "/api/internal/catalog-operator/estimate"
	body := map[string]string{"action": "prepare", "version": "missing", "run": "missing"}
	for _, service := range []bool{false, true} {
		requireStatus(t, server.request(t, http.MethodPost, path, body, service).Code, http.StatusUnauthorized)
	}
	users, err := server.FindCollectionByNameOrId(core.CollectionNameSuperusers)
	if err != nil {
		t.Fatal(err)
	}
	user := core.NewRecord(users)
	user.SetEmail("operator@example.test")
	user.SetPassword("fixture-password")
	if err := server.Save(user); err != nil {
		t.Fatal(err)
	}
	token, err := user.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(marshal(t, body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.handler.ServeHTTP(response, request)
	requireStatus(t, response.Code, http.StatusConflict)
}

func TestEstimateActivationRequiresCurrentPublishedVersion(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	active := seedLegacy(t, server.PocketBase, at)
	collection, err := server.FindCollectionByNameOrId("catalog_releases")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		version string
		state   string
		want    error
	}{
		{active, "published", nil},
		{"superseded-estimate", "published", publish.ErrPublicationChanged},
		{"rolled-back-estimate", "rolled_back", publish.ErrPublicationChanged},
	} {
		row := core.NewRecord(collection)
		row.Set("version", entry.version)
		row.Set("retailerRun", store.RetailerAuditPrefix+entry.version)
		row.Set("digest", entry.version)
		row.Set("state", entry.state)
		row.Set("snapshot", map[string]any{"version": entry.version, "observedAt": at})
		if err := server.Save(row); err != nil {
			t.Fatal(err)
		}
		if got := publish.ActivateEstimateRefresh(server, entry.version, at); !errors.Is(got, entry.want) {
			t.Fatalf("%s: got %v, want %v", entry.version, got, entry.want)
		}
		if got := server.list(t, "old").Version; got != active {
			t.Fatalf("replay changed active version from %q to %q", active, got)
		}
	}
}

func TestEstimateRefreshRejectsWrongBaseAndMissingPassport(t *testing.T) {
	server := openServer(t, "")
	at := fixtureTime(t)
	base := seedLegacy(t, server.PocketBase, at)
	before := server.list(t, "old")
	offer := fixtureOffer(at.Add(time.Hour), "gpu", "Legacy SKU", "legacy-sku", "", "old", "440")
	offer["stocks"] = []any{}
	offer["priceEvidence"] = map[string]any{
		"type": "national_estimate", "currency": "KZT", "availabilitySignal": "InStock",
		"rawSha256": strings.Repeat("a", 64), "previousPriceKzt": 440, "previousObservedAt": at,
	}
	const run = store.RetailerAuditPrefix + "estimate-fixture"
	raw := marshal(t, map[string]any{
		"runId": run, "source": "whiteWind", "schemaVersion": 1, "batchId": "audit", "cursor": nil,
		"observedAt": at.Add(time.Hour), "records": []any{offer}, "errors": []any{},
	})
	sum, err := protocol.PacketChecksum(raw)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, server.request(t, http.MethodPost, "/api/internal/stageRetailerAudit",
		map[string]any{"packet": json.RawMessage(raw), "sha256": sum}, true).Code, http.StatusOK)
	if _, err := publish.StageEstimateRefresh(server, "wrong-version", run, at.Add(time.Hour)); !errors.Is(err, publish.ErrPublicationChanged) {
		t.Fatalf("wrong base: %v", err)
	}
	releases, err := server.FindCollectionByNameOrId("catalog_releases")
	if err != nil {
		t.Fatal(err)
	}
	legacy := core.NewRecord(releases)
	legacy.Set("version", base)
	legacy.Set("retailerRun", "fixture-baseline")
	legacy.Set("digest", "fixture-baseline")
	legacy.Set("state", "published")
	legacy.Set("snapshot", map[string]any{"version": base, "observedAt": at})
	if err := server.Save(legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := publish.StageEstimateRefresh(server, base, run, at.Add(26*time.Hour)); !errors.Is(err, publish.ErrIncompleteSnapshot) {
		t.Fatalf("legacy projection without admitted passport: %v", err)
	}
	if !reflect.DeepEqual(before, server.list(t, "old")) {
		t.Fatal("rejected estimate changed active projection")
	}

	// Seed a prepared ledger directly to test the review gate independently
	// of passport admission above.
	const candidate = "estimate-review-fixture"
	products, err := query.ReadProjections(server, base)
	if err != nil {
		t.Fatal(err)
	}
	list := make([]query.Projection, 0, len(products))
	for _, projection := range products {
		list = append(list, *projection)
	}
	if err := query.StageVersion(server, candidate, list); err != nil {
		t.Fatal(err)
	}
	snapshot, err := index.ReadPublished(server)
	if err != nil {
		t.Fatal(err)
	}
	next := core.NewRecord(releases)
	next.Set("version", candidate)
	next.Set("retailerRun", run)
	next.Set("digest", candidate)
	next.Set("state", "prepared")
	next.Set("previous", snapshot)
	snapshot.Version = candidate
	next.Set("snapshot", snapshot)
	if err := server.Save(next); err != nil {
		t.Fatal(err)
	}
	digest, err := publish.ReviewEstimate(server, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := publish.ActivateReviewedEstimate(server, candidate, digest+"x", at.Add(time.Hour)); !errors.Is(err, publish.ErrPublicationChanged) {
		t.Fatalf("wrong digest: %v", err)
	}
	if err := publish.ActivateReviewedEstimate(server, candidate, digest, at.Add(26*time.Hour)); !errors.Is(err, publish.ErrPublicationChanged) {
		t.Fatalf("expired evidence: %v", err)
	}
	if err := publish.ActivateReviewedEstimate(server, candidate, digest, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := server.list(t, "old").Version; got != candidate {
		t.Fatalf("published version %q, want %q", got, candidate)
	}
	if restored, err := publish.RollbackEstimate(server, candidate); err != nil || restored != base {
		t.Fatalf("restore: %q, %v", restored, err)
	}
	if !reflect.DeepEqual(before, server.list(t, "old")) {
		t.Fatal("rollback did not restore the original projection")
	}
}
