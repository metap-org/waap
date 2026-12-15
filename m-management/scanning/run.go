// Layer: APP · service. Hands a job to the scanner (action run).

package scanning

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// transition applies one workflow transition. Transition names come from entities.ScanJobEntity's
// workflow (run/start/complete/fail): this module never writes status directly, so guards, audit rows
// and outbox events all still happen.
func (s Service) transition(
	ctx context.Context,
	job action.Record,
	verb string,
	who *permission.RequestContext,
) (action.Record, error) {
	result, err := s.Records.Transition(
		ctx,
		model.ScanJobs,
		job.ID,
		action.Move{
			Action:          verb,
			ExpectedVersion: job.Version,
		},
		nil,
		who,
		nil,
	)
	if err != nil {
		return action.Record{}, fmt.Errorf("transition %s: %w", verb, err)
	}
	return result, nil
}

// ScanRun is what the run action answers.
type ScanRun struct {
	Job        action.Record `json:"job"`
	Dispatched bool          `json:"dispatched"`
	Detail     string        `json:"detail"`
}

// Service runs a scan job: hands it to the scanner and takes its results back.
type Service struct {
	// Records is the service's own backend, as the scan job always read and wrote.
	Records action.Backend
	Sink    action.Sink
	// Scanner is nil when none is deployed.
	Scanner Scanner
}

// Run is the "Run scan now" button: the declared action waf.scan_jobs.run.
//
// The job is queued first (one workflow transition), then handed to the scanner outside any
// transaction (the call can be slow), then, only if the scanner refuses it, started and failed as
// one step: a job is never left running because the second of those two moves did not happen.
func (s Service) Run(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (ScanRun, error) {
	// 1. The job exists and the caller may read it.
	got, err := s.Records.Get(ctx, model.ScanJobs, id, who)
	if err != nil {
		return ScanRun{}, err
	}
	job := got.Record

	// 2. A job already queued or running has nothing to do, and saying so beats a workflow error the
	// UI would have to translate. (run is valid from idle, completed and failed.)
	status := ""
	if job.Status != nil {
		status = *job.Status
	}
	if status == model.ScanJobQueued || status == model.ScanJobRunning {
		return ScanRun{}, action.Conflict(
			model.ErrScanAlreadyInProgress,
			"This scan job is already "+status+".",
		)
	}

	// 3. Only a zone whose ownership is proven is scanned: the scanner probes the customer's site,
	// and it must never be pointed at one nobody here has shown to be theirs.
	scan, err := s.request(ctx, who, job)
	if err != nil {
		return ScanRun{}, err
	}

	// 4. Queue it.
	queued, err := s.transition(ctx, job, model.ScanJobRun, who)
	if err != nil {
		return ScanRun{}, err
	}
	if s.Scanner == nil {
		return ScanRun{
			Job:    queued,
			Detail: "Queued. No scanner backend is configured (SCANNER_URL unset), so nothing will pick this up yet.",
		}, nil
	}

	// 5. Hand it to the scanner. Fire-and-forget by design: the scanner reports back through the
	// findings callback, so this request does not wait out a scan that can take minutes.
	answered, err := s.Scanner.Dispatch(ctx, scan)
	if err != nil {
		return ScanRun{}, action.NewError(
			http.StatusBadGateway,
			model.ErrScannerUnavailable,
			"Could not reach the scanner: "+err.Error(),
		)
	}
	if answered >= 200 && answered < 300 {
		return ScanRun{
			Job:        queued,
			Dispatched: true,
			Detail:     "Handed to scanner.",
		}, nil
	}

	// 6. The scanner refused: start and fail the job in one step.
	detail := fmt.Sprintf("Scanner rejected the request (%d)", answered)
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return ScanRun{}, err
	}
	var failed action.Record
	if err := unit.Step(ctx, "mark failed", func(ctx context.Context) error {
		running, err := s.transition(ctx, queued, model.ScanJobStart, who)
		if err != nil {
			return err
		}
		failed, err = s.transition(ctx, running, model.ScanJobFail, who)
		return err
	}); err != nil {
		return ScanRun{}, err
	}
	return ScanRun{
		Job:    failed,
		Detail: detail,
	}, unit.Close(ctx)
}

// request builds what the scanner is handed for a job, refusing a zone that is not verified.
func (s Service) request(
	ctx context.Context,
	who *permission.RequestContext,
	job action.Record,
) (ScanRequest, error) {
	zoneID, _ := stringField(job.Data[model.FieldZoneID])
	id, err := uuid.Parse(zoneID)
	if err != nil {
		return ScanRequest{}, action.Invalid(model.FieldZoneID, "This scan job names no zone.")
	}
	zone, err := s.Records.Get(ctx, model.Zones, id, who)
	if err != nil {
		return ScanRequest{}, err
	}
	verified, _ := stringField(zone.Record.Data[model.FieldVerificationStatus])
	hostname, _ := stringField(zone.Record.Data[model.FieldHostname])
	if verified != model.VerificationVerified || hostname == "" {
		return ScanRequest{}, action.Conflict(
			model.ErrZoneNotVerified,
			"Only a zone whose domain ownership is verified can be scanned.",
		)
	}
	scanType, _ := stringField(job.Data[model.FieldScanType])
	return ScanRequest{
		ScanJobID:    job.ID,
		ZoneID:       zoneID,
		ScanType:     scanType,
		Target:       hostname,
		CallbackPath: fmt.Sprintf("/internal/scan-jobs/%s/findings", job.ID),
	}, nil
}
