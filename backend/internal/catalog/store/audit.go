package store

import (
	"errors"
	"strings"

	"github.com/pocketbase/pocketbase/core"
)

const RetailerAuditPrefix = "audit-retailer-prices-"

// StageRetailerAudit owns the complete lifecycle of one private, non-scheduled run.
func StageRetailerAudit(app core.App, batch Batch, sections []string, finish FinishReport) (int, error) {
	if batch.Source != WhiteWind || !strings.HasPrefix(batch.RunID, RetailerAuditPrefix) ||
		batch.RunID == RetailerAuditPrefix || batch.Cursor != nil || len(batch.Records) == 0 {
		return 0, ErrJobConflict
	}
	var accepted int
	err := app.RunInTransaction(func(tx core.App) error {
		job, err := findJob(tx, batch.JobRef)
		switch {
		case errors.Is(err, ErrJobNotFound):
			if err := EnqueueJob(tx, JobAssignment{
				RunID: batch.RunID, Source: batch.Source, SchemaVersion: batch.SchemaVersion, Sections: sections,
			}); err != nil {
				return err
			}
			job, err = findJob(tx, batch.JobRef)
			if err != nil {
				return err
			}
			job.Set("state", claimed)
			job.Set("workerId", "retailer-audit")
			if err := tx.Save(job); err != nil {
				return err
			}
		case err != nil:
			return err
		case job.GetString("state") != staged || job.GetString("workerId") != "retailer-audit":
			return ErrJobConflict
		}
		accepted, err = AcceptBatch(tx, batch)
		if err != nil {
			return err
		}
		return FinishJob(tx, finish)
	})
	return accepted, err
}
