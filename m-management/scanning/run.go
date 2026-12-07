// Layer: APP · service. Hands a job to the scanner (action run).

package scanning

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// doTransition applies one workflow transition, mapping a service-level failure into a plain
// error. Transition names come from entities.ScanJobEntity's workflow (run/start/complete/fail)
// — this module never writes status directly, so guards, audit rows and outbox events all still
// happen.
func doTransition(
	ctx context.Context,
	records action.Backend,
	job action.Record,
	verb string,
	rc *permission.RequestContext,
) (action.Record, error) {
	result, err := records.Transition(ctx, model.ScanJobs, job.ID, verb, job.Version, nil, rc, nil)
	if err != nil {
		return action.Record{}, fmt.Errorf("transition %s: %w", verb, err)
	}
	return result, nil
}

func loadJob(
	ctx context.Context,
	w http.ResponseWriter,
	records action.Backend,
	id uuid.UUID,
	rc *permission.RequestContext,
) (action.Record, bool) {
	result, err := records.Get(ctx, model.ScanJobs, id, rc)
	if err != nil {
		web.Error(w, err)
		return action.Record{}, false
	}
	return result.Record, true
}

// scanRun is what the run action answers.
type scanRun struct {
	Job        action.Record `json:"job"`
	Dispatched bool          `json:"dispatched"`
	Detail     string        `json:"detail"`
}

// Service runs the scan job action.
type Service struct {
	// Records is the service's own backend, as the scan job always read and wrote.
	Records action.Backend
	Sink    action.Sink
	Cfg     Config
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
) (scanRun, error) {
	// 1. The job exists and the caller may read it.
	got, err := s.Records.Get(ctx, model.ScanJobs, id, who)
	if err != nil {
		return scanRun{}, err
	}
	job := got.Record

	// 2. A job already queued or running has nothing to do, and saying so beats a workflow error the
	// UI would have to translate. (run is valid from idle, completed and failed.)
	status := ""
	if job.Status != nil {
		status = *job.Status
	}
	if status == model.ScanJobQueued || status == model.ScanJobRunning {
		return scanRun{}, action.Conflict(
			model.ErrScanAlreadyInProgress,
			"This scan job is already "+status+".",
		)
	}

	// 3. Queue it.
	queued, err := doTransition(ctx, s.Records, job, model.ScanJobRun, who)
	if err != nil {
		return scanRun{}, err
	}
	scanner := s.Cfg.ScannerURL
	if scanner == "" {
		return scanRun{
			Job:    queued,
			Detail: "Queued. No scanner backend is configured (SCANNER_URL unset), so nothing will pick this up yet.",
		}, nil
	}

	// 4. Hand it to the scanner. Fire-and-forget by design: the scanner reports back through the
	// findings callback, so this request does not wait out a scan that can take minutes.
	payload := map[string]any{
		"scanJobId":       queued.ID,
		model.FieldZoneID: queued.Data[model.FieldZoneID],
		"scanType":        queued.Data[model.FieldScanType],
		"callbackPath":    fmt.Sprintf("/internal/scan-jobs/%s/findings", queued.ID),
	}
	body, _ := json.Marshal(payload)
	resp, err := httpx.NewClient(scannerTimeout).
		Post(scanner+"/scans", standard.MediaTypeJSON, bytes.NewReader(body))
	if err != nil {
		return scanRun{}, action.NewError(
			http.StatusBadGateway,
			model.ErrScannerUnavailable,
			"Could not reach the scanner: "+err.Error(),
		)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return scanRun{
			Job:        queued,
			Dispatched: true,
			Detail:     "Handed to scanner.",
		}, nil
	}

	// 5. The scanner refused: start and fail the job in one step.
	detail := fmt.Sprintf("Scanner rejected the request (%d)", resp.StatusCode)
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return scanRun{}, err
	}
	var failed action.Record
	if err := unit.Step(ctx, "mark failed", func(ctx context.Context) error {
		running, err := doTransition(ctx, s.Records, queued, model.ScanJobStart, who)
		if err != nil {
			return err
		}
		failed, err = doTransition(ctx, s.Records, running, model.ScanJobFail, who)
		return err
	}); err != nil {
		return scanRun{}, err
	}
	return scanRun{
		Job:    failed,
		Detail: detail,
	}, unit.Close(ctx)
}
