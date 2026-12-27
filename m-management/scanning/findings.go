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
	"github.com/metap-org/metap/pkg/query"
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
// More says further batches follow: the findings are recorded and the job stays running; the last
// batch (More false, the default) completes or fails it. A scan with more than maxFindingsPerCall
// results is sent this way.
type FindingsInput struct {
	Findings  []Finding `json:"findings"`
	Succeeded *bool     `json:"succeeded"`
	More      bool      `json:"more"`
}

// Submitted is what the callback answers.
type Submitted struct {
	JobID           uuid.UUID     `json:"jobId"`
	Job             action.Record `json:"job"`
	CreatedFindings []uuid.UUID   `json:"createdFindings"`
	// UpdatedFindings were already known from an earlier run of the job: only lastSeenAt (and the
	// severity and description, when the scanner says otherwise now) changed.
	UpdatedFindings []uuid.UUID `json:"updatedFindings"`
	// ReopenedFindings were marked fixed and are back: they are open again (also in UpdatedFindings).
	ReopenedFindings []uuid.UUID `json:"reopenedFindings"`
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
	var out Submitted
	var finished, jobAfter action.Record
	err = unit.Step(ctx, "submit findings", func(ctx context.Context) error {
		now := standard.NowRFC3339()
		out = Submitted{
			CreatedFindings:  []uuid.UUID{},
			UpdatedFindings:  []uuid.UUID{},
			ReopenedFindings: []uuid.UUID{},
		}
		seen := map[[2]string]bool{}
		for _, finding := range in.Findings {
			key := [2]string{finding.Category, finding.Endpoint}
			if seen[key] {
				continue // the same finding twice in one call is one finding
			}
			seen[key] = true
			if err := s.record(ctx, who, job, finding, now, &out); err != nil {
				return err
			}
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
		if in.More {
			finished, jobAfter = current, current
			return nil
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
	out.JobID, out.Job = finished.ID, jobAfter
	return out, unit.Close(ctx)
}

// record writes one reported finding. A finding is identified by (scanJobId, category, endpoint):
// a later run of the same job that reports it again moves its lastSeenAt instead of adding a row,
// and one the customer marked fixed is reopened, since "fixed" and still there is what they most
// need to know. Its remediation is otherwise the customer's: confirmed, accepted or a false
// positive stays as it is.
func (s Service) record(
	ctx context.Context,
	who *permission.RequestContext,
	job action.Record,
	finding Finding,
	now string,
	out *Submitted,
) error {
	known, err := s.Records.List(ctx, model.ScanFindings, query.ListInput{
		Limit: 1,
		Filters: [][2]string{
			{model.FieldScanJobID, job.ID.String()},
			{model.FieldCategory, finding.Category},
			{model.FieldEndpoint, finding.Endpoint},
		},
	}, who)
	if err != nil {
		return err
	}
	data := action.Object{
		model.FieldSeverity:   jsonStr(finding.Severity),
		model.FieldLastSeenAt: jsonStr(now),
	}
	if finding.Description != nil {
		data[model.FieldDescription] = jsonStr(*finding.Description)
	}
	// The job's account, so a role held only inside the account reaches the finding. Rewritten on
	// every report: a job moved to another zone takes its findings along.
	if account, ok := job.Data[model.FieldAccountID]; ok {
		data[model.FieldAccountID] = account
	}
	data[model.FieldZoneID] = job.Data[model.FieldZoneID]
	if len(known.Data) == 0 {
		data[model.FieldScanJobID] = jsonStr(job.ID.String())
		data[model.FieldCategory] = jsonStr(finding.Category)
		data[model.FieldEndpoint] = jsonStr(finding.Endpoint)
		data[model.FieldFirstSeenAt] = jsonStr(now)
		created, err := s.Records.Create(ctx, model.ScanFindings, data, who, nil)
		if err != nil {
			return err
		}
		out.CreatedFindings = append(out.CreatedFindings, created.ID)
		return nil
	}
	existing := known.Data[0]
	if status, _ := stringField(
		existing.Data[model.FieldRemediationStatus],
	); status == model.FindingFixed {
		_, err = s.Records.Transition(ctx, model.ScanFindings, existing.ID, action.Move{
			Action:          model.FindingReopen,
			ExpectedVersion: existing.Version,
		}, data, who, nil)
		if err != nil {
			return err
		}
		out.ReopenedFindings = append(out.ReopenedFindings, existing.ID)
	} else {
		_, err = s.Records.Update(
			ctx,
			model.ScanFindings,
			existing.ID,
			existing.Version,
			data,
			who,
			nil,
		)
		if err != nil {
			return err
		}
	}
	out.UpdatedFindings = append(out.UpdatedFindings, existing.ID)
	return nil
}

func jsonStr(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}
