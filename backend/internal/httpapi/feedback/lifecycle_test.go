package feedback

import (
	"fmt"
	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFeedbackLifecycle(t *testing.T) {
	s, err := openStore(t.TempDir(), t.TempDir(), "synthetic-owner", calendar{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	input := submission{RequestID: "fixture", Type: "rating", Rating: "helpful"}
	id, problem := s.save(input, now)
	if id == "" || problem != nil {
		t.Fatalf("save: %q %+v", id, problem)
	}
	for i := 1; i < 60; i++ {
		next := input
		next.RequestID = fmt.Sprint(i)
		if _, problem := s.save(next, now); problem != nil {
			t.Fatalf("save %d: %+v", i, problem)
		}
	}
	next := input
	next.RequestID = "limited"
	if _, problem := s.save(next, now.Add(time.Minute-time.Millisecond)); problem == nil || problem.status != 429 {
		t.Fatalf("limit: %+v", problem)
	}
	if replay, problem := s.save(input, now.Add(time.Second)); replay != id || problem != nil {
		t.Fatalf("replay: %q %+v", replay, problem)
	}
	conflict := input
	conflict.Rating = "not_helpful"
	if _, problem := s.save(conflict, now); problem == nil || problem.status != 409 {
		t.Fatalf("conflict: %+v", problem)
	}
	if _, problem := s.save(next, now.Add(time.Minute)); problem != nil {
		t.Fatalf("limit boundary: %+v", problem)
	}

	closed := now.Add(24 * time.Hour)
	for _, table := range []string{"main", "reserve"} {
		if _, err := s.db.Exec("UPDATE "+table+".tickets SET closed=? WHERE id=?", closed.UnixMilli(), id); err != nil {
			t.Fatal(err)
		}
	}
	assertCount := func(table string, want int) {
		t.Helper()
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM "+table+".tickets WHERE id=?", id).Scan(&count); err != nil || count != want {
			t.Fatalf("%s count=%d want=%d err=%v", table, count, want, err)
		}
	}
	if _, err := s.db.Exec("DELETE FROM main.tickets WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restore(closed.Add(keepClosed - time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	assertCount("main", 1)
	if _, err := s.restore(closed.Add(keepClosed)); err != nil {
		t.Fatal(err)
	}
	assertCount("main", 0)
	assertCount("reserve", 1)
	if replay, problem := s.save(input, closed.Add(keepClosed)); replay != id || problem != nil {
		t.Fatalf("expired replay: %q %+v", replay, problem)
	}
	assertCount("main", 0)
	if err := s.clean(now.Add(keepCopy - time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	assertCount("reserve", 1)
	if _, err := s.restore(now.Add(keepCopy)); err != nil {
		t.Fatal(err)
	}
	assertCount("main", 0)
	assertCount("reserve", 0)
}

func TestFeedbackCalendarCoverage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "calendar.json")
	if err := os.WriteFile(path, []byte(`{"from":"2027-01-01","through":"2027-01-06","overrides":{"2027-01-02":true,"2027-01-04":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := readCalendar(path)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2027, 1, 1, 16, 0, 0, 0, time.UTC)
	want := time.Date(2027, 1, 6, 19, 0, 0, 0, time.UTC)
	if due := c.due(created); due == nil || !due.Equal(want) {
		t.Fatalf("due=%v want=%v", due, want)
	}
	if due := c.due(created.Add(24 * time.Hour)); due != nil {
		t.Fatalf("unknown deadline: %v", due)
	}
}

func TestFeedbackOwnerRoutes(t *testing.T) {
	const token = "synthetic-owner"
	s, err := openStore(t.TempDir(), t.TempDir(), token, calendar{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	id, problem := s.save(submission{RequestID: "owner-fixture", Type: "specification", Comment: "private fixture"}, time.Now())
	if problem != nil {
		t.Fatalf("save: %+v", problem)
	}
	routes, err := apis.NewRouter(pocketbase.New())
	if err != nil {
		t.Fatal(err)
	}
	s.bindOwner(routes.Group("/feedback"))
	handler, err := routes.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, credential string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	if denied := send("GET", "/feedback", "wrong"); denied.Code != 403 || strings.Contains(denied.Body.String(), "private fixture") {
		t.Fatalf("owner access not enforced: %d", denied.Code)
	}
	if list := send("GET", "/feedback", token); list.Code != 200 || !strings.Contains(list.Body.String(), "private fixture") || !strings.Contains(list.Body.String(), "unconfirmed") {
		t.Fatalf("owner list: %d %s", list.Code, list.Body)
	}
	first := send("POST", "/feedback/"+id+"/close", token)
	again := send("POST", "/feedback/"+id+"/close", token)
	if first.Code != 200 || again.Code != 200 || first.Body.String() != again.Body.String() {
		t.Fatalf("close: %d %s, again %d %s", first.Code, first.Body, again.Code, again.Body)
	}
	var live, copy int64
	if err := s.db.QueryRow("SELECT main.tickets.closed,reserve.tickets.closed FROM main.tickets JOIN reserve.tickets USING(id)").Scan(&live, &copy); err != nil || live <= 0 || live != copy {
		t.Fatalf("closure not replicated: %d %d %v", live, copy, err)
	}
}
