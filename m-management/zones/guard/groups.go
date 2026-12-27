// Layer: APP · guard. Zone groups: who may put a zone in one, and how many it holds.

package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// Groups judges what puts a zone in a group. Being in a group gives the group's people the zone, so
// it is for whoever manages the account's groups, not whoever may edit the zone (ADR-0059).
type Groups struct {
	Records     action.Backend
	Permissions *permission.PermissionService
	// Locks serialises count-then-write; nil means in this process only.
	Locks Locker
}

// MayManage says whether the caller may change the zone groups of an account: through a system-wide
// role or a role held in that account. A role on one group does not count.
func (g Groups) MayManage(
	ctx context.Context,
	account uuid.UUID,
	rc *permission.RequestContext,
) (bool, error) {
	snapshot, allowed, err := g.snapshot(ctx, rc, model.ZoneGroups, permission.ActionUpdate)
	if err != nil || !allowed {
		return false, err
	}
	return snapshot.CanAccessRecord(rc, model.ZoneGroups, entities.ZoneGroupEntity().Scopes, "",
		permission.JsonObject{model.FieldAccountID: quoted(account)},
		permission.ActionUpdate, "").Allowed, nil
}

// ForNewZone is the account a new zone goes into when it names a group. The caller manages that
// account's groups, or holds a role on this very group that creates zones.
func (g Groups) ForNewZone(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
) (uuid.UUID, error) {
	account, err := g.AccountOf(ctx, group, rc)
	if err != nil {
		return uuid.Nil, err
	}
	may, err := g.MayManage(ctx, account, rc)
	if err == nil && !may {
		may, err = g.mayCreateIn(ctx, group, rc)
	}
	if err != nil {
		return uuid.Nil, err
	}
	if !may {
		return uuid.Nil, errNoGroup()
	}
	return account, nil
}

// mayCreateIn asks about the roles the caller holds on the group alone: one that creates zones
// elsewhere says nothing about who reaches this group's.
func (g Groups) mayCreateIn(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
) (bool, error) {
	here := rc.WithRoles(nil)
	for _, sr := range rc.ScopedRoles {
		if sr.ScopeType == model.ScopeZoneGroup && sr.ScopeID == group.String() {
			here.ScopedRoles = append(here.ScopedRoles, sr)
		}
	}
	if len(here.ScopedRoles) == 0 {
		return false, nil
	}
	snapshot, allowed, err := g.snapshot(ctx, here, model.Zones, permission.ActionCreate)
	if err != nil || !allowed {
		return false, err
	}
	return snapshot.CanCreateInScope(here, model.Zones, entities.ZoneEntity().Scopes,
		permission.JsonObject{model.FieldZoneGroupID: quoted(group)}).Allowed, nil
}

func (g Groups) snapshot(
	ctx context.Context,
	rc *permission.RequestContext,
	entity string,
	what permission.EntityAction,
) (*permission.PermissionSnapshot, bool, error) {
	if g.Permissions == nil {
		return nil, false, nil // a guard built without them puts no zone in a group
	}
	may := g.Permissions.CanUpdateEntity
	if what == permission.ActionCreate {
		may = g.Permissions.CanCreateEntity
	}
	decision, err := may(ctx, rc, entity)
	if err != nil || !decision.Allowed {
		return nil, false, err
	}
	tenant, err := g.Permissions.ScopedTenant(rc)
	if err != nil {
		return nil, false, err
	}
	snapshot, err := g.Permissions.LoadSnapshot(ctx, tenant, entity)
	return snapshot, err == nil, err
}

// AccountOf is the account of a group, read as the system.
func (g Groups) AccountOf(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
) (uuid.UUID, error) {
	got, err := g.Records.Get(ctx, model.ZoneGroups, group, versions.AsAdmin(rc))
	if refused, ok := action.AsError(err); ok && refused.Status == http.StatusNotFound {
		return uuid.Nil, errNoGroup()
	}
	if err != nil {
		return uuid.Nil, err
	}
	raw, _ := jx.AsString(got.Record.Data[model.FieldAccountID])
	return uuid.Parse(raw)
}

// errNoGroup is one answer for a group that is not there and one the caller may not add to.
func errNoGroup() error {
	return action.Invalid(model.FieldZoneGroupID,
		"No such zone group, or you may not put a zone in it.")
}

// WithRoom runs write if the group still exists and takes one more zone. The lock is the one a
// deletion of the group takes too (WithGroupLock), so no zone lands in a group that is going away.
func (g Groups) WithRoom(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
	write func(ctx context.Context) error,
) error {
	return g.WithGroupLock(ctx, group, rc, func(ctx context.Context) error {
		if _, err := g.AccountOf(ctx, group, rc); err != nil {
			return err
		}
		used, err := g.ZonesIn(ctx, group, rc)
		if err != nil {
			return err
		}
		if used >= model.MaxZonesPerGroup {
			return action.Conflict(model.ErrZoneGroupFull, fmt.Sprintf(
				"A zone group holds at most %d zones and this one already does.",
				model.MaxZonesPerGroup,
			))
		}
		return write(ctx)
	})
}

// WithGroupLock runs fn while nobody else adds a zone to the group or deletes it.
func (g Groups) WithGroupLock(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
	fn func(ctx context.Context) error,
) error {
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return err
	}
	locks := g.Locks
	if locks == nil {
		locks = quotaLocks
	}
	return locks.WithKeyLock(ctx, tenant, "zone_group|"+group.String(), fn)
}

// ZonesIn counts the zones of a group, removed ones not included: they hold no place in it.
func (g Groups) ZonesIn(
	ctx context.Context,
	group uuid.UUID,
	rc *permission.RequestContext,
) (int64, error) {
	system := versions.AsAdmin(rc)
	in := [2]string{model.FieldZoneGroupID, group.String()}
	all, err := jx.Count(ctx, g.Records, model.Zones, [][2]string{in}, system)
	if err != nil {
		return 0, err
	}
	removed, err := jx.Count(ctx, g.Records, model.Zones,
		[][2]string{in, {model.FieldStatus, model.ZoneStatusRemoved}}, system)
	return all - removed, err
}

func quoted(id uuid.UUID) json.RawMessage { return json.RawMessage(`"` + id.String() + `"`) }
