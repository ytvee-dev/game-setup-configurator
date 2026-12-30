package feedback

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

func privateMode(info os.FileInfo) bool { return info.Mode().Perm()&0077 == 0 }

type maintenancePaths struct {
	live, copy, evidence string
}

func inspectMaintenance(dataDir string) (maintenancePaths, error) {
	var paths maintenancePaths
	main, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return paths, err
	}
	main, err = filepath.Abs(main)
	if err != nil {
		return paths, err
	}
	live, liveErr := privateDir(os.Getenv("GSC_FEEDBACK_DATA_DIR"))
	copy, copyErr := privateDir(os.Getenv("GSC_FEEDBACK_COPY_DIR"))
	evidence, evidenceErr := privateDir(os.Getenv("GSC_FEEDBACK_EVIDENCE_DIR"))
	if liveErr == nil && overlap(live, main) {
		liveErr = errors.New("live overlaps PocketBase")
	}
	if copyErr == nil && overlap(copy, main) {
		copyErr = errors.New("copy overlaps PocketBase")
	}
	if liveErr == nil && copyErr == nil && overlap(live, copy) {
		return paths, errors.New("feedback directories overlap")
	}
	if evidenceErr == nil && (overlap(evidence, live) || overlap(evidence, copy) || overlap(evidence, main)) {
		evidenceErr = errors.New("evidence directory overlaps data")
	}
	if liveErr == nil {
		paths.live = filepath.Join(live, "feedback.sqlite")
	}
	if copyErr == nil {
		paths.copy = filepath.Join(copy, "feedback-copy.sqlite")
	}
	if evidenceErr == nil {
		paths.evidence = filepath.Join(evidence, "feedback-evidence.sqlite")
	}
	return paths, errors.Join(liveErr, copyErr, evidenceErr)
}

// MaintainOffline performs one pass without bootstrapping PocketBase or opening HTTP.
func MaintainOffline(dataDir string) error {
	paths, err := inspectMaintenance(dataDir)
	if err != nil {
		return err
	}
	return paths.clean(time.Now())
}

func (p maintenancePaths) clean(now time.Time) error {
	if p.evidence != "" {
		info, err := os.Lstat(p.evidence)
		if errors.Is(err, os.ErrNotExist) {
			p.evidence = ""
		} else if err != nil || !info.Mode().IsRegular() || !privateMode(info) {
			return errors.Join(errors.New("invalid feedback evidence"), maintenancePaths{live: p.live, copy: p.copy}.cleanWith(now, cleanExistingDatabase))
		}
	}
	return p.cleanWith(now, cleanExistingDatabase)
}

func (p maintenancePaths) cleanWith(now time.Time, open func(string, func(*sql.DB) error) error) error {
	cleanTickets := func(path, evidence string, copy bool) error {
		return open(path, func(db *sql.DB) error { return purgeDatabase(db, evidence, copy, now) })
	}
	err := errors.Join(cleanTickets(p.live, p.evidence, false), cleanTickets(p.copy, "", true))
	// Keep evidence if either data directory could not be inspected or cleaned.
	if err != nil || p.live == "" || p.copy == "" || p.evidence == "" {
		return err
	}
	return open(p.evidence, func(db *sql.DB) error {
		_, err := db.Exec("DELETE FROM lifecycle"+evidenceExpiry, now.Add(-keepCopy).UnixMilli(), now.Add(-keepClosed).UnixMilli())
		return err
	})
}

func startFeedback(app core.App, enabled bool) *lifecycle {
	paths, configErr := inspectMaintenance(app.DataDir())
	if paths.live == "" && paths.copy == "" {
		return nil
	}
	startupErr := paths.clean(time.Now())
	var store *lifecycle
	if enabled && startupErr == nil && configErr == nil {
		var err error
		store, err = configure(app, filepath.Dir(paths.live), filepath.Dir(paths.copy), filepath.Dir(paths.evidence))
		if err != nil {
			app.Logger().Error("Feedback intake disabled by configuration")
		}
	}
	cleanup := paths.clean
	if store != nil {
		cleanup = store.clean
	}
	if err := app.Cron().Add("feedback-retention", "* * * * *", func() {
		if cleanup(time.Now()) != nil {
			app.Logger().Error("Feedback cleanup unavailable")
		}
	}); err != nil {
		if store != nil {
			_ = store.db.Close()
		}
		return nil
	}
	app.OnTerminate().BindFunc(func(e *core.TerminateEvent) error {
		e.App.Cron().Remove("feedback-retention")
		if store != nil {
			_ = store.db.Close()
		}
		return e.Next()
	})
	if startupErr != nil {
		app.Logger().Error("Feedback cleanup unavailable")
	}
	return store
}

// In disabled mode cleanup may open existing files but SQLite must never create any.
func cleanExisting(path, evidence string, copy bool, now time.Time) error {
	return cleanExistingDatabase(path, func(db *sql.DB) error { return purgeDatabase(db, evidence, copy, now) })
}

func cleanExistingDatabase(path string, clean func(*sql.DB) error) error {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateMode(info) {
		return errors.New("private regular feedback database required")
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := setPragmas(db, "main"); err != nil {
		return err
	}
	return clean(db)
}

// purgeExisting is used by fixtures on platforms without POSIX mode bits.
func purgeExisting(path, evidence string, copy bool, now time.Time) error {
	db, err := sql.Open("sqlite", sqliteURI(path, "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := setPragmas(db, "main"); err != nil {
		return err
	}
	return purgeDatabase(db, evidence, copy, now)
}

func purgeDatabase(db *sql.DB, evidence string, copy bool, now time.Time) error {
	if copy {
		_, err := db.Exec("DELETE FROM tickets WHERE created <= ?", now.Add(-keepCopy).UnixMilli())
		return err
	}
	cutoff := now.Add(-keepClosed).UnixMilli()
	_, err := db.Exec("DELETE FROM tickets WHERE closed <= ?", cutoff)
	if err != nil || evidence == "" {
		return err
	}
	if _, err = db.Exec("ATTACH DATABASE ? AS evidence", sqliteURI(evidence, "ro")); err != nil {
		return err
	}
	_, err = db.Exec("DELETE FROM tickets WHERE id IN (SELECT id FROM evidence.lifecycle WHERE closed <= ?)", cutoff)
	return err
}

func sqliteURI(path, mode string) string {
	path = filepath.ToSlash(path)
	if path[0] != '/' {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode}).String()
}
