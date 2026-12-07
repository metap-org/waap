// Layer: APP · wiring. The service as a crud.RecordBackend, for writers in this process that speak
// that interface.

package zone

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Backend is the service for a caller that holds a crud.RecordBackend (change requests, presets,
// anything that writes "an entity"). It is for waf.zones only: route that entity to it.
func (s *Service) Backend() action.Backend {
	return backend{
		Backend: s.store.records,
		zones:   s,
	}
}

type backend struct {
	action.Backend // reads go to the record service
	zones          *Service
}

func (b backend) Create(
	ctx context.Context,
	_ string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.zones.Create(ctx, rc, data, reason)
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
	return b.zones.Update(ctx, rc, id, version, data, reason)
}

func (b backend) Transition(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	move action.Move,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	verb, version := move.Action, move.ExpectedVersion
	return b.zones.Transition(ctx, rc, id, verb, version, data, reason)
}

func (b backend) Delete(
	ctx context.Context,
	_ string,
	id uuid.UUID,
	version int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.zones.Delete(ctx, rc, id, version, reason)
}
