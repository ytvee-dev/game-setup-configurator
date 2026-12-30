package app

import (
	"encoding/json"
	"fmt"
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

	const body = `{"requestId":"f1","type":"compatibility","ruleId":"01.1","sku":"G1","comment":" Synthetic report "}`
	type receipt struct{ ID, RequestID string }
	accepted := func(response *httptest.ResponseRecorder) receipt {
		t.Helper()
		var result receipt
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != 201 ||
			result.ID == "" || result.RequestID != "f1" || strings.Contains(response.Body.String(), "Synthetic report") {
			t.Fatalf("unexpected receipt: %d %s (%v)", response.Code, response.Body, err)
		}
		return result
	}
	responses := make(chan *httptest.ResponseRecorder, 8)
	for range cap(responses) {
		go func() { responses <- feedbackRequest(handler, "POST", feedbackPath, body, "http://example.com") }()
	}
	first := accepted(<-responses)
	for range cap(responses) - 1 {
		if got := accepted(<-responses); got != first {
			t.Fatalf("concurrent retry returned %v, want %v", got, first)
		}
	}

	if err := server.ResetBootstrapState(); err != nil {
		t.Fatal(err)
	}
	server, handler = open()
	replay := accepted(feedbackRequest(handler, "POST", feedbackPath, body, ""))
	if replay != first {
		t.Fatalf("replay after restart: %v, want %v", replay, first)
	}
	records, err = server.FindAllRecords(feedbackCollection)
	if err != nil || len(records) != 1 || records[0].Id != first.ID ||
		records[0].GetString("comment") != "Synthetic report" || records[0].GetString("sku") != "G1" ||
		records[0].GetString("ruleId") != "01.1" || len(records[0].GetString("fingerprint")) != 64 {
		t.Fatalf("persisted feedback: count=%d, error=%v", len(records), err)
	}
	conflict := feedbackRequest(handler, "POST", feedbackPath, strings.Replace(body, "report", "correction", 1), "")
	if conflict.Code != 409 {
		t.Fatalf("conflicting replay: %d %s", conflict.Code, conflict.Body)
	}
	const recordsPath = "/api/collections/" + feedbackCollection + "/records"
	for _, test := range []struct{ method, path string }{
		{"GET", recordsPath}, {"GET", recordsPath + "/" + first.ID}, {"POST", recordsPath},
		{"PATCH", recordsPath + "/" + first.ID}, {"DELETE", recordsPath + "/" + first.ID},
	} {
		response := feedbackRequest(handler, test.method, test.path, "{}", "")
		if response.Code != 403 {
			t.Errorf("anonymous %s %s: %d", test.method, test.path, response.Code)
		}
	}
	for i := 2; i <= 60; i++ {
		rating := fmt.Sprintf(`{"requestId":"f%d","type":"rating","rating":"helpful"}`, i)
		response := feedbackRequest(handler, "POST", feedbackPath, rating, "")
		if response.Code != 201 {
			t.Fatalf("request %d: %d %s", i, response.Code, response.Body)
		}
	}
	limited := feedbackRequest(handler, "POST", feedbackPath, `{"requestId":"f61","type":"specification","comment":"fixture"}`, "")
	if limited.Code != 429 || limited.Header().Get("Retry-After") == "" ||
		!strings.Contains(limited.Body.String(), `"retryable":true`) {
		t.Fatalf("rate limit: %d %s", limited.Code, limited.Body)
	}
	if got := accepted(feedbackRequest(handler, "POST", feedbackPath, body, "")); got != first {
		t.Fatalf("rate limited replay got %v, want %v", got, first)
	}
	collection, err := server.FindCollectionByNameOrId(feedbackCollection)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Delete(collection); err != nil {
		t.Fatal(err)
	}
	unavailable := feedbackRequest(handler, "POST", feedbackPath, body, "")
	if unavailable.Code != 503 || !strings.Contains(unavailable.Body.String(), `"retryable":true`) ||
		strings.Contains(unavailable.Body.String(), feedbackCollection) {
		t.Fatalf("storage unavailable: %d %s", unavailable.Code, unavailable.Body)
	}
}
