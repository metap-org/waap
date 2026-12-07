// Layer: APP · store. The records the zone service reads and writes. Today this is metap's record
// service; a hand-written SQL store would replace this file.

package zone

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

type store struct{ records action.Backend }

func (s store) zone(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (action.Record, error) {
	got, err := s.records.Get(ctx, model.Zones, id, who)
	return got.Record, err
}

func (s store) insert(
	ctx context.Context,
	who *permission.RequestContext,
	data action.Object,
	reason *string,
) (action.Record, error) {
	return s.records.Create(ctx, model.Zones, data, who, reason)
}

func (s store) save(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	return s.records.Update(ctx, model.Zones, id, version, data, who, reason)
}

func (s store) move(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	name string,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	return s.records.Transition(ctx, model.Zones, id, action.Move{
		Action:          name,
		ExpectedVersion: version,
	}, data, who, reason)
}

func (s store) remove(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	reason *string,
) (action.Record, error) {
	return s.records.Delete(ctx, model.Zones, id, version, who, reason)
}

// first is the first record of entity whose field equals value, or nil.
func (s store) first(
	ctx context.Context,
	who *permission.RequestContext,
	entity, field, value string,
) (*action.Record, error) {
	res, err := s.records.List(ctx, entity, query.ListInput{
		Limit:   jx.ExistenceLimit,
		Filters: [][2]string{{field, value}},
	}, who)
	if err != nil || len(res.Data) == 0 {
		return nil, err
	}
	return &res.Data[0], nil
}
