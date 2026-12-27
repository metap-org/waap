// Layer: APP · service. How a person's change to a zone group is written.

// Package zonegroup is waf.zone_groups written out (UC-34, ADR-0059): service.go (create, edit,
// delete) and roles.go (what a role held on a group reaches). Putting a zone in a group is an action
// of the zone (../zone, setZoneGroup).
package zonegroup

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// RoleRevoker takes away the roles held on a scope that goes away (Roles).
type RoleRevoker interface {
	RevokeOn(
		ctx context.Context,
		rc *permission.RequestContext,
		scopeType string,
		id uuid.UUID,
	) error
}

// Deps is what the service is built from.
type Deps struct {
	// Records is metap's record service.
	Records action.Backend
	Groups  guard.Groups
	Roles   RoleRevoker
	Sink    action.Sink
}

// Service writes zone groups through metap's record service, which checks what the caller may do.
type Service struct{ Deps }

// NewService builds the service.
func NewService(d Deps) *Service { return &Service{Deps: d} }

// Create adds a group to an open account.
func (s *Service) Create(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
	reason *string,
) (action.Record, error) {
	data = trimName(data)
	raw, _ := jx.AsString(data[model.FieldAccountID])
	account, err := uuid.Parse(raw)
	if err != nil {
		return action.Record{}, action.Invalid(model.FieldAccountID, "choose an account")
	}
	// 1. The account, as the caller, is one they can read, and open.
	got, err := s.Records.Get(ctx, model.Accounts, account, who)
	if err != nil {
		return action.Record{}, err
	}
	if guard.StatusOf(got.Record) == model.AccountClosed {
		return action.Record{}, action.Conflict(model.ErrAccountClosed,
			"This account is closed and takes no new zone groups.")
	}
	// 2. It has room for one more; the count holds until the group is written.
	var created action.Record
	err = s.Groups.WithGroupLock(ctx, account, who, func(ctx context.Context) error {
		used, err := jx.Count(ctx, s.Records, model.ZoneGroups,
			[][2]string{{model.FieldAccountID, account.String()}}, versions.AsAdmin(who))
		if err != nil {
			return err
		}
		if used >= model.MaxZoneGroupsPerAccount {
			return action.Conflict(model.ErrZoneGroupLimit, fmt.Sprintf(
				"An account has at most %d zone groups.", model.MaxZoneGroupsPerAccount))
		}
		created, err = s.Records.Create(ctx, model.ZoneGroups, data, who, reason)
		return err
	})
	return created, err
}

// Update renames or describes a group. Its account never changes: its zones are that account's.
func (s *Service) Update(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	if raw, named := data[model.FieldAccountID]; named {
		current, err := s.Records.Get(ctx, model.ZoneGroups, id, who)
		if err != nil {
			return action.Record{}, err
		}
		next, _ := jx.AsString(raw)
		if now, _ := jx.AsString(current.Record.Data[model.FieldAccountID]); next != now {
			return action.Record{}, action.Invalid(model.FieldAccountID, "cannot be changed")
		}
	}
	return s.Records.Update(ctx, model.ZoneGroups, id, version, trimName(data), who, reason)
}

// Delete removes a group no zone is in, and every role held on it. Zones that were removed do not
// hold it: one restored later is in no group.
func (s *Service) Delete(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	reason *string,
) (action.Record, error) {
	if s.Sink == nil || s.Roles == nil {
		return action.Record{}, action.BadRequest("Zone groups are not deleted here.")
	}
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return action.Record{}, err
	}
	var deleted action.Record
	err = unit.Step(ctx, "delete", func(ctx context.Context) error {
		return s.Groups.WithGroupLock(ctx, id, who, func(ctx context.Context) error {
			// 1. The caller may read it, and no zone is in it. Removed ones do not count: they leave it.
			if _, err := s.Records.Get(ctx, model.ZoneGroups, id, who); err != nil {
				return err
			}
			used, err := s.Groups.ZonesIn(ctx, id, who)
			if err != nil {
				return err
			}
			if used > 0 {
				return action.Conflict(model.ErrZoneGroupNotEmpty, fmt.Sprintf(
					"%d zones are still in this group: move them out first.", used))
			}
			if err := s.releaseRemoved(ctx, who, id); err != nil {
				return err
			}
			// 2. The caller may delete it; if not, all of this is rolled back.
			deleted, err = s.Records.Delete(ctx, model.ZoneGroups, id, version, who, reason)
			if err != nil {
				return err
			}
			// 3. Nobody keeps a role on it.
			return s.Roles.RevokeOn(ctx, who, model.ScopeZoneGroup, id)
		})
	})
	if err != nil {
		return action.Record{}, err
	}
	return deleted, unit.Close(ctx)
}

// releaseRemoved takes the removed zones out of the group.
func (s *Service) releaseRemoved(
	ctx context.Context,
	who *permission.RequestContext,
	group uuid.UUID,
) error {
	system := versions.AsAdmin(who)
	for {
		page, err := s.Records.List(ctx, model.Zones, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Filters: [][2]string{{model.FieldZoneGroupID, group.String()}},
		}, system)
		if err != nil {
			return err
		}
		for _, z := range page.Data {
			if _, err := s.Records.Update(ctx, model.Zones, z.ID, z.Version, action.Object{
				model.FieldZoneGroupID: json.RawMessage("null"),
			}, system, nil); err != nil {
				return err
			}
		}
		if len(page.Data) < model.DefaultMaxListLimit {
			return nil
		}
	}
}

// trimName drops the spaces around a name, so two groups cannot look the same.
func trimName(data action.Object) action.Object {
	name, ok := jx.AsString(data[model.FieldName])
	if !ok {
		return data
	}
	out := jx.Clone(data)
	out[model.FieldName] = jx.String(strings.TrimSpace(name))
	return out
}

// Backend is the service for a caller that holds a record backend: route waf.zone_groups to it.
func (s *Service) Backend() action.Backend {
	return backend{
		Backend: s.Records,
		groups:  s,
	}
}

type backend struct {
	action.Backend // reads go to the record service
	groups         *Service
}

func (b backend) Create(
	ctx context.Context,
	_ string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.groups.Create(ctx, rc, data, reason)
}

func (b backend) Update(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.groups.Update(ctx, rc, id, version, data, reason)
}

func (b backend) Delete(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	version int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.groups.Delete(ctx, rc, id, version, reason)
}
