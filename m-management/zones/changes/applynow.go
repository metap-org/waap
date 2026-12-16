// Layer: APP · service. A change applied at once, for an account without change control.

package changes

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// ApplyNow applies a change to zone zoneID at once, all of it or nothing, for an account whose
// change control is off (a config version's rollback, docs/delivery/management/07-phien-ban-cau-hinh.md
// D5). Under change control it is refused: the change has to be proposed. The operations are the
// same as a change request's and go through the same checks, as the caller.
func (s Service) ApplyNow(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
	in ProposeInput,
) (Outcome, error) {
	if strings.TrimSpace(in.Title) == "" {
		return Outcome{}, invalid("title is required")
	}
	if err := validateShape(in.Operations); err != nil {
		return Outcome{}, err
	}
	mode, err := guard.ChangeControl(ctx, s.Records, zoneID, who)
	if err != nil {
		return Outcome{}, err
	}
	if mode != model.ChangeControlOff {
		return Outcome{}, action.Conflict(
			model.ErrChangeRequestRequired,
			"This zone's account requires a change request for this change.",
		)
	}
	a, err := s.begin(who, zoneID)
	if err != nil {
		return Outcome{}, err
	}
	if err := s.loadRecord(ctx, a, model.Zones); err != nil {
		return Outcome{}, err
	}
	if err := s.authorize(ctx, in.Operations, a.rc); err != nil {
		return Outcome{}, err
	}
	var applied []DiffEntry
	err = a.Step(ctx, "apply", func(ctx context.Context) error {
		before, after, err := s.apply(ctx, zoneID, in.Operations, a.rc)
		if err != nil {
			return err
		}
		applied = diff(zoneID, before, after)
		// The zone's mirror of "has any configuration" is the system's to write.
		if err := versions.SyncHasConfig(
			ctx,
			s.Records,
			zoneID,
			versions.AsAdmin(a.rc),
		); err != nil {
			return err
		}
		a.AuditEntry(model.Zones, "change.applied", zoneID, map[string]any{
			"title": strings.TrimSpace(in.Title),
			"diff":  applied,
		})
		return nil
	})
	if err != nil {
		var failed *operationError
		if errors.As(err, &failed) {
			return Outcome{}, failed.err
		}
		return Outcome{}, err
	}
	return Outcome{
		Status: model.ChangePublished,
		Diff:   applied,
		Check: CheckResult{
			OK:       true,
			Findings: []policy.Finding{},
		},
	}, a.Close(ctx)
}
