package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
)

func TestCatalogEntryUsesOnlyPublishedSnapshot(t *testing.T) {
	server := New(t.TempDir(), "")
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	router, err := apis.NewRouter(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.OnServe().Trigger(&core.ServeEvent{App: server, Router: router}); err != nil {
		t.Fatal(err)
	}
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}

	const path = "/api/pilot/catalog"
	const notPublished = `{"code":"catalog_unavailable","message":"Каталог ещё не опубликован","retryable":true}`
	assertResponse := func(t *testing.T, status int, expected string) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != status {
			t.Fatalf("status = %d, want %d, response: %s", response.Code, status, response.Body)
		}
		var actual, want map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(expected), &want); err != nil {
			t.Fatal(err)
		}
		if status == http.StatusServiceUnavailable {
			id, ok := actual["requestId"].(string)
			if !ok || id == "" {
				t.Fatalf("missing requestId: %v", actual)
			}
			want["requestId"] = id
		}
		if !reflect.DeepEqual(actual, want) {
			t.Fatalf("response = %v, want %v", actual, want)
		}
	}

	// Response examples entry and not-published from the Wiki catalog contract.
	assertResponse(t, http.StatusServiceUnavailable, notPublished)
	collection, err := server.FindCollectionByNameOrId(index.CollectionName)
	if err != nil {
		t.Fatal(err)
	}
	save := func(id, version, observedAt, cities string) {
		t.Helper()
		record := core.NewRecord(collection)
		record.Id = id
		record.Set("version", version)
		record.Set("observedAt", observedAt)
		record.Set("cities", cities)
		if err := server.Save(record); err != nil {
			t.Fatal(err)
		}
	}

	save("stagingcatalog1", "draft-12", "2026-12-18T08:00:00Z", `[{"id":"draft","name":"Черновик"}]`)
	assertResponse(t, http.StatusServiceUnavailable, notPublished)

	save("activecatalog01", "snap-11", "2026-12-17T08:00:00Z", `[{"id":"ala","name":"Алматы"},{"id":"ast","name":"Астана"}]`)
	const published = `{"catalogVersion":"snap-11","observedAt":"2026-12-17T08:00:00Z","categories":["gpu","memory","cpu","motherboard","cooling","storage","case","psu","sound","accessories","peripherals"],"cities":[{"id":"ala","name":"Алматы"},{"id":"ast","name":"Астана"}]}`
	assertResponse(t, http.StatusOK, published)

	const records = "/api/collections/catalog_entry_snapshots/records"
	for _, check := range []struct{ method, path string }{
		{http.MethodGet, records},
		{http.MethodGet, records + "/stagingcatalog1"},
		{http.MethodGet, records + "/activecatalog01"},
		{http.MethodPost, records},
		{http.MethodPatch, records + "/activecatalog01"},
		{http.MethodDelete, records + "/activecatalog01"},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(check.method, check.path, nil))
		if response.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", check.method, check.path, response.Code)
		}
	}
}
