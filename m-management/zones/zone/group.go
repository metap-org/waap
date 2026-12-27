// Layer: APP · service. Which zone group a zone is in (UC-34, ADR-0059).

package zone

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// ZoneGroupInput names the group a zone goes into; null or empty takes it out of its group.
type ZoneGroupInput struct {
	ZoneGroupID string `json:"zoneGroupId"`
}

// ZoneGroupView is the group a zone is in now.
type ZoneGroupView struct {
	ZoneGroupID string `json:"zoneGroupId"`
	Version     int32  `json:"version"`
}

// SetZoneGroup is the action setZoneGroup: the zone goes into a group of its account, or out of the
// one it is in. It decides who reaches the zone, so it takes the right to manage the account's
// groups, not the right to edit the zone. It changes nothing the edge does, so it is not under
// change control; the change is in the zone's history.
func (s *Service) SetZoneGroup(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	in ZoneGroupInput,
) (ZoneGroupView, error) {
	zone, err := s.liveZone(ctx, who, id)
	if err != nil {
		return ZoneGroupView{}, err
	}
	// 1. The caller manages the groups of the zone's account.
	account, err := uuid.Parse(str(zone.Data, model.FieldAccountID))
	if err != nil {
		return ZoneGroupView{}, action.BadRequest("A zone without an account goes into no group.")
	}
	may, err := s.groups.MayManage(ctx, account, who)
	if err != nil {
		return ZoneGroupView{}, err
	}
	if !may {
		return ZoneGroupView{}, action.Forbidden(
			"Changing a zone's group needs the right to edit its account's zone groups.")
	}
	if in.ZoneGroupID == str(zone.Data, model.FieldZoneGroupID) {
		return ZoneGroupView{
			ZoneGroupID: in.ZoneGroupID,
			Version:     zone.Version,
		}, nil
	}
	// 2. Written as the system: the caller need not have the right to edit the zone.
	var saved action.Record
	write := func(value json.RawMessage) func(context.Context) error {
		return func(ctx context.Context) error {
			var err error
			saved, err = s.store.save(ctx, versions.AsAdmin(who), id, zone.Version,
				action.Object{model.FieldZoneGroupID: value}, nil)
			return err
		}
	}
	if in.ZoneGroupID == "" {
		err = write(json.RawMessage("null"))(ctx)
	} else {
		err = s.intoGroup(ctx, who, account, in.ZoneGroupID, write)
	}
	if err != nil {
		return ZoneGroupView{}, err
	}
	return ZoneGroupView{
		ZoneGroupID: in.ZoneGroupID,
		Version:     saved.Version,
	}, nil
}

// intoGroup runs write for a group of the account that has room.
func (s *Service) intoGroup(
	ctx context.Context,
	who *permission.RequestContext,
	account uuid.UUID,
	raw string,
	write func(json.RawMessage) func(context.Context) error,
) error {
	group, err := uuid.Parse(raw)
	if err != nil {
		return action.Invalid(model.FieldZoneGroupID, "not a valid id")
	}
	owner, err := s.groups.AccountOf(ctx, group, who)
	if err != nil {
		return err
	}
	if owner != account {
		return action.Invalid(model.FieldZoneGroupID, "This group belongs to another account.")
	}
	return s.groups.WithRoom(ctx, group, who, write(jx.String(group.String())))
}

// placeInGroup is the first step of creating a zone in a group: the account comes from the group,
// which the group's own people cannot read, so the system checks it. It returns the data with that
// account and the group (uuid.Nil: none named). Someone who only holds roles on groups has to name
// one: a zone outside it would be one they cannot see.
func (s *Service) placeInGroup(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
) (action.Object, uuid.UUID, error) {
	raw, _ := jx.AsString(data[model.FieldZoneGroupID])
	if raw == "" {
		if len(who.Roles) == 0 && len(who.ScopedRoles) > 0 &&
			!slices.ContainsFunc(who.ScopedRoles, func(sr permission.ScopedRole) bool {
				return sr.ScopeType == model.ScopeAccount
			}) {
			return nil, uuid.Nil, action.Invalid(model.FieldZoneGroupID,
				"Choose the zone group the zone goes into.")
		}
		return data, uuid.Nil, nil
	}
	group, err := uuid.Parse(raw)
	if err != nil {
		return nil, uuid.Nil, action.Invalid(model.FieldZoneGroupID, "not a valid id")
	}
	account, err := s.groups.ForNewZone(ctx, group, who)
	if err != nil {
		return nil, uuid.Nil, err
	}
	if named, _ := jx.AsString(data[model.FieldAccountID]); named != "" &&
		named != account.String() {
		return nil, uuid.Nil, action.Invalid(model.FieldZoneGroupID,
			"This group belongs to another account.")
	}
	got, err := s.store.records.Get(ctx, model.Accounts, account, versions.AsAdmin(who))
	if err != nil {
		return nil, uuid.Nil, err
	}
	if guard.StatusOf(got.Record) == model.AccountClosed {
		return nil, uuid.Nil, errAccountClosed()
	}
	out := jx.Clone(data)
	out[model.FieldAccountID] = jx.String(account.String())
	return out, group, nil
}
