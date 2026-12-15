package scan

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// Limits bounds how long one job may run.
type Limits struct {
	Quick time.Duration // quickScan
	Full  time.Duration // fullScan and apiScan
}

func (l Limits) of(scanType string) time.Duration {
	if scanType == QuickScan {
		return l.Quick
	}
	return l.Full
}

// finalReportTimeout bounds the last callback, which is sent even when the job's own context
// has ended (time limit, shutdown): management must hear how the job ended.
const finalReportTimeout = 30 * time.Second

// Runner runs one job and reports it.
type Runner struct {
	Engine   Engine
	Reporter Reporter
	Limits   Limits
}

// Run scans job within its time limit and reports the findings in batches of at most MaxBatch.
// The last batch says whether the scan succeeded: it did not when the engine failed, the time
// limit passed, ctx ended or a batch could not be delivered.
func (r Runner) Run(ctx context.Context, job Job) {
	scanCtx, cancel := context.WithTimeout(ctx, r.Limits.of(job.ScanType))
	defer cancel()

	var pending []Finding
	err := r.Engine.Scan(scanCtx, job, func(f Finding) error {
		pending = append(pending, f)
		if len(pending) < MaxBatch {
			return nil
		}
		batch := Batch{
			Findings: pending,
			More:     true,
		}
		pending = nil
		return r.Reporter.Report(scanCtx, job, batch)
	})
	if err == nil {
		err = scanCtx.Err() // an engine that returns quietly when its time is up still ran out of it
	}
	succeeded := err == nil
	if !succeeded {
		slog.Warn(
			"scan did not finish",
			"scan_job_id", job.ScanJobID,
			standard.LogError, err,
			"timed_out", errors.Is(err, context.DeadlineExceeded),
		)
	}

	final, done := context.WithTimeout(context.WithoutCancel(ctx), finalReportTimeout)
	defer done()
	err = r.Reporter.Report(final, job, Batch{
		Findings:  pending,
		Succeeded: &succeeded,
	})
	if err != nil {
		slog.Error("could not report a scan", "scan_job_id", job.ScanJobID, standard.LogError, err)
	}
}

// Abandon tells management a job will not run (the service is stopping with it still queued).
func (r Runner) Abandon(ctx context.Context, job Job) {
	failed := false
	final, done := context.WithTimeout(context.WithoutCancel(ctx), finalReportTimeout)
	defer done()
	if err := r.Reporter.Report(final, job, Batch{Succeeded: &failed}); err != nil {
		slog.Error(
			"could not report a dropped scan",
			"scan_job_id",
			job.ScanJobID,
			standard.LogError,
			err,
		)
	}
}
