// Layer: APP · record backend. Reads a store that knows only zones, for callers whose roles are on accounts.

package zoneaccount

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

// ByZone reads inner, whose records carry a zone and no account (security events, kept by the
// Analytics plane), as a caller whose roles inside an account became the same roles on each zone of
// that account. Without it such a role reaches nothing there. Roles on a zone and system-wide roles
// pass as they are.
type ByZone struct {
	action.Backend
	zones action.Backend
}

var _ action.Backend = ByZone{}

// NewByZone wraps inner; zones reads the zones of an account (the record service).
func NewByZone(inner, zones action.Backend) ByZone {
	return ByZone{
		Backend: inner,
		zones:   zones,
	}
}

// onZones is rc with its account roles turned into zone roles. An account without a zone leaves the
// role on no zone at all (uuid.Nil), so its people read an empty list rather than a refusal.
func (b ByZone) onZones(
	ctx context.Context,
	rc *permission.RequestContext,
) (*permission.RequestContext, error) {
	inAccount := func(sr permission.ScopedRole) bool { return sr.ScopeType == model.ScopeAccount }
	if !slices.ContainsFunc(rc.ScopedRoles, inAccount) {
		return rc, nil
	}
	known := map[string][]string{}
	var roles []permission.ScopedRole
	for _, sr := range rc.ScopedRoles {
		if !inAccount(sr) {
			roles = append(roles, sr)
			continue
		}
		zones, ok := known[sr.ScopeID]
		if !ok {
			var err error
			if zones, err = b.zonesOf(ctx, sr.ScopeID, rc); err != nil {
				return nil, err
			}
			known[sr.ScopeID] = zones
		}
		for _, zone := range zones {
			roles = append(roles, permission.ScopedRole{
				Role:      sr.Role,
				ScopeType: model.ScopeZone,
				ScopeID:   zone,
			})
		}
	}
	out := *rc
	out.ScopedRoles = roles
	return &out, nil
}

// zonesOf lists the zones of an account as the system: which zones it has is not the caller's to
// say, and their role may not read zones at all.
func (b ByZone) zonesOf(
	ctx context.Context,
	account string,
	rc *permission.RequestContext,
) ([]string, error) {
	system := *rc
	system.Roles, system.HasRoles = []string{permission.RoleAdmin}, true
	system.ScopedRoles = nil
	var ids []string
	for {
		page, err := b.zones.List(ctx, model.Zones, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Offset:  int64(len(ids)),
			Filters: [][2]string{{model.FieldAccountID, account}},
		}, &system)
		if err != nil {
			return nil, err
		}
		for _, z := range page.Data {
			ids = append(ids, z.ID.String())
		}
		if len(page.Data) < model.DefaultMaxListLimit {
			break
		}
	}
	if len(ids) == 0 {
		return []string{uuid.Nil.String()}, nil
	}
	return ids, nil
}

// List reads the records of the caller's zones.
func (b ByZone) List(
	ctx context.Context,
	entity string,
	input query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	rc, err := b.onZones(ctx, rc)
	if err != nil {
		return action.ListResult{}, err
	}
	return b.Backend.List(ctx, entity, input, rc)
}

// Aggregate counts over the caller's zones.
func (b ByZone) Aggregate(
	ctx context.Context,
	entity string,
	spec query.AggregateSpec,
	rc *permission.RequestContext,
) ([]json.RawMessage, error) {
	rc, err := b.onZones(ctx, rc)
	if err != nil {
		return nil, err
	}
	return b.Backend.Aggregate(ctx, entity, spec, rc)
}

// Get reads one record of the caller's zones.
func (b ByZone) Get(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	rc *permission.RequestContext,
) (action.GetResult, error) {
	rc, err := b.onZones(ctx, rc)
	if err != nil {
		return action.GetResult{}, err
	}
	return b.Backend.Get(ctx, entity, id, rc)
}

// GetMany reads the records of the caller's zones among ids.
func (b ByZone) GetMany(
	ctx context.Context,
	entity string,
	ids []uuid.UUID,
	rc *permission.RequestContext,
) ([]action.GetManyResult, error) {
	rc, err := b.onZones(ctx, rc)
	if err != nil {
		return nil, err
	}
	return b.Backend.GetMany(ctx, entity, ids, rc)
}
