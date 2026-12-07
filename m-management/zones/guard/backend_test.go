package guard_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actionmock"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// What no module owns passes through untouched; an owned entity goes to its owner.
func TestBackendRoutesByEntity(t *testing.T) {
	inner, owner := actionmock.NewBackend(t), actionmock.NewBackend(t)
	backend := guard.New(inner).WithEntity(model.Zones, owner)
	assert.Same(t, inner, backend.Base())
	ctx, id, any1 := t.Context(), uuid.New(), mock.Anything
	const other = "x.other"

	inner.EXPECT().List(any1, other, any1, any1).Return(action.ListResult{}, nil)
	inner.EXPECT().Get(any1, other, id, any1).Return(action.GetResult{}, nil)
	inner.EXPECT().GetMany(any1, other, any1, any1).Return(nil, nil)
	inner.EXPECT().Create(any1, other, any1, any1, any1).Return(action.Record{}, nil)
	inner.EXPECT().Update(any1, other, id, any1, any1, any1, any1).Return(action.Record{}, nil)
	inner.EXPECT().
		Transition(any1, other, id, any1, any1, any1, any1, any1).
		Return(action.Record{}, nil)
	inner.EXPECT().Delete(any1, other, id, any1, any1, any1).Return(action.Record{}, nil)
	inner.EXPECT().Aggregate(any1, other, any1, any1).Return([]json.RawMessage{}, nil)
	owner.EXPECT().Create(any1, model.Zones, any1, any1, any1).Return(action.Record{}, nil)

	_, _ = backend.List(ctx, other, query.ListInput{}, nil)
	_, _ = backend.Get(ctx, other, id, nil)
	_, _ = backend.GetMany(ctx, other, nil, nil)
	_, _ = backend.Create(ctx, other, nil, nil, nil)
	_, _ = backend.Update(ctx, other, id, 1, nil, nil, nil)
	_, _ = backend.Transition(ctx, other, id, action.Move{
		Action:          "x",
		ExpectedVersion: 1,
	}, nil, nil, nil)
	_, _ = backend.Delete(ctx, other, id, 1, nil, nil)
	_, _ = backend.Aggregate(ctx, other, query.AggregateSpec{}, nil)
	_, _ = backend.Create(ctx, model.Zones, nil, nil, nil)
}
