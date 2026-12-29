package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

func TestFoundationRestartAndAccess(t *testing.T) {
	const serviceToken = "test-only-service-token"
	dir := t.TempDir()
	first := New(dir, serviceToken)
	if err := first.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.ResetBootstrapState() })
	if err := first.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	collection, err := first.FindCollectionByNameOrId("service_state")
	if err != nil {
		t.Fatal(err)
	}
	record := core.NewRecord(collection)
	record.Set("value", "retained value")
	if err := first.Save(record); err != nil {
		t.Fatal(err)
	}
	if err := first.ResetBootstrapState(); err != nil {
		t.Fatal(err)
	}

	second := New(dir, serviceToken)
	if err := second.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.ResetBootstrapState() })
	if err := second.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	restored, err := second.FindRecordById("service_state", record.Id)
	if err != nil {
		t.Fatal(err)
	}
	if value := restored.GetString("value"); value != "retained value" {
		t.Fatalf("restored value = %q, want retained value", value)
	}
	router, err := apis.NewRouter(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.OnServe().Trigger(&core.ServeEvent{App: second, Router: router}); err != nil {
		t.Fatal(err)
	}
	handler, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}

	const records = "/api/collections/service_state/records"
	const service = "/api/internal/health"
	tests := []struct {
		name, method, path, authorization string
		status                            int
	}{
		{"anonymous list", "GET", records, "", http.StatusForbidden},
		{"anonymous view", "GET", records + "/" + record.Id, "", http.StatusForbidden},
		{"anonymous create", "POST", records, "", http.StatusForbidden},
		{"anonymous update", "PATCH", records + "/" + record.Id, "", http.StatusForbidden},
		{"anonymous delete", "DELETE", records + "/" + record.Id, "", http.StatusForbidden},
		{"anonymous registration", "POST", "/api/collections/users/records", "", http.StatusForbidden},
		{"service token cannot read raw records", "GET", records, "Bearer " + serviceToken, http.StatusForbidden},
		{"anonymous service", "GET", service, "", http.StatusUnauthorized},
		{"invalid service token", "GET", service, "Bearer wrong", http.StatusUnauthorized},
		{"authorized service", "GET", service, "Bearer " + serviceToken, http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(`{"value":"changed"}`))
			request.Header.Set("Content-Type", "application/json")
			if test.authorization != "" {
				request.Header.Set("Authorization", test.authorization)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d, response: %s", response.Code, test.status, response.Body.String())
			}
		})
	}
}
