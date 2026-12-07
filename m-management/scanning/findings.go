// Layer: APP · service. What the scanner posts back.

package scanning

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// maxFindingsPerCall bounds the rows one callback writes (the request body is already capped).
const maxFindingsPerCall = 500

// Finding is one result a scanner reports.
type Finding struct {
	Severity    string  `json:"severity"`
	Category    string  `json:"category"`
	Endpoint    string  `json:"endpoint"`
	Description *string `json:"description"`
}

// FindingsInput is the body of the scanner's callback. Succeeded is true unless said otherwise.
type FindingsInput struct {
	Findings  []Finding `json:"findings"`
	Succeeded *bool     `json:"succeeded"`
}

// Submitted is what the callback answers.
type Submitted struct {
	JobID           uuid.UUID     `json:"jobId"`
	Job             action.Record `json:"job"`
	CreatedFindings []uuid.UUID   `json:"createdFindings"`
}

// SubmitFindings records a scan's results (POST /internal/scan-jobs/{id}/findings). Findings are
// created before the job is completed, so a portal user who sees "completed" always sees the
// findings that go with it.
func (s Service) SubmitFindings(
	ctx context.Context,
	who *permission.RequestContext,
	jobID uuid.UUID,
	in FindingsInput,
) (Submitted, error) {
	if len(in.Findings) > maxFindingsPerCall {
		return Submitted{}, action.NewError(
			http.StatusRequestEntityTooLarge,
			model.ErrTooManyFindings,
			fmt.Sprintf(
				"At most %d findings per call; send the rest in further calls.",
				maxFindingsPerCall,
			),
		)
	}
	succeeded := in.Succeeded == nil || *in.Succeeded

	// The job is read as the caller, so one they may not read takes no results from them.
	got, err := s.Records.Get(ctx, model.ScanJobs, jobID, who)
	if err != nil {
		return Submitted{}, err
	}
	job := got.Record
	// Only a job that is waiting for or running a scan takes results. Checked before anything is
	// written: a repeated callback, or one for an idle/finished job, must not add findings and then
	// fail on the transition.
	if job.Status == nil ||
		(*job.Status != model.ScanJobQueued && *job.Status != model.ScanJobRunning) {
		return Submitted{}, action.Conflict(
			model.ErrScanNotRunnable,
			"This scan job is not waiting for results.",
		)
	}

	// The findings, the job's walk through its workflow and lastRunAt are one step: they commit together
	// or not at all. Before this a failure half way (a finding refused, a stale version on the
	// transition) left findings on a job that was still "queued", and a retry then added them again.
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return Submitted{}, err
	}
	var created []uuid.UUID
	var finished, jobAfter action.Record
	err = unit.Step(ctx, "submit findings", func(ctx context.Context) error {
		now := standard.NowRFC3339()
		created = make([]uuid.UUID, 0, len(in.Findings))
		for _, finding := range in.Findings {
			data := action.Object{
				model.FieldScanJobID: jsonStr(
					job.ID.String(),
				),
				model.FieldSeverity: jsonStr(finding.Severity),
				model.FieldCategory: jsonStr(
					finding.Category,
				),
				model.FieldEndpoint:    jsonStr(finding.Endpoint),
				model.FieldFirstSeenAt: jsonStr(now),
				model.FieldLastSeenAt:  jsonStr(now),
			}
			if finding.Description != nil {
				data[model.FieldDescription] = jsonStr(*finding.Description)
			}
			result, err := s.Records.Create(ctx, model.ScanFindings, data, who, nil)
			if err != nil {
				return err
			}
			created = append(created, result.ID)
		}

		// The job may still be "queued" if the scanner was quick — walk it through start first so
		// the transition graph is respected rather than jumped over.
		current := job
		if *current.Status == model.ScanJobQueued {
			var err error
			if current, err = s.transition(ctx, current, model.ScanJobStart, who); err != nil {
				return err
			}
		}
		finish := model.ScanJobComplete
		if !succeeded {
			finish = model.ScanJobFail
		}
		var err error
		if finished, err = s.transition(ctx, current, finish, who); err != nil {
			return err
		}

		// lastRunAt isn't part of any transition's SetFields, so it's written here — the one field
		// this flow owns that the workflow itself doesn't.
		patch := action.Object{model.FieldLastRunAt: jsonStr(now)}
		jobAfter, err = s.Records.Update(
			ctx,
			model.ScanJobs,
			finished.ID,
			finished.Version,
			patch,
			who,
			nil,
		)
		return err
	})
	if err != nil {
		return Submitted{}, err
	}
	return Submitted{
		JobID:           finished.ID,
		Job:             jobAfter,
		CreatedFindings: created,
	}, unit.Close(ctx)
}

func jsonStr(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}
