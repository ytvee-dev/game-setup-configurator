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

func startFeedback(app core.App, enabled bool) *lifecycle {
	live, liveErr := privateDir(os.Getenv("GSC_FEEDBACK_DATA_DIR"))
	copy, copyErr := privateDir(os.Getenv("GSC_FEEDBACK_COPY_DIR"))
	evidence, evidenceErr := privateDir(os.Getenv("GSC_FEEDBACK_EVIDENCE_DIR"))
	main, err := filepath.EvalSymlinks(app.DataDir())
	if err != nil {
		return nil
	}
	main, err = filepath.Abs(main)
	if err != nil {
		return nil
	}
	if liveErr == nil && overlap(live, main) {
		liveErr = errors.New("live overlaps PocketBase")
	}
	if copyErr == nil && overlap(copy, main) {
		copyErr = errors.New("copy overlaps PocketBase")
	}
	if liveErr == nil && copyErr == nil && overlap(live, copy) {
		return nil
	}
	if evidenceErr == nil && (overlap(evidence, live) || overlap(evidence, copy) || overlap(evidence, main)) {
		evidenceErr = errors.New("evidence directory overlaps data")
	}
	evidenceFile := ""
	if evidenceErr == nil {
		evidenceFile = filepath.Join(evidence, "feedback-evidence.sqlite")
	}
	maintain := func(now time.Time) error {
		var liveCleanup, copyCleanup error
		if liveErr == nil {
			liveCleanup = cleanExisting(filepath.Join(live, "feedback.sqlite"), evidenceFile, false, now)
		}
		if copyErr == nil {
			copyCleanup = cleanExisting(filepath.Join(copy, "feedback-copy.sqlite"), "", true, now)
		}
		return errors.Join(liveCleanup, copyCleanup)
	}
	if liveErr != nil && copyErr != nil {
		return nil
	}
	startupErr := maintain(time.Now())
	var store *lifecycle
	if enabled && startupErr == nil && evidenceErr == nil && liveErr == nil && copyErr == nil {
		store, err = configure(app, live, copy, evidence)
		if err != nil {
			app.Logger().Error("Feedback intake disabled by configuration")
		}
	}
	cleanup := maintain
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
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateMode(info) {
		return errors.New("private regular feedback database required")
	}
	return purgeExisting(path, evidence, copy, now)
}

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
	if copy {
		_, err = db.Exec("DELETE FROM tickets WHERE created <= ?", now.Add(-keepCopy).UnixMilli())
		return err
	}
	cutoff := now.Add(-keepClosed).UnixMilli()
	_, err = db.Exec("DELETE FROM tickets WHERE closed <= ?", cutoff)
	if err != nil || evidence == "" {
		return err
	}
	info, err := os.Lstat(evidence)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateMode(info) {
		return errors.New("invalid feedback evidence")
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
