// Layer: APP · service. Rollback to a config version (docs/delivery/management/07-phien-ban-cau-hinh.md, D5).

package rollback

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// Changes is how a rollback writes: the change request service, the one way a set of policy
// operations is checked and applied.
type Changes interface {
	ApplyNow(
		ctx context.Context,
		who *permission.RequestContext,
		zoneID uuid.UUID,
		in changes.ProposeInput,
	) (changes.Outcome, error)
	Propose(
		ctx context.Context,
		who *permission.RequestContext,
		zoneID uuid.UUID,
		in changes.ProposeInput,
	) (changes.Outcome, error)
}

// Service rolls a zone back to a config version.
type Service struct {
	Records action.Backend
	Changes Changes
	// Now is the clock that decides which temporary records have expired; nil is time.Now.
	Now func() time.Time
}

// Result is what the rollback action answers.
type Result struct {
	RestoredVersion int `json:"restoredVersion"`
	// Applied: the zone is back as it was (change control off). Otherwise ChangeRequestID names the
	// draft that does it once submitted and approved.
	Applied         bool                `json:"applied"`
	ChangeRequestID string              `json:"changeRequestId,omitempty"`
	Operations      int                 `json:"operations"`
	Skipped         []Skipped           `json:"skipped"`
	Diff            []changes.DiffEntry `json:"diff"`
	Check           changes.CheckResult `json:"check"`
}

// Rollback is the action waf.config_versions.rollback. It plans the operations that make the
// zone's own records and traffic settings what version id was compiled from, then applies them at
// once when the zone's account has no change control, or proposes them as a change request when it
// has (so four eyes hold for a rollback too). Nothing to do is not an error: Operations is 0.
func (s Service) Rollback(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (Result, error) {
	got, err := s.Records.Get(ctx, model.ConfigVersions, id, who)
	if err != nil {
		return Result{}, err
	}
	version := got.Record
	zoneRaw, _ := jx.AsString(version.Data[model.FieldZoneID])
	zoneID, err := uuid.Parse(zoneRaw)
	if err != nil {
		return Result{}, action.BadRequest("This version names no zone.")
	}
	var target Sources
	if err := json.Unmarshal(version.Data[model.FieldSources], &target); err != nil {
		return Result{}, action.NewError(http.StatusInternalServerError, errcode.InternalError,
			"This version's snapshot cannot be read.")
	}
	n, _ := jx.AsFloat(version.Data[model.FieldVersion])
	out := Result{RestoredVersion: int(n)}

	current, _, err := versions.ReadZoneState(ctx, s.Records, zoneID, who)
	if err != nil {
		return Result{}, err
	}
	zone, err := s.Records.Get(ctx, model.Zones, zoneID, who)
	if err != nil {
		return Result{}, err
	}
	plan := PlanRollback(target, current, zone.Record.Data, s.now())
	out.Skipped = plan.Skipped
	out.Operations = len(plan.Operations)
	out.Diff = []changes.DiffEntry{}
	if out.Operations == 0 {
		out.Applied = true
		return out, nil
	}

	in := changes.ProposeInput{
		Title:       fmt.Sprintf("Rollback to config version %d", out.RestoredVersion),
		Description: describe(plan),
		Operations:  plan.Operations,
	}
	mode, err := guard.ChangeControl(ctx, s.Records, zoneID, who)
	if err != nil {
		return Result{}, err
	}
	var outcome changes.Outcome
	if mode == model.ChangeControlOff {
		outcome, err = s.Changes.ApplyNow(ctx, who, zoneID, in)
		out.Applied = err == nil
	} else {
		outcome, err = s.Changes.Propose(ctx, who, zoneID, in)
		out.ChangeRequestID = outcome.ID
	}
	if err != nil {
		return Result{}, err
	}
	out.Diff, out.Check = outcome.Diff, outcome.Check
	return out, nil
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// describe says what a rollback leaves alone, for the change request a reviewer reads.
func describe(plan Plan) string {
	global, expired := 0, 0
	for _, s := range plan.Skipped {
		if s.Why == SkipGlobal {
			global++
		} else {
			expired++
		}
	}
	return fmt.Sprintf(
		"Not restored: %d record(s) for every zone, %d expired temporary record(s), and Under Attack.",
		global,
		expired,
	)
}
