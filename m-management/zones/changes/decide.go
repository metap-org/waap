// Layer: APP · service. The decision on a waiting change: approve (and publish), reject, cancel.

package changes

import (
	"context"
	"errors"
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

// DecideInput is the input of approve and reject.
type DecideInput struct {
	Comment string `json:"comment"`
}

func decision(a *session, status, kind, comment string) action.Object {
	return action.Object{
		model.FieldStatus:          jx.String(status),
		model.FieldDecision:        jx.String(kind),
		model.FieldDecisionComment: jx.String(comment),
		model.FieldDecidedBy:       jx.String(a.rc.UserID),
		model.FieldDecidedAt:       jx.String(time.Now().UTC().Format(time.RFC3339)),
	}
}

// mayDecide refuses a caller who may not approve or reject r: they need the rights to make its
// writes, and for a global change they must be an admin.
func (s Service) mayDecide(ctx context.Context, r request, rc *permission.RequestContext) error {
	if r.zoneID == uuid.Nil && !rc.IsAdmin() {
		return forbidden(errcode.Forbidden, "Only an admin decides a global change.")
	}
	return s.authorize(ctx, r.ops, rc)
}

// Approve publishes the change: its operations, one new policy version naming who approved it, and
// the change request marked published, all in one transaction. The approver makes the writes, so it
// takes the rights to make them by hand.
func (s Service) Approve(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in DecideInput,
) (Outcome, error) {
	a, err := s.begin(who, id)
	if err != nil {
		return Outcome{}, err
	}
	r, err := s.load(ctx, a)
	if err != nil {
		return Outcome{}, err
	}
	if err := r.mustBe(model.ChangePendingReview); err != nil {
		return Outcome{}, err
	}
	if err := s.mayDecide(ctx, r, a.rc); err != nil {
		return Outcome{}, err
	}
	kind := model.DecisionApproved
	if r.author == a.rc.UserID {
		mode, err := guard.ChangeControl(ctx, s.Records, r.zoneID, a.rc)
		if err != nil {
			return Outcome{}, err
		}
		if mode == model.ChangeControlFourEyes {
			return Outcome{}, forbidden(
				model.ErrSelfApproval,
				"This account requires someone else to approve your change.",
			)
		}
		kind = model.DecisionSelfConfirmed
	}
	tenant, _ := uuid.Parse(a.rc.TenantID) // begin refused a caller whose tenant is not one
	var published int
	var applied []DiffEntry
	// Two changes to one zone are published one after the other, so the second sees the first and is
	// stale.
	// The lock is taken inside the step, so it is held until the step's transaction ends.
	err = a.Step(ctx, "publish", func(ctx context.Context) error {
		return s.Locks.WithKeyLock(
			ctx,
			tenant,
			"policy-change:"+r.zoneID.String(),
			func(ctx context.Context) error {
				versions.EnsureBaseline(ctx, s.Records, r.zoneID, a.rc)
				before, after, err := s.apply(ctx, r.zoneID, r.ops, a.rc)
				if err != nil {
					return err
				}
				hash, err := before.hash()
				if err != nil {
					return err
				}
				if hash != r.baseHash {
					return action.Conflict(
						model.ErrChangeRequestStale,
						"The zone's policy changed since this was submitted. Its author must submit it again.",
					)
				}
				applied = diff(r.zoneID, before, after)
				data := decision(a, model.ChangePublished, kind, in.Comment)
				if r.zoneID != uuid.Nil {
					// The zone's mirror of "has any configuration" is the system's to write.
					if err := versions.SyncHasConfig(
						ctx,
						s.Records,
						r.zoneID,
						versions.AsAdmin(a.rc),
					); err != nil {
						return err
					}
					published, err = versions.RecordVersion(
						ctx,
						s.Records,
						r.zoneID,
						a.rc,
						versions.Published(r.title, a.id.String(), a.rc.UserID),
					)
					if err != nil {
						return err
					}
					// 0: the policy is as it was (the change was to the zone's settings only).
					if published > 0 {
						data[model.FieldPublishedVersion] = raw(published)
					}
				}
				if err := s.store(ctx, a, data); err != nil {
					return err
				}
				a.Audit("change_request."+kind, a.id, applied)
				return nil
			},
		)
	})
	if err != nil {
		var failed *operationError
		if errors.As(err, &failed) {
			return Outcome{}, failed.err
		}
		return Outcome{}, err
	}
	return Outcome{
		ID:     a.id.String(),
		Status: model.ChangePublished,
		Check: CheckResult{
			OK:       true,
			Findings: []policy.Finding{},
		},
		Diff:             applied,
		PublishedVersion: published,
	}, a.Close(ctx)
}

// Reject sends a waiting change back. It takes the rights approving it would, and the author uses
// cancel instead.
func (s Service) Reject(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in DecideInput,
) (Status, error) {
	if strings.TrimSpace(in.Comment) == "" {
		return Status{}, invalid("comment is required to reject")
	}
	a, err := s.begin(who, id)
	if err != nil {
		return Status{}, err
	}
	r, err := s.load(ctx, a)
	if err != nil {
		return Status{}, err
	}
	if err := r.mustBe(model.ChangePendingReview); err != nil {
		return Status{}, err
	}
	if r.author == a.rc.UserID {
		return Status{}, forbidden(
			errcode.Forbidden,
			"Cancel your own change instead of rejecting it.",
		)
	}
	if err := s.mayDecide(ctx, r, a.rc); err != nil {
		return Status{}, err
	}
	if err := s.storeStep(
		ctx,
		a,
		"reject",
		decision(a, model.ChangeRejected, model.DecisionRejected, in.Comment),
	); err != nil {
		return Status{}, err
	}
	return Status{
		ID:     a.id.String(),
		Status: model.ChangeRejected,
	}, a.Close(ctx)
}

// Cancel closes a change that has not been published. The author, or an admin.
func (s Service) Cancel(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (Status, error) {
	a, err := s.begin(who, id)
	if err != nil {
		return Status{}, err
	}
	r, err := s.load(ctx, a)
	if err != nil {
		return Status{}, err
	}
	if r.author != a.rc.UserID && !a.rc.IsAdmin() {
		return Status{}, forbidden(
			errcode.Forbidden,
			"Only the author or an admin may cancel a change.",
		)
	}
	if err := r.mustBe(
		model.ChangeDraft,
		model.ChangePendingReview,
		model.ChangeRejected,
	); err != nil {
		return Status{}, err
	}
	if err := s.storeStep(
		ctx,
		a,
		"cancel",
		action.Object{model.FieldStatus: jx.String(model.ChangeCancelled)},
	); err != nil {
		return Status{}, err
	}
	return Status{
		ID:     a.id.String(),
		Status: model.ChangeCancelled,
	}, a.Close(ctx)
}
