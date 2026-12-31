package feedback

import (
	"database/sql"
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
	s, err := openStore(t.TempDir(), t.TempDir(), t.TempDir(), "synthetic-owner", calendar{})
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
	for _, table := range []string{"main.tickets", "reserve.tickets", "evidence.lifecycle"} {
		if _, err := s.db.Exec("UPDATE "+table+" SET closed=? WHERE id=?", closed.UnixMilli(), id); err != nil {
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
	s, err := openStore(t.TempDir(), t.TempDir(), t.TempDir(), token, calendar{})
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

func TestFeedbackRejectsPreCloseCopy(t *testing.T) {
	s, err := openStore(t.TempDir(), t.TempDir(), t.TempDir(), "synthetic-owner", calendar{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	now := time.Now()
	id, problem := s.save(submission{RequestID: "old-copy", Type: "rating", Rating: "helpful"}, now)
	if problem != nil {
		t.Fatal(problem)
	}
	if _, err := s.db.Exec("UPDATE evidence.lifecycle SET closed=? WHERE id=?", now.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM main.tickets WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restore(now.Add(keepClosed)); err == nil {
		t.Fatal("pre-close backup accepted without evidence")
	}
	if _, err := s.db.Exec("DELETE FROM evidence.lifecycle WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restore(now.Add(time.Hour)); err == nil {
		t.Fatal("backup accepted with missing evidence")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM main.tickets WHERE id=?", id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rejected restore changed live records: count=%d err=%v", count, err)
	}
}

func TestFeedbackDisabledMaintenance(t *testing.T) {
	live, backup, evidence := t.TempDir(), t.TempDir(), t.TempDir()
	liveFile := filepath.Join(live, "feedback.sqlite")
	backupFile := filepath.Join(backup, "feedback-copy.sqlite")
	if err := cleanExisting(liveFile, "", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(liveFile); !os.IsNotExist(err) {
		t.Fatalf("uninitialized maintenance created a file: %v", err)
	}
	s, err := openStore(live, backup, evidence, "synthetic-owner", calendar{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	now := time.Now()
	id, problem := s.save(submission{RequestID: "disabled-fixture", Type: "rating", Rating: "helpful"}, now)
	if problem != nil {
		t.Fatal(problem)
	}
	for _, table := range []string{"main.tickets", "reserve.tickets", "evidence.lifecycle"} {
		if _, err := s.db.Exec("UPDATE "+table+" SET closed=? WHERE id=?", now.UnixMilli(), id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		path string
		copy bool
		at   time.Time
	}{{liveFile, false, now.Add(keepClosed)}, {backupFile, true, now.Add(keepCopy)}} {
		if err := purgeExisting(entry.path, "", entry.copy, entry.at); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", sqliteURI(entry.path, "ro"))
		if err != nil {
			t.Fatal(err)
		}
		var count int
		err = db.QueryRow("SELECT count(*) FROM tickets").Scan(&count)
		db.Close()
		if err != nil || count != 0 {
			t.Fatalf("maintenance retained expired data: %d %v", count, err)
		}
	}
}

func TestFeedbackDisabledEvidenceRetention(t *testing.T) {
	live, backup, evidence := t.TempDir(), t.TempDir(), t.TempDir()
	s, err := openStore(live, backup, evidence, "synthetic-owner", calendar{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	now := time.Now().Truncate(time.Millisecond)
	id, problem := s.save(submission{RequestID: "expiry", Type: "rating", Rating: "helpful"}, now)
	if problem != nil {
		t.Fatal(problem)
	}
	for _, table := range []string{"main.tickets", "reserve.tickets", "evidence.lifecycle"} {
		if _, err := s.db.Exec("UPDATE "+table+" SET closed=? WHERE id=?", now.UnixMilli(), id); err != nil {
			t.Fatal(err)
		}
	}
	at := now.Add(keepCopy)
	freshID, problem := s.save(submission{RequestID: "fresh", Type: "rating", Rating: "helpful"}, at.Add(-time.Hour))
	if problem != nil {
		t.Fatal(problem)
	}
	paths := maintenancePaths{filepath.Join(live, "feedback.sqlite"), filepath.Join(backup, "feedback-copy.sqlite"), filepath.Join(evidence, "feedback-evidence.sqlite")}
	// Windows fixtures do not expose Unix permissions. Route each database operation
	// through the already-open connection and retain the production SQL and ordering.
	clean := func(at time.Time) error {
		return paths.cleanWith(at, func(path string, fn func(*sql.DB) error) error {
			db, err := sql.Open("sqlite", sqliteURI(path, "rw"))
			if err != nil {
				return err
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			return fn(db)
		})
	}
	assertEvidence := func(want int) {
		t.Helper()
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM evidence.lifecycle WHERE id=?", id).Scan(&count); err != nil || count != want {
			t.Fatalf("evidence count=%d want=%d err=%v", count, want, err)
		}
	}
	if err := clean(at.Add(-time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	assertEvidence(1)
	if err := clean(at); err != nil {
		t.Fatal(err)
	}
	assertEvidence(0)
	if _, err := s.db.Exec("DELETE FROM main.tickets WHERE id=?", freshID); err != nil {
		t.Fatal(err)
	}
	if count, err := s.restore(at); err != nil || count != 1 {
		t.Fatalf("fresh copy restore: %d %v", count, err)
	}
	// Simulate replay of an old snapshot with an apparently fresh copy date.
	if _, err := s.db.Exec("INSERT INTO reserve.tickets VALUES (?,?,?,?,?,NULL)", id, "expiry", "fixture", []byte("{}"), at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.restore(at); err == nil {
		t.Fatal("old data restored without evidence")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM main.tickets WHERE id=?", id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old live records: %d %v", count, err)
	}
}
