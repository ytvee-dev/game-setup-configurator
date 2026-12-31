package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

const feedbackPath = "/api/pilot/feedback"
const feedbackCollection = "pilot_feedback"

func feedbackRequest(handler http.Handler, method, path, body, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestFeedbackIntake(t *testing.T) {
	t.Setenv("GSC_FEEDBACK_ENABLED", "0")
	dir := t.TempDir()
	open := func() (core.App, http.Handler) {
		server := New(dir, "")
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
		return server, handler
	}
	server, handler := open()

	for _, test := range []struct {
		name, body, origin, code, field string
		status                          int
	}{
		{"missing rating", `{"requestId":"f1","type":"rating"}`, "", "required", "rating", 422},
		{"missing description", `{"requestId":"f1","type":"specification","comment":"  "}`, "", "required", "comment", 422},
		{"invalid type", `{"requestId":"f1","type":1}`, "", "invalid_type", "type", 400},
		{"null", `{"requestId":"f1","type":"rating","rating":null}`, "", "invalid_type", "rating", 400},
		{"extra payload", `{"requestId":"f1","type":"rating","rating":"helpful","history":"private fixture"}`, "", "unknown_field", "", 400},
		{"too long", `{"requestId":"f1","type":"compatibility","comment":"` + strings.Repeat("я", 1001) + `"}`, "", "invalid_value", "comment", 422},
		{"too large", strings.Repeat(" ", 16<<10) + "{}", "", "body_too_large", "", 413},
		{"invalid JSON", "{} {}", "", "invalid_json", "", 400},
		{"cross origin", `{"requestId":"f1","type":"rating","rating":"helpful"}`, "https://other.invalid", "invalid_origin", "", 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := feedbackRequest(handler, "POST", feedbackPath, test.body, test.origin)
			var result struct{ Code, Field, RequestID string }
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if response.Code != test.status || result.Code != test.code || result.Field != test.field ||
				strings.Contains(response.Body.String(), "private fixture") {
				t.Fatalf("unexpected response: %d %s", response.Code, response.Body)
			}
		})
	}
	records, err := server.FindAllRecords(feedbackCollection)
	if err != nil || len(records) != 0 {
		t.Fatalf("validation wrote records: count=%d, error=%v", len(records), err)
	}

	response := feedbackRequest(handler, "POST", feedbackPath, `{"requestId":"f1","type":"rating","rating":"helpful"}`, "")
	if response.Code != 503 || !strings.Contains(response.Body.String(), "feedback_unavailable") {
		t.Fatalf("unconfigured intake: %d %s", response.Code, response.Body)
	}
	users, err := server.FindCollectionByNameOrId("_superusers")
	if err != nil {
		t.Fatal(err)
	}
	admin := core.NewRecord(users)
	admin.SetEmail("feedback-fixture@example.invalid")
	admin.SetPassword("synthetic-test-password")
	if err := server.Save(admin); err != nil {
		t.Fatal(err)
	}
	token, err := admin.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	const recordsPath = "/api/collections/" + feedbackCollection + "/records"
	for _, method := range []string{"GET", "POST"} {
		request := httptest.NewRequest(method, recordsPath, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("superuser %s legacy feedback: %d", method, response.Code)
		}
	}
}
