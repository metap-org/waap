// Layer: APP · record backend. A record that belongs to a zone takes the zone's account.

// Package zoneaccount writes the records that hang off a zone (a scan job, an incident) with the
// account of their zone copied in, so a role held only inside an account reaches them: the entity's
// scope reads accountId. The account is never the caller's to say: whatever accountId the client
// sends is dropped, and a zone that cannot be read or has no account leaves the record with none
// (reachable by system-wide roles only). It belongs to no domain, so scanning and alerting can both
// use it without importing each other.
package zoneaccount

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// Backend stamps the zone's account on writes to its entities and passes everything else through.
type Backend struct {
	action.Backend
	entities map[string]bool
}

var _ action.Backend = Backend{}

// New wraps inner for the given entities, each of which declares a zoneId and an accountId field.
func New(inner action.Backend, entities ...string) Backend {
	b := Backend{
		Backend:  inner,
		entities: map[string]bool{},
	}
	for _, e := range entities {
		b.entities[e] = true
	}
	return b
}

// Create stamps the zone's account on a new record.
func (b Backend) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if b.entities[entity] {
		data = b.withAccount(ctx, data, rc)
	}
	return b.Backend.Create(ctx, entity, data, rc, reason)
}

// Update restamps the account when the record moves to another zone, and never takes one from the
// client.
func (b Backend) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	expectedVersion int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if b.entities[entity] {
		if _, moves := data[model.FieldZoneID]; moves {
			data = b.withAccount(ctx, data, rc)
		} else {
			data = maps.Clone(data)
			delete(data, model.FieldAccountID)
		}
	}
	return b.Backend.Update(ctx, entity, id, expectedVersion, data, rc, reason)
}

func (b Backend) withAccount(
	ctx context.Context,
	data action.Object,
	rc *permission.RequestContext,
) action.Object {
	out := maps.Clone(data)
	delete(out, model.FieldAccountID)
	var raw string
	_ = json.Unmarshal(data[model.FieldZoneID], &raw)
	zoneID, err := uuid.Parse(raw)
	if err != nil {
		return out // the record service refuses a record with no zone
	}
	zone, err := b.Backend.Get(ctx, model.Zones, zoneID, rc)
	if err != nil {
		return out
	}
	if account, ok := zone.Record.Data[model.FieldAccountID]; ok {
		out[model.FieldAccountID] = account
	}
	return out
}
