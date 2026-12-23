// Layer: APP · service.

// Package changes is the life of a change request (UC-40, 42 to 46): draft, check, submit, then
// approve and publish, reject or cancel.
//
// A change is a list of operations on one zone's policy, or on the global records (zone
// uuid.Nil). A global change reaches every zone, so only an admin decides it, and it records no
// policy version: versions belong to a zone.
//
// Checking it is applying it: the operations
// run through the guarded backend, as the caller, inside a transaction that is then rolled back, so
// the check sees exactly the validation, plan limits, permissions and constraints publishing will
// meet, and the diff is of what really happened. Publishing runs them again and commits, but only if
// the zone's policy is still the one the diff was made against.
package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// Service runs a change request's life.
type Service struct {
	// Records is the service's own backend, under the guards: what a change request row is read and
	// written through, since clients may not.
	Records action.Backend
	// Policy is the guarded backend a change's operations go through, as a person's own edits do.
	Policy      action.Backend
	Permissions *permission.PermissionService
	Locks       guard.Locker
	// Sink writes the audit trail and the steps' transactions.
	Sink action.Sink
}

func invalid(format string, args ...any) error {
	return action.NewError(
		http.StatusUnprocessableEntity,
		errcode.ValidationFailed,
		fmt.Sprintf(format, args...),
	)
}

func forbidden(code, message string) error {
	return action.NewError(http.StatusForbidden, code, message)
}

var errRollback = errors.New("checked, rolling back")

type checked struct {
	result   CheckResult
	diff     []DiffEntry
	baseHash string
}

// session is one call of a change action: the caller, the record it is about, and the unit of work
// its steps and audit entries belong to.
type session struct {
	*action.Unit
	rc      *permission.RequestContext
	id      uuid.UUID
	current action.Record
}

// Audit queues an audit entry on a change request.
func (a *session) Audit(name string, id uuid.UUID, detail any) {
	a.AuditEntry(model.ChangeRequests, name, id, detail)
}

// begin starts a call of who on record id (a zone, for a proposal).
func (s Service) begin(who *permission.RequestContext, id uuid.UUID) (*session, error) {
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return nil, err
	}
	return &session{
		Unit: unit,
		rc:   who,
		id:   id,
	}, nil
}

// read loads the record the call is about, as the caller: one they may not read, or that does not
// exist, is the error a plain read would give.
func (s Service) loadRecord(ctx context.Context, a *session, entity string) error {
	got, err := s.Policy.Get(ctx, entity, a.id, a.rc)
	if err != nil {
		return err
	}
	a.current = got.Record
	return nil
}

// check applies ops and rolls them back. A mistake in the change is in the result; an error is
// returned only for a refusal of the caller or a failure of the service.
func (s Service) check(
	ctx context.Context,
	a *session,
	zoneID uuid.UUID,
	ops []Operation,
) (checked, error) {
	out := checked{
		result: CheckResult{Findings: []policy.Finding{}},
		diff:   []DiffEntry{},
	}
	err := a.Step(ctx, "check", func(ctx context.Context) error {
		before, after, err := s.apply(ctx, zoneID, ops, a.rc)
		if err != nil {
			return err
		}
		if out.baseHash, err = before.hash(); err != nil {
			return err
		}
		out.diff = diff(zoneID, before, after)
		report, err := policy.Validate(ctx, s.Records, zoneID, a.rc)
		if err != nil {
			return err
		}
		out.result.Findings = report.Findings
		out.result.OK = report.Errors == 0 && len(out.diff) > 0
		if len(out.diff) == 0 {
			out.result.Error = &CheckError{
				Operation: -1,
				Code:      "no_change",
				Message:   "These operations change nothing.",
			}
		}
		return errRollback
	})
	if errors.Is(err, errRollback) {
		return out, nil
	}
	var failed *operationError
	if errors.As(err, &failed) {
		if se, ok := action.AsError(
			failed.err,
		); ok && se.Status != http.StatusForbidden &&
			se.Status < http.StatusInternalServerError {
			out.result.Error = &CheckError{
				Operation:   failed.index,
				Code:        se.Code,
				Message:     se.Message,
				FieldErrors: se.FieldErrors,
			}
			return out, nil
		}
		return out, failed.err
	}
	if err == nil {
		// Step without a transaction would have kept the writes.
		return out, errors.New("changes: a check needs a transaction to roll back")
	}
	return out, err
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func (c checked) fields() action.Object {
	return action.Object{
		model.FieldCheckResult: raw(c.result),
		model.FieldDiff:        raw(c.diff),
		model.FieldBaseHash:    jx.String(c.baseHash),
	}
}

// ProposeInput is the input of waf.zones.createChangeRequest.
type ProposeInput struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Operations  []Operation `json:"operations"`
}

// Propose drafts a change to zone zoneID. A draft whose check fails is kept, with why.
func (s Service) Propose(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
	in ProposeInput,
) (Outcome, error) {
	return s.propose(ctx, who, zoneID, in)
}

// ProposeGlobal drafts a change to the global records.
func (s Service) ProposeGlobal(
	ctx context.Context,
	who *permission.RequestContext,
	in ProposeInput,
) (Outcome, error) {
	return s.propose(ctx, who, uuid.Nil, in)
}

func (s Service) propose(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
	in ProposeInput,
) (Outcome, error) {
	// 1. The change is well formed.
	if strings.TrimSpace(in.Title) == "" {
		return Outcome{}, invalid("title is required")
	}
	if err := validateShape(in.Operations); err != nil {
		return Outcome{}, err
	}
	a, err := s.begin(who, zoneID)
	if err != nil {
		return Outcome{}, err
	}
	// 2. The zone exists, the caller may read it, and it is not removed.
	if zoneID != uuid.Nil {
		if err := s.loadRecord(ctx, a, model.Zones); err != nil {
			return Outcome{}, err
		}
		if err := guard.RefuseRemoved(a.current); err != nil {
			return Outcome{}, err
		}
	}
	// 3. The caller may make every kind of write the change makes.
	if err := s.authorize(ctx, in.Operations, a.rc); err != nil {
		return Outcome{}, err
	}
	// 4. Check it: apply it and roll back.
	result, err := s.check(ctx, a, zoneID, in.Operations)
	if err != nil {
		return Outcome{}, err
	}
	// 5. Keep the draft, with what the check found.
	data := result.fields()
	if zoneID != uuid.Nil {
		data[model.FieldZoneID] = jx.String(zoneID.String())
		if account, ok := a.current.Data[model.FieldAccountID]; ok {
			data[model.FieldAccountID] = account
		}
	}
	data[model.FieldTitle] = jx.String(strings.TrimSpace(in.Title))
	data[model.FieldDescription] = jx.String(in.Description)
	data[model.FieldStatus] = jx.String(model.ChangeDraft)
	data[model.FieldOperations] = raw(in.Operations)
	data[model.FieldAuthorID] = jx.String(a.rc.UserID)
	var created action.Record
	err = a.Step(ctx, "draft", func(ctx context.Context) error {
		var err error
		created, err = s.Records.Create(
			ctx,
			model.ChangeRequests,
			data,
			versions.AsAdmin(a.rc),
			nil,
		)
		return err
	})
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		ID:     created.ID.String(),
		Status: model.ChangeDraft,
		Check:  result.result,
		Diff:   result.diff,
	}, a.Close(ctx)
}

// request is a change request as the caller may read it.
type request struct {
	zoneID   uuid.UUID
	status   string
	author   string
	title    string
	baseHash string
	ops      []Operation
}

func (s Service) load(ctx context.Context, a *session) (request, error) {
	var r request
	if err := s.loadRecord(ctx, a, model.ChangeRequests); err != nil {
		return r, err
	}
	data := a.current.Data
	r.zoneID = versions.ZoneOfRule(data)
	r.status, _ = jx.AsString(data[model.FieldStatus])
	r.author, _ = jx.AsString(data[model.FieldAuthorID])
	r.title, _ = jx.AsString(data[model.FieldTitle])
	r.baseHash, _ = jx.AsString(data[model.FieldBaseHash])
	if err := json.Unmarshal(data[model.FieldOperations], &r.ops); err != nil {
		return r, fmt.Errorf("changes: unreadable operations: %w", err)
	}
	return r, nil
}

func (r request) mustBe(statuses ...string) error {
	for _, s := range statuses {
		if r.status == s {
			return nil
		}
	}
	return action.Conflict(
		model.ErrChangeRequestState,
		fmt.Sprintf("This change request is %s.", r.status),
	)
}

// store writes the change request; it fails if someone else wrote it since it was loaded.
func (s Service) store(ctx context.Context, a *session, data action.Object) error {
	_, err := s.Records.Update(
		ctx,
		model.ChangeRequests,
		a.id,
		a.current.Version,
		data,
		versions.AsAdmin(a.rc),
		nil,
	)
	return err
}

func (s Service) storeStep(ctx context.Context, a *session, name string, data action.Object) error {
	return a.Step(ctx, name, func(ctx context.Context) error {
		if err := s.store(ctx, a, data); err != nil {
			return err
		}
		a.Audit("change_request."+name, a.id, nil)
		return nil
	})
}

// ReviseInput is the input of waf.change_requests.revise.
type ReviseInput struct {
	Operations []Operation `json:"operations"`
}

// Revise replaces the operations. Only the author: whoever writes what a change does must be the one
// the second approver is checked against.
func (s Service) Revise(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in ReviseInput,
) (Outcome, error) {
	if err := validateShape(in.Operations); err != nil {
		return Outcome{}, err
	}
	a, err := s.begin(who, id)
	if err != nil {
		return Outcome{}, err
	}
	r, err := s.load(ctx, a)
	if err != nil {
		return Outcome{}, err
	}
	if r.author != a.rc.UserID {
		return Outcome{}, forbidden(errcode.Forbidden, "Only the author may revise a change.")
	}
	if err := r.mustBe(
		model.ChangeDraft,
		model.ChangePendingReview,
		model.ChangeRejected,
	); err != nil {
		return Outcome{}, err
	}
	if err := s.authorize(ctx, in.Operations, a.rc); err != nil {
		return Outcome{}, err
	}
	result, err := s.check(ctx, a, r.zoneID, in.Operations)
	if err != nil {
		return Outcome{}, err
	}
	data := result.fields()
	data[model.FieldOperations] = raw(in.Operations)
	data[model.FieldStatus] = jx.String(model.ChangeDraft)
	if err := s.storeStep(ctx, a, "revise", data); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		ID:     a.id.String(),
		Status: model.ChangeDraft,
		Check:  result.result,
		Diff:   result.diff,
	}, a.Close(ctx)
}

// Submit checks the change against the zone as it is now and asks for its approval. A change already
// waiting may be submitted again, to take a new diff after the zone moved.
func (s Service) Submit(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (Outcome, error) {
	a, err := s.begin(who, id)
	if err != nil {
		return Outcome{}, err
	}
	r, err := s.load(ctx, a)
	if err != nil {
		return Outcome{}, err
	}
	if r.author != a.rc.UserID {
		return Outcome{}, forbidden(errcode.Forbidden, "Only the author may submit a change.")
	}
	if err := r.mustBe(model.ChangeDraft, model.ChangePendingReview); err != nil {
		return Outcome{}, err
	}
	if err := s.authorize(ctx, r.ops, a.rc); err != nil {
		return Outcome{}, err
	}
	result, err := s.check(ctx, a, r.zoneID, r.ops)
	if err != nil {
		return Outcome{}, err
	}
	data := result.fields()
	status := model.ChangeDraft
	if result.result.OK {
		status = model.ChangePendingReview
		data[model.FieldSubmittedAt] = jx.String(time.Now().UTC().Format(time.RFC3339))
	}
	data[model.FieldStatus] = jx.String(status)
	if err := s.storeStep(ctx, a, "submit", data); err != nil {
		return Outcome{}, err
	}
	// A check that failed is kept on the draft, and the caller is told.
	if !result.result.OK {
		return Outcome{}, action.Conflict(
			model.ErrChangeRequestNotReady,
			"The check did not pass; see the draft's check result.",
		)
	}
	return Outcome{
		ID:     a.id.String(),
		Status: status,
		Check:  result.result,
		Diff:   result.diff,
	}, a.Close(ctx)
}
