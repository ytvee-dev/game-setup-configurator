package feedback

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/router"
)

const keepClosed = 14 * 24 * time.Hour
const keepCopy = 30 * 24 * time.Hour

type lifecycle struct {
	db       *sql.DB
	owner    [32]byte
	calendar calendar
}

const schema = `(id TEXT PRIMARY KEY, request_id TEXT UNIQUE NOT NULL, fingerprint TEXT NOT NULL,
 payload BLOB NOT NULL, created INTEGER NOT NULL, closed INTEGER)`

// Register installs a separate owner-only API and leaves intake disabled on setup errors.
func Register(event *core.ServeEvent, pilot *router.RouterGroup[*core.RequestEvent]) {
	var store *lifecycle
	if os.Getenv("GSC_FEEDBACK_ENABLED") == "1" {
		candidate, err := configure(event.App)
		if err == nil {
			err = event.App.Cron().Add("feedback-retention", "* * * * *", func() {
				if candidate.clean(time.Now()) != nil {
					event.App.Logger().Error("Feedback cleanup unavailable")
				}
			})
			if err == nil {
				store = candidate
				event.App.OnTerminate().BindFunc(func(e *core.TerminateEvent) error {
					e.App.Cron().Remove("feedback-retention")
					_ = candidate.db.Close()
					return e.Next()
				})
			} else {
				_ = candidate.db.Close()
			}
		}
		if store == nil {
			event.App.Logger().Error("Feedback intake disabled by configuration")
		}
	}
	pilot.POST("/feedback", func(e *core.RequestEvent) error {
		return post(e, store)
	}).Unbind(apis.DefaultActivityLoggerMiddlewareId)
	if store == nil {
		return
	}
	store.bindOwner(event.Router.Group("/api/internal/feedback"))
}

func (s *lifecycle) bindOwner(owner *router.RouterGroup[*core.RequestEvent]) {
	owner.Unbind(apis.DefaultActivityLoggerMiddlewareId)
	owner.BindFunc(s.authorize)
	owner.GET("", s.list)
	owner.POST("/{id}/close", s.closeTicket)
	owner.POST("/restore", s.restoreTickets)
}

func configure(app core.App) (*lifecycle, error) {
	const keyName = "GSC_FEEDBACK_OWNER_TOKEN"
	token := os.Getenv(keyName)
	if len(token) < 43 || strings.ContainsAny(token, " \t\r\n") || token == os.Getenv("GSC_SERVICE_TOKEN") {
		return nil, errors.New("owner token required")
	}
	records, err := app.FindRecordsByFilter(collectionName, "", "", 1, 0)
	if err != nil || len(records) != 0 {
		return nil, errors.New("legacy feedback requires audited transfer")
	}
	live, err := privateDir(os.Getenv("GSC_FEEDBACK_DATA_DIR"))
	if err != nil {
		return nil, err
	}
	backup, err := privateDir(os.Getenv("GSC_FEEDBACK_COPY_DIR"))
	if err != nil {
		return nil, err
	}
	main, err := filepath.EvalSymlinks(app.DataDir())
	if err != nil {
		return nil, err
	}
	main, err = filepath.Abs(main)
	if err != nil {
		return nil, err
	}
	if overlap(live, backup) || overlap(live, main) || overlap(backup, main) {
		return nil, errors.New("feedback and archive directories must be isolated")
	}
	cal, err := readCalendar(os.Getenv("GSC_FEEDBACK_CALENDAR"))
	if err != nil {
		return nil, err
	}
	return openStore(live, backup, token, cal)
}

func privateDir(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("absolute directory required")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("private feedback directory required")
	}
	return filepath.Clean(resolved), nil
}

func overlap(a, b string) bool {
	within := func(root, path string) bool {
		rel, err := filepath.Rel(root, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}

func openStore(live, backup, token string, cal calendar) (*lifecycle, error) {
	live = filepath.Join(live, "feedback.sqlite")
	backup = filepath.Join(backup, "feedback-copy.sqlite")
	if _, err := os.Lstat(live); err == nil {
		if _, err := os.Lstat(backup); err != nil {
			return nil, errors.New("feedback backup missing")
		}
	}
	for _, file := range []string{live, backup} {
		info, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) {
			f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, err
			}
			if err := f.Close(); err != nil {
				return nil, err
			}
		} else if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("private regular feedback database required")
		}
	}
	liveInfo, err := os.Stat(live)
	if err != nil {
		return nil, err
	}
	copyInfo, err := os.Stat(backup)
	if err != nil {
		return nil, err
	}
	if os.SameFile(liveInfo, copyInfo) {
		return nil, errors.New("feedback backup must be a separate file")
	}
	db, err := sql.Open("sqlite", live)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &lifecycle{db: db, owner: sha256.Sum256([]byte("Bearer " + token)), calendar: cal}
	if _, err = db.Exec("ATTACH DATABASE ? AS reserve", backup); err == nil {
		for _, name := range []string{"main", "reserve"} {
			err = initDatabase(db, name)
			if err != nil {
				break
			}
		}
	}
	if err == nil {
		_, err = s.restore(time.Now())
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func initDatabase(db *sql.DB, name string) error {
	// Atomic commits across attached databases require rollback journals.
	var journal string
	if err := db.QueryRow("PRAGMA " + name + ".journal_mode=DELETE").Scan(&journal); err != nil || journal != "delete" {
		return errors.New("feedback rollback journal unavailable")
	}
	_, err := db.Exec("PRAGMA " + name + ".secure_delete=ON; PRAGMA " + name + ".synchronous=FULL; " +
		"CREATE TABLE IF NOT EXISTS " + name + ".tickets " + schema + "; " +
		"CREATE INDEX IF NOT EXISTS " + name + ".tickets_created ON tickets(created); " +
		"CREATE INDEX IF NOT EXISTS " + name + ".tickets_closed ON tickets(closed)")
	return err
}

func (s *lifecycle) transact(now time.Time, fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM main.tickets WHERE closed <= ?", now.Add(-keepClosed).UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM reserve.tickets WHERE created <= ?", now.Add(-keepCopy).UnixMilli()); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *lifecycle) clean(now time.Time) error {
	return s.transact(now, func(*sql.Tx) error { return nil })
}

func (s *lifecycle) authorize(e *core.RequestEvent) error {
	e.Response.Header().Set("Cache-Control", "no-store")
	sum := sha256.Sum256([]byte(e.Request.Header.Get("Authorization")))
	if subtle.ConstantTimeCompare(sum[:], s.owner[:]) != 1 {
		return e.NoContent(http.StatusForbidden)
	}
	return e.Next()
}

type ticket struct {
	ID      string          `json:"id"`
	Payload json.RawMessage `json:"payload"`
	Created time.Time       `json:"createdAt"`
	Closed  *time.Time      `json:"closedAt"`
	Due     *time.Time      `json:"reviewDueAt"`
	Status  string          `json:"reviewStatus"`
}

func (s *lifecycle) list(e *core.RequestEvent) error {
	now := time.Now()
	result := make([]ticket, 0)
	err := s.transact(now, func(tx *sql.Tx) error {
		rows, err := tx.Query("SELECT id,payload,created,closed FROM main.tickets WHERE id > ? ORDER BY id LIMIT 100", e.Request.URL.Query().Get("after"))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var entry ticket
			var payload []byte
			var created int64
			var closed sql.NullInt64
			if err := rows.Scan(&entry.ID, &payload, &created, &closed); err != nil {
				return err
			}
			entry.Payload = payload
			entry.Created = time.UnixMilli(created).UTC()
			reviewAt := now
			if closed.Valid {
				date := time.UnixMilli(closed.Int64).UTC()
				entry.Closed = &date
				reviewAt = date
			}
			entry.Due = s.calendar.due(entry.Created)
			switch {
			case entry.Due == nil:
				entry.Status = "unconfirmed"
			case !reviewAt.Before(*entry.Due):
				entry.Status = "overdue"
			case closed.Valid:
				entry.Status = "closed"
			default:
				entry.Status = "open"
			}
			result = append(result, entry)
		}
		return rows.Err()
	})
	if err != nil {
		return e.NoContent(503)
	}
	return e.JSON(200, result)
}

func (s *lifecycle) closeTicket(e *core.RequestEvent) error {
	now := time.Now()
	id := e.Request.PathValue("id")
	var closed int64
	err := s.transact(now, func(tx *sql.Tx) error {
		if err := tx.QueryRow("UPDATE main.tickets SET closed=coalesce(closed,?) WHERE id=? RETURNING closed", now.UnixMilli(), id).Scan(&closed); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE reserve.tickets SET closed=? WHERE id=?", closed, id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return e.NoContent(404)
	}
	if err != nil {
		return e.NoContent(503)
	}
	return e.JSON(200, map[string]time.Time{"closedAt": time.UnixMilli(closed).UTC()})
}

func (s *lifecycle) restoreTickets(e *core.RequestEvent) error {
	count, err := s.restore(time.Now())
	if err != nil {
		return e.NoContent(503)
	}
	return e.JSON(200, map[string]int64{"restored": count})
}

func (s *lifecycle) restore(now time.Time) (count int64, err error) {
	err = s.transact(now, func(tx *sql.Tx) error {
		result, err := tx.Exec(`INSERT INTO main.tickets SELECT * FROM reserve.tickets
    WHERE created > ? AND (closed IS NULL OR closed > ?) ON CONFLICT DO NOTHING`, now.Add(-keepCopy).UnixMilli(), now.Add(-keepClosed).UnixMilli())
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		return err
	})
	return count, err
}

func (s *lifecycle) save(input submission, now time.Time) (id string, problem *failure) {
	payload, _ := json.Marshal(input)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(payload))
	err := s.transact(now, func(tx *sql.Tx) error {
		var previous string
		err := tx.QueryRow("SELECT id,fingerprint FROM main.tickets WHERE request_id=?", input.RequestID).Scan(&id, &previous)
		if err == nil {
			if previous != fingerprint {
				problem = reject(409, "request_conflict", "Этот идентификатор уже использован для другого обращения.", "requestId")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// An unexpired copy of a purged submission must not renew its retention.
		err = tx.QueryRow("SELECT id,fingerprint FROM reserve.tickets WHERE request_id=?", input.RequestID).Scan(&id, &previous)
		if err == nil {
			if previous != fingerprint {
				problem = reject(409, "request_conflict", "Этот идентификатор уже использован для другого обращения.", "requestId")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var oldest int64
		err = tx.QueryRow("SELECT created FROM main.tickets WHERE created > ? ORDER BY created DESC LIMIT 1 OFFSET ?", now.Add(-time.Minute).UnixMilli(), maxPerMinute-1).Scan(&oldest)
		if err == nil {
			problem = reject(429, "feedback_limit", "Слишком много обращений. Повторите отправку позже.", "")
			problem.Retryable = true
			problem.RetryAfterSeconds = max(1, int((oldest+60000-now.UnixMilli()+999)/1000))
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := tx.QueryRow("SELECT lower(hex(randomblob(16)))").Scan(&id); err != nil {
			return err
		}
		for _, name := range []string{"main", "reserve"} {
			if _, err := tx.Exec("INSERT INTO "+name+".tickets VALUES (?,?,?,?,?,NULL)", id, input.RequestID, fingerprint, payload, now.UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", unavailable()
	}
	return id, problem
}

func unavailable() *failure {
	f := reject(503, "feedback_unavailable", "Не удалось подтвердить отправку. Повторите попытку.", "")
	f.Retryable = true
	return f
}
