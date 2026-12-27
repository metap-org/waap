// Layer: APP · record backend. Reads a store that knows only zones, for callers whose roles are on accounts.

package zoneaccount

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

// ByZone reads inner, whose records carry a zone and no account (security events, kept by the
// Analytics plane), as a caller whose roles inside an account became the same roles on each zone of
// that account. Without it such a role reaches nothing there. System-wide roles pass as they are.
//
// A zone that came from another account is read from that moment on only: what happened before
// belongs to the account it left (ADR-0058, OQ-94). The bound travels in the scope id
// (model.ZoneSince), which the Analytics plane applies.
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

// onZones is rc with its scoped roles as roles on zones. A role that reaches no zone (an account
// without any) is left on uuid.Nil, so its people read an empty list rather than a refusal.
func (b ByZone) onZones(
	ctx context.Context,
	rc *permission.RequestContext,
) (*permission.RequestContext, error) {
	if len(rc.ScopedRoles) == 0 {
		return rc, nil
	}
	// Which zones there are is not the caller's to say, and their role may not read zones at all.
	system := *rc
	system.Roles, system.HasRoles = []string{permission.RoleAdmin}, true
	system.ScopedRoles = nil

	known := map[permission.ScopeRef][]string{}
	var roles []permission.ScopedRole
	for _, sr := range rc.ScopedRoles {
		ref := permission.ScopeRef{
			Type: sr.ScopeType,
			ID:   sr.ScopeID,
		}
		zones, ok := known[ref]
		if !ok {
			var err error
			if zones, err = b.zonesIn(ctx, ref, &system); err != nil {
				return nil, err
			}
			if len(zones) == 0 {
				zones = []string{uuid.Nil.String()}
			}
			known[ref] = zones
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

// zonesIn lists the zones of an account, or the one zone of a zone scope, as scope ids.
func (b ByZone) zonesIn(
	ctx context.Context,
	ref permission.ScopeRef,
	system *permission.RequestContext,
) ([]string, error) {
	switch ref.Type {
	case model.ScopeZone:
		id, err := uuid.Parse(ref.ID)
		if err != nil {
			return nil, nil
		}
		zone, err := b.zones.Get(ctx, model.Zones, id, system)
		if refused, ok := action.AsError(err); ok && refused.Status == http.StatusNotFound {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return []string{zoneScopeID(zone.Record)}, nil
	case model.ScopeAccount:
		var ids []string
		for {
			page, err := b.zones.List(ctx, model.Zones, query.ListInput{
				Limit:   model.DefaultMaxListLimit,
				Offset:  int64(len(ids)),
				Filters: [][2]string{{model.FieldAccountID, ref.ID}},
			}, system)
			if err != nil {
				return nil, err
			}
			for _, z := range page.Data {
				ids = append(ids, zoneScopeID(z))
			}
			if len(page.Data) < model.DefaultMaxListLimit {
				return ids, nil
			}
		}
	}
	return nil, nil
}

// zoneScopeID names a zone, with the moment it came from another account if it did.
func zoneScopeID(zone action.Record) string {
	var raw string
	_ = json.Unmarshal(zone.Data[model.FieldTransferredAt], &raw)
	if raw == "" {
		return zone.ID.String()
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return uuid.Nil.String() // unknown since when: nothing, rather than the other account's events
	}
	return model.ZoneSince(zone.ID.String(), at)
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
