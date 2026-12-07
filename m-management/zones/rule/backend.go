// Layer: APP · wiring. The service as a crud.RecordBackend, for writers in this process that speak
// that interface.

package rule

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Backend is the service for a caller that holds a crud.RecordBackend (change requests, presets,
// anything that writes "an entity"). Route every entity in Entities to it. Reads and workflow moves
// go to the record service.
func (s *Service) Backend() action.Backend {
	return backend{
		Backend: s.records,
		rules:   s,
	}
}

type backend struct {
	action.Backend
	rules *Service
}

func (b backend) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.rules.Create(ctx, entity, rc, data, reason)
}

func (b backend) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.rules.Update(ctx, entity, rc, id, version, data, reason)
}

func (b backend) Delete(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return b.rules.Delete(ctx, entity, rc, id, version, reason)
}
