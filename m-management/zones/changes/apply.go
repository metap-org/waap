// Layer: APP · service. Applying a change to a zone, and what that altered.

package changes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// state is what a change can alter: the policy, and the zone's traffic settings when the change
// touches them (nil otherwise, so that an unrelated edit of them does not make it stale).
type state struct {
	policy   versions.Snapshot
	settings action.Object
}

func (st state) hash() (string, error) {
	policy, err := versions.Hash(st.policy)
	if err != nil || st.settings == nil {
		return policy, err
	}
	settings, err := json.Marshal(st.settings)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(policy), settings...))
	return hex.EncodeToString(sum[:]), nil
}

// read is the state of the change's zone, and the lock version of each policy record.
func (s Service) read(
	ctx context.Context,
	zoneID uuid.UUID,
	withZone bool,
	rc *permission.RequestContext,
) (state, map[string]int32, error) {
	policy, lockVersions, err := versions.ReadZoneState(ctx, s.Records, zoneID, rc)
	if err != nil || !withZone {
		return state{policy: policy}, lockVersions, err
	}
	zone, err := s.Records.Get(ctx, model.Zones, zoneID, rc)
	if err != nil {
		return state{}, nil, err
	}
	settings := action.Object{}
	for _, field := range guard.ZoneTrafficSettings {
		if value, ok := zone.Record.Data[field]; ok {
			settings[field] = value
		}
	}
	return state{
		policy:   policy,
		settings: settings,
	}, lockVersions, nil
}

// operationError carries which operation failed.
type operationError struct {
	index int
	err   error
}

func (e *operationError) Error() string { return fmt.Sprintf("operation %d: %v", e.index, e.err) }
func (e *operationError) Unwrap() error { return e.err }

// apply runs ops on the zone as rc. ctx must be inside a Step. It returns the zone's policy before
// and after.
func (s Service) apply(
	ctx context.Context,
	zoneID uuid.UUID,
	ops []Operation,
	rc *permission.RequestContext,
) (before, after state, err error) {
	before, lockVersions, err := s.read(ctx, zoneID, touchesZone(ops), rc)
	if err != nil {
		return state{}, state{}, err
	}
	mine := map[string]string{}
	for entity, items := range before.policy {
		for _, it := range items {
			mine[it.ID] = entity
		}
	}
	// One version for the whole change, recorded by the caller of apply, not one per operation.
	writes := guard.Publishing(versions.WithoutVersions(ctx))
	for i, op := range ops {
		fail := func(err error) (state, state, error) {
			return state{}, state{}, &operationError{
				index: i,
				err:   err,
			}
		}
		if op.Entity == model.Zones {
			if zoneID == uuid.Nil || op.ID != zoneID.String() {
				return fail(invalid("a change stays in its own zone"))
			}
			// Read just before: other operations may have written the zone.
			zone, err := s.Records.Get(ctx, model.Zones, zoneID, rc)
			if err != nil {
				return fail(err)
			}
			if _, err := s.Policy.Update(
				writes,
				model.Zones,
				zoneID,
				zone.Record.Version,
				op.Data,
				rc,
				nil,
			); err != nil {
				return fail(err)
			}
			continue
		}
		if raw, ok := op.Data[model.FieldZoneID]; ok && !sameZone(raw, zoneID) {
			return fail(invalid("a change stays in its own zone"))
		}
		if op.Op == OpCreate {
			data := jx.Clone(op.Data)
			if zoneID != uuid.Nil {
				data[model.FieldZoneID] = jx.String(zoneID.String())
			}
			if _, err := s.Policy.Create(writes, op.Entity, data, rc, nil); err != nil {
				return fail(err)
			}
			continue
		}
		if mine[op.ID] != op.Entity {
			return fail(action.NotFound("This zone has no such record."))
		}
		id := uuid.MustParse(op.ID)
		if op.Op == OpUpdate {
			_, err = s.Policy.Update(writes, op.Entity, id, lockVersions[op.ID], op.Data, rc, nil)
		} else {
			_, err = s.Policy.Delete(writes, op.Entity, id, lockVersions[op.ID], rc, nil)
		}
		if err != nil {
			return fail(err)
		}
	}
	after, _, err = s.read(ctx, zoneID, before.settings != nil, rc)
	return before, after, err
}

func orNull(value json.RawMessage) json.RawMessage {
	if len(value) == 0 {
		return json.RawMessage("null")
	}
	return value
}

// sameZone says whether a zoneId in an operation's data names the change's own zone; for a
// global change, whether it names none.
func sameZone(raw json.RawMessage, zoneID uuid.UUID) bool {
	id, isString := jx.AsString(raw)
	if zoneID == uuid.Nil {
		return string(raw) == "null" || (isString && id == "")
	}
	return id == zoneID.String()
}

// diff lists what differs between two states of zone zoneID.
func diff(zoneID uuid.UUID, from, to state) []DiffEntry {
	out := []DiffEntry{}
	was, is := action.Object{}, action.Object{}
	for _, field := range guard.ZoneTrafficSettings {
		a, b := orNull(from.settings[field]), orNull(to.settings[field])
		if string(a) != string(b) {
			was[field], is[field] = a, b
		}
	}
	if len(is) > 0 {
		out = append(out, DiffEntry{
			Kind:   OpUpdate,
			Entity: model.Zones,
			ID:     zoneID.String(),
			Before: was,
			After:  is,
		})
	}
	before, after := from.policy, to.policy
	for _, entity := range []string{model.DdosPolicies, model.FirewallRules, model.IPAccessLists} {
		old := map[string]action.Object{}
		for _, it := range before[entity] {
			old[it.ID] = it.Data
		}
		kept := map[string]bool{}
		for _, it := range after[entity] {
			was, existed := old[it.ID]
			kept[it.ID] = true
			if !existed {
				// The id a check gave a new record is not the id publishing will give it.
				out = append(out, DiffEntry{
					Kind:   OpCreate,
					Entity: entity,
					After:  it.Data,
				})
				continue
			}
			a, _ := json.Marshal(was)
			b, _ := json.Marshal(it.Data)
			if string(a) != string(b) {
				out = append(out, DiffEntry{
					Kind:   OpUpdate,
					Entity: entity,
					ID:     it.ID,
					Before: was,
					After:  it.Data,
				})
			}
		}
		for _, it := range before[entity] {
			if !kept[it.ID] {
				out = append(out, DiffEntry{
					Kind:   OpDelete,
					Entity: entity,
					ID:     it.ID,
					Before: it.Data,
				})
			}
		}
	}
	return out
}
