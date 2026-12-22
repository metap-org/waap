// Layer: APP · rule. What a config version's rollback writes. No I/O.

package rollback

import (
	"encoding/json"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// Source is one record a config version was compiled from (c-config-distributor sync.SourceRecord).
type Source struct {
	ID   string        `json:"id"`
	Data action.Object `json:"data"`
}

// Sources is a config version's snapshot of what it was compiled from.
type Sources struct {
	Zone                *Source  `json:"zone"`
	DdosPolicies        []Source `json:"ddosPolicies"`
	FirewallRules       []Source `json:"firewallRules"`
	IPAccessLists       []Source `json:"ipAccessLists"`
	GlobalFirewallRules []Source `json:"globalFirewallRules"`
	GlobalIPAccessLists []Source `json:"globalIpAccessLists"`
}

// Skipped is a record of the version a rollback does not restore, and why (D6).
type Skipped struct {
	Entity string `json:"entity"`
	ID     string `json:"id"`
	Why    string `json:"why"` // "global" or "expired"
}

// Reasons a record is not restored.
const (
	SkipGlobal  = "global"
	SkipExpired = "expired"
)

// Plan is what a rollback writes and what it leaves alone.
type Plan struct {
	Operations []changes.Operation `json:"operations"`
	Skipped    []Skipped           `json:"skipped"`
}

// zoneEntities pairs each kind of zone record with where a snapshot holds it.
func (s Sources) zoneEntities() map[string][]Source {
	return map[string][]Source{
		model.DdosPolicies:  s.DdosPolicies,
		model.FirewallRules: s.FirewallRules,
		model.IPAccessLists: s.IPAccessLists,
	}
}

// PlanRollback lists the operations that make the zone's own records and traffic settings what
// target holds (docs/delivery/management/07-phien-ban-cau-hinh.md, D5, D6):
//
//   - a record of the zone that target does not hold is deleted, one it holds that is gone is
//     created again (with a new id), one that differs is updated to target's values;
//   - a record created again by an earlier rollback has another id than target's, so a record
//     whose values are the same as a target record's stands for it: rolling back twice to the
//     same version changes nothing the second time;
//   - a temporary record of target that has expired by now is neither created nor changed;
//   - records for every zone are never touched (they apply to other zones too), only listed;
//   - Under Attack is not a traffic setting a rollback restores (the emergency channel's), and
//     neither is the origin key in use (ADR-0051).
//
// Deletes come first, so a restored record never collides with one that is going.
func PlanRollback(
	target Sources,
	current versions.Snapshot,
	zone action.Object,
	now time.Time,
) Plan {
	plan := Plan{
		Operations: []changes.Operation{},
		Skipped:    []Skipped{},
	}
	var writes []changes.Operation
	for _, entity := range []string{model.DdosPolicies, model.FirewallRules, model.IPAccessLists} {
		deletes, entityWrites, skipped := planEntity(entity, target.zoneEntities()[entity],
			current[entity], now)
		plan.Operations = append(plan.Operations, deletes...)
		writes = append(writes, entityWrites...)
		plan.Skipped = append(plan.Skipped, skipped...)
	}
	plan.Operations = append(plan.Operations, writes...)
	if settings := changedSettings(target, zone); len(settings) > 0 && target.Zone != nil {
		plan.Operations = append(plan.Operations, changes.Operation{
			Op:     changes.OpUpdate,
			Entity: model.Zones,
			ID:     target.Zone.ID,
			Data:   settings,
		})
	}
	for _, list := range []struct {
		entity string
		items  []Source
	}{
		{model.FirewallRules, target.GlobalFirewallRules},
		{model.IPAccessLists, target.GlobalIPAccessLists},
	} {
		for _, src := range list.items {
			plan.Skipped = append(plan.Skipped, Skipped{
				Entity: list.entity,
				ID:     src.ID,
				Why:    SkipGlobal,
			})
		}
	}
	return plan
}

// planEntity compares one kind of zone record: target's against the zone's now.
func planEntity(
	entity string,
	target []Source,
	current []versions.SnapshotItem,
	now time.Time,
) (deletes, writes []changes.Operation, skipped []Skipped) {
	have := map[string]action.Object{}
	for _, item := range current {
		have[item.ID] = restorable(item.Data)
	}
	// Pair by id first, then a target record with no record of its id takes a current record
	// with the same values that nothing else took.
	matched := map[string]bool{}
	var unpaired []Source
	for _, src := range target {
		if _, ok := have[src.ID]; ok {
			matched[src.ID] = true
		} else if !expired(src.Data, now) {
			unpaired = append(unpaired, src)
		}
	}
	var creates []Source
	for _, src := range unpaired {
		data := restorable(src.Data)
		twin := ""
		for _, item := range current {
			if !matched[item.ID] && same(have[item.ID], data) {
				twin = item.ID
				break
			}
		}
		if twin == "" {
			creates = append(creates, src)
			continue
		}
		matched[twin] = true
	}
	for _, item := range current {
		if !matched[item.ID] {
			deletes = append(deletes, changes.Operation{
				Op:     changes.OpDelete,
				Entity: entity,
				ID:     item.ID,
			})
		}
	}
	for _, src := range target {
		data := restorable(src.Data)
		existing, ok := have[src.ID]
		switch {
		case expired(src.Data, now):
			skipped = append(skipped, Skipped{
				Entity: entity,
				ID:     src.ID,
				Why:    SkipExpired,
			})
		case ok && !same(existing, data):
			writes = append(writes, changes.Operation{
				Op:     changes.OpUpdate,
				Entity: entity,
				ID:     src.ID,
				Data:   withCleared(existing, data),
			})
		}
	}
	for _, src := range creates {
		writes = append(writes, changes.Operation{
			Op:     changes.OpCreate,
			Entity: entity,
			Data:   restorable(src.Data),
		})
	}
	return deletes, writes, skipped
}

// restorable is a record's values as a change writes them: without what the record's service fills
// in itself (its zone, from the change; its account, from the zone).
func restorable(data action.Object) action.Object {
	out := jx.Clone(data)
	delete(out, model.FieldZoneID)
	delete(out, model.FieldAccountID)
	// The server dates a move to log only; a rule from before modes existed is enforce.
	delete(out, model.FieldLogOnlySince)
	if mode, _ := jx.AsString(out[model.FieldRuleMode]); mode == model.RuleModeEnforce {
		delete(out, model.FieldRuleMode)
	}
	return out
}

// withCleared is target plus a null for every field current has and target does not.
func withCleared(current, target action.Object) action.Object {
	out := jx.Clone(target)
	for field := range current {
		if _, ok := out[field]; !ok {
			out[field] = json.RawMessage("null")
		}
	}
	return out
}

// changedSettings is the traffic settings of target's zone that differ from the zone now.
func changedSettings(target Sources, zone action.Object) action.Object {
	if target.Zone == nil {
		return nil
	}
	out := action.Object{}
	for _, field := range guard.ZoneTrafficSettings {
		// The origin key in use is not restored: the slot may hold another key by now, and going
		// back to no key, or to a key the origin no longer accepts, cuts the edge off (ADR-0051).
		if field == model.FieldOriginKeySlot {
			continue
		}
		want, ok := target.Zone.Data[field]
		if !ok {
			want = json.RawMessage("null")
		}
		have, ok := zone[field]
		if !ok {
			have = json.RawMessage("null")
		}
		if !sameValue(want, have) {
			out[field] = want
		}
	}
	return out
}

// expired is true for a temporary record whose time is up.
func expired(data action.Object, now time.Time) bool {
	raw, _ := jx.AsString(data[model.FieldExpiresAt])
	if raw == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	return err == nil && !at.After(now)
}

func same(a, b action.Object) bool {
	ra, _ := json.Marshal(a) // raw values: cannot fail
	rb, _ := json.Marshal(b)
	return sameValue(ra, rb)
}

// sameValue compares two JSON values whatever their spelling (key order, spaces).
func sameValue(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	rx, _ := json.Marshal(x)
	ry, _ := json.Marshal(y)
	return string(rx) == string(ry)
}
