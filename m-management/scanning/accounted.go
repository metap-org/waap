// Layer: APP · record backend. A scan job's account is its zone's.

package scanning

import (
	"context"
	"maps"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// Accounted writes waf.scan_jobs with the account of the job's zone copied in, so a role held only
// inside an account reaches that account's scans (the entity's scope reads accountId). The account
// is never the caller's to say: whatever accountId the client sends is dropped, and a zone that
// cannot be read or has no account leaves the job with none (system-wide roles only).
type Accounted struct{ action.Backend }

var _ action.Backend = Accounted{}

// Create stamps the zone's account on a new job.
func (a Accounted) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return a.Backend.Create(ctx, entity, a.withAccount(ctx, data, rc), rc, reason)
}

// Update restamps the account when the job moves to another zone, and never takes one from the client.
func (a Accounted) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	expectedVersion int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if _, moves := data[model.FieldZoneID]; moves {
		data = a.withAccount(ctx, data, rc)
	} else {
		data = maps.Clone(data)
		delete(data, model.FieldAccountID)
	}
	return a.Backend.Update(ctx, entity, id, expectedVersion, data, rc, reason)
}

func (a Accounted) withAccount(
	ctx context.Context,
	data action.Object,
	rc *permission.RequestContext,
) action.Object {
	out := maps.Clone(data)
	delete(out, model.FieldAccountID)
	raw, _ := stringField(data[model.FieldZoneID])
	zoneID, err := uuid.Parse(raw)
	if err != nil {
		return out // the record service refuses a job with no zone
	}
	zone, err := a.Backend.Get(ctx, model.Zones, zoneID, rc)
	if err != nil {
		return out
	}
	if account, ok := zone.Record.Data[model.FieldAccountID]; ok {
		out[model.FieldAccountID] = account
	}
	return out
}
