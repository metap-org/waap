// Layer: APP · guard. The origin lock keys (ADR-0051): read by the control plane only, written by
// newOriginKey only, and the slot the edge sends must hold a key.

package guard

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

const (
	msgOriginKey      = "is set by newOriginKey only"
	msgOriginKeyEmpty = "names a slot that holds no origin key"
)

// originKeys are the zone fields that hold an origin lock key.
var originKeys = []string{model.FieldOriginKeyA, model.FieldOriginKeyB}

// originKeyOf is the key field of a slot, "" for no slot.
func originKeyOf(slot string) string {
	switch slot {
	case model.OriginKeySlotA:
		return model.FieldOriginKeyA
	case model.OriginKeySlotB:
		return model.FieldOriginKeyB
	}
	return ""
}

// HideOriginKeys serves every zone it reads or writes without its origin keys, unless the caller
// is the control plane, which compiles the key in use into the edge's rule-set. It wraps the whole
// guarded chain, so a record read back after a write, a list, a batch read and an ?expand= of a
// zone are covered alike. Nothing else reads the keys back: newOriginKey shows a new one once.
type HideOriginKeys struct{ action.Backend }

func mayReadOriginKeys(rc *permission.RequestContext) bool {
	return rc != nil && slices.Contains(rc.Roles, model.RoleControlPlane)
}

// withoutOriginKeys is r without the origin keys (a copy: the record may be shared).
func withoutOriginKeys(r action.Record) action.Record {
	if _, a := r.Data[model.FieldOriginKeyA]; !a {
		if _, b := r.Data[model.FieldOriginKeyB]; !b {
			return r
		}
	}
	r.Data = jx.Clone(r.Data)
	for _, field := range originKeys {
		delete(r.Data, field)
	}
	return r
}

func (h HideOriginKeys) hide(entity string, rc *permission.RequestContext) bool {
	return entity == model.Zones && !mayReadOriginKeys(rc)
}

func (h HideOriginKeys) List(
	ctx context.Context,
	entity string,
	input query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	res, err := h.Backend.List(ctx, entity, input, rc)
	if err == nil && h.hide(entity, rc) {
		data := make([]action.Record, len(res.Data))
		for i, r := range res.Data {
			data[i] = withoutOriginKeys(r)
		}
		res.Data = data
	}
	return res, err
}

func (h HideOriginKeys) Get(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	rc *permission.RequestContext,
) (action.GetResult, error) {
	res, err := h.Backend.Get(ctx, entity, id, rc)
	if err == nil && h.hide(entity, rc) {
		res.Record = withoutOriginKeys(res.Record)
	}
	return res, err
}

func (h HideOriginKeys) GetMany(
	ctx context.Context,
	entity string,
	ids []uuid.UUID,
	rc *permission.RequestContext,
) ([]action.GetManyResult, error) {
	res, err := h.Backend.GetMany(ctx, entity, ids, rc)
	if err == nil && h.hide(entity, rc) {
		out := make([]action.GetManyResult, len(res))
		for i, r := range res {
			r.Record = withoutOriginKeys(r.Record)
			out[i] = r
		}
		res = out
	}
	return res, err
}

func (h HideOriginKeys) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return h.written(entity, rc)(h.Backend.Create(ctx, entity, data, rc, reason))
}

func (h HideOriginKeys) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return h.written(entity, rc)(h.Backend.Update(ctx, entity, id, version, data, rc, reason))
}

func (h HideOriginKeys) Transition(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	move action.Move,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return h.written(entity, rc)(h.Backend.Transition(ctx, entity, id, move, data, rc, reason))
}

func (h HideOriginKeys) Delete(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	version int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	return h.written(entity, rc)(h.Backend.Delete(ctx, entity, id, version, rc, reason))
}

// written hides the keys of the record a write answers with.
func (h HideOriginKeys) written(
	entity string,
	rc *permission.RequestContext,
) func(action.Record, error) (action.Record, error) {
	return func(r action.Record, err error) (action.Record, error) {
		if err == nil && h.hide(entity, rc) {
			r = withoutOriginKeys(r)
		}
		return r, err
	}
}

// RefuseOriginKeys refuses data that sets an origin key: only newOriginKey does, and a client never
// reads one back to send. A new zone has no key, so it may not name a slot or a hint either (the
// hints of an existing zone are protected fields: sending them back unchanged is fine).
func RefuseOriginKeys(data action.Object, creating bool) error {
	fieldErrors := map[string][]string{}
	fields := originKeys
	if creating {
		fields = []string{
			model.FieldOriginKeyA, model.FieldOriginKeyB,
			model.FieldOriginKeyAHint, model.FieldOriginKeyBHint,
			model.FieldOriginLock, model.FieldOriginLockCheckedAt, model.FieldOriginLockNote,
		}
	}
	for _, field := range fields {
		if raw, ok := data[field]; ok && (creating || !isNull(raw)) {
			fieldErrors[field] = []string{msgOriginKey}
		}
	}
	if raw, ok := data[model.FieldOriginKeySlot]; ok && creating && !isNull(raw) {
		fieldErrors[model.FieldOriginKeySlot] = []string{msgOriginKeyEmpty}
	}
	if len(fieldErrors) > 0 {
		return refuse(fieldErrors)
	}
	return nil
}

// CheckOriginKeySlot refuses switching the edge to a slot that holds no key: the edge would send
// nothing, or nothing the origin knows.
func CheckOriginKeySlot(
	ctx context.Context,
	records action.Backend,
	id uuid.UUID,
	data action.Object,
	rc *permission.RequestContext,
) error {
	raw, ok := data[model.FieldOriginKeySlot]
	if !ok || isNull(raw) {
		return nil
	}
	slot, _ := jx.AsString(raw)
	field := originKeyOf(slot)
	if field == "" {
		return refuse(map[string][]string{model.FieldOriginKeySlot: {msgOriginKeyEmpty}})
	}
	got, err := records.Get(ctx, model.Zones, id, rc)
	if err != nil {
		return err
	}
	if key, _ := jx.AsString(got.Record.Data[field]); key == "" {
		return refuse(map[string][]string{model.FieldOriginKeySlot: {msgOriginKeyEmpty}})
	}
	return nil
}

func isNull(raw []byte) bool {
	v := strings.TrimSpace(string(raw))
	return v == "" || v == "null"
}
