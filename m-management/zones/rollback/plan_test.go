package rollback_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/m-management/zones/rollback"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func obj(kv map[string]any) action.Object {
	out := action.Object{}
	for k, v := range kv {
		out[k], _ = json.Marshal(v)
	}
	return out
}

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func TestARollbackRestoresTheZonesOwnRecords(t *testing.T) {
	target := rollback.Sources{
		Zone: &rollback.Source{ID: "z1", Data: obj(map[string]any{
			model.FieldProtectionMode: "enforce",
			model.FieldOriginAddress:  "203.0.113.1",
			"underAttackUntil":        "2026-12-17T00:00:00Z",
		})},
		FirewallRules: []rollback.Source{
			{
				ID:   "kept",
				Data: obj(map[string]any{"name": "same", "zoneId": "z1", "accountId": "a"}),
			},
			{ID: "edited", Data: obj(map[string]any{"name": "before"})},
			{ID: "gone", Data: obj(map[string]any{"name": "deleted since"})},
			{
				ID:   "lapsed",
				Data: obj(map[string]any{"name": "temporary", "expiresAt": "2026-12-16T11:00:00Z"}),
			},
			{
				ID:   "later",
				Data: obj(map[string]any{"name": "still on", "expiresAt": "2026-12-16T13:00:00Z"}),
			},
		},
		GlobalFirewallRules: []rollback.Source{
			{ID: "g1", Data: obj(map[string]any{"name": "all"})},
		},
		GlobalIPAccessLists: []rollback.Source{{ID: "g2"}},
	}
	current := versions.Snapshot{
		model.FirewallRules: {
			{
				ID:   "kept",
				Data: obj(map[string]any{"name": "same", "zoneId": "z1", "accountId": "a"}),
			},
			{ID: "edited", Data: obj(map[string]any{"name": "after", "note": "x"})},
			{ID: "added", Data: obj(map[string]any{"name": "added since"})},
			{
				ID:   "later",
				Data: obj(map[string]any{"name": "still on", "expiresAt": "2026-12-16T13:00:00Z"}),
			},
		},
	}
	zone := obj(map[string]any{
		model.FieldProtectionMode: "monitor",
		model.FieldOriginAddress:  "203.0.113.1",
		"underAttackUntil":        nil,
	})

	plan := rollback.PlanRollback(target, current, zone, now)

	var got []string
	for _, op := range plan.Operations {
		got = append(got, op.Op+" "+op.Entity+" "+op.ID)
	}
	assert.Equal(t, []string{
		"delete waf.firewall_rules added", // deletes first
		"update waf.firewall_rules edited",
		"create waf.firewall_rules ",
		"update waf.zones z1",
	}, got)
	edit := plan.Operations[1].Data
	assert.JSONEq(t, `"before"`, string(edit["name"]))
	assert.JSONEq(t, `null`, string(edit["note"]), "a field the version did not have is cleared")
	settings := plan.Operations[3].Data
	assert.Equal(
		t,
		action.Object{model.FieldProtectionMode: json.RawMessage(`"enforce"`)},
		settings,
		"only the traffic settings that differ; never Under Attack",
	)
	assert.ElementsMatch(t, []rollback.Skipped{
		{Entity: model.FirewallRules, ID: "lapsed", Why: rollback.SkipExpired},
		{Entity: model.FirewallRules, ID: "g1", Why: rollback.SkipGlobal},
		{Entity: model.IPAccessLists, ID: "g2", Why: rollback.SkipGlobal},
	}, plan.Skipped)
}

func TestAZoneAlreadyAsTheVersionNeedsNothing(t *testing.T) {
	data := obj(map[string]any{"name": "same"})
	target := rollback.Sources{DdosPolicies: []rollback.Source{{ID: "d1", Data: data}}}
	current := versions.Snapshot{model.DdosPolicies: {{ID: "d1", Data: data}}}
	plan := rollback.PlanRollback(target, current, action.Object{}, now)
	assert.Empty(t, plan.Operations)
	assert.Empty(t, plan.Skipped)

	// A value spelled differently is the same value.
	current[model.DdosPolicies][0].Data = action.Object{"name": json.RawMessage(` "same" `)}
	assert.Empty(t, rollback.PlanRollback(target, current, action.Object{}, now).Operations)

	// A zone setting the version did not have is cleared.
	target.Zone = &rollback.Source{ID: "z1", Data: action.Object{}}
	plan = rollback.PlanRollback(target, current, obj(map[string]any{
		model.FieldOriginPort: 8443,
	}), now)
	assert.Equal(t, []changes.Operation{{
		Op:     changes.OpUpdate,
		Entity: model.Zones,
		ID:     "z1",
		Data:   action.Object{model.FieldOriginPort: json.RawMessage("null")},
	}}, plan.Operations)
}

func TestValuesThatAreNotJSONAreComparedAsText(t *testing.T) {
	target := rollback.Sources{
		FirewallRules: []rollback.Source{{ID: "r", Data: action.Object{"x": json.RawMessage("{")}}},
	}
	current := versions.Snapshot{
		model.FirewallRules: {{ID: "r", Data: action.Object{"x": json.RawMessage("{")}}},
	}
	assert.Empty(t, rollback.PlanRollback(target, current, action.Object{}, now).Operations)
}

// A record an earlier rollback created again has a new id; its values stand for the target's
// record, so rolling back to the same version twice does nothing the second time. Two target
// records with the same values still need two records.
func TestARecordCreatedAgainStandsForTheOneItRestored(t *testing.T) {
	entry := map[string]any{"value": "203.0.113.5", "zoneId": "z1"}
	target := rollback.Sources{
		IPAccessLists: []rollback.Source{
			{ID: "old", Data: obj(entry)},
			{ID: "old-twin", Data: obj(entry)},
		},
	}
	current := versions.Snapshot{
		model.IPAccessLists: {
			{ID: "new", Data: obj(map[string]any{"value": "203.0.113.5", "accountId": "a"})},
		},
	}

	plan := rollback.PlanRollback(target, current, nil, now)

	assert.Len(t, plan.Operations, 1, "the second one is created")
	assert.Equal(t, changes.OpCreate, plan.Operations[0].Op)
}

// The origin key in use is never rolled back: the slot may hold another key by now (ADR-0051).
func TestARollbackLeavesTheOriginKeyInUse(t *testing.T) {
	target := rollback.Sources{
		Zone: &rollback.Source{ID: "z1", Data: obj(map[string]any{
			model.FieldProtectionMode: "monitor",
		})},
	}
	zone := obj(map[string]any{
		model.FieldProtectionMode: "monitor",
		model.FieldOriginKeySlot:  "b",
	})

	plan := rollback.PlanRollback(target, versions.Snapshot{}, zone, now)

	assert.Empty(t, plan.Operations)
}

// A rule's log-only date is the server's, and a rule from before modes existed is enforce (ADR-0053).
func TestARollbackComparesRuleModesAsTheEdgeReadsThem(t *testing.T) {
	old := obj(map[string]any{"name": "r"})
	target := rollback.Sources{FirewallRules: []rollback.Source{{ID: "r1", Data: old}}}
	current := versions.Snapshot{model.FirewallRules: {{ID: "r1", Data: obj(map[string]any{
		"name": "r",
		"mode": "enforce",
	})}}}
	assert.Empty(t, rollback.PlanRollback(target, current, action.Object{}, now).Operations)

	current[model.FirewallRules][0].Data = obj(map[string]any{
		"name":         "r",
		"mode":         "logOnly",
		"logOnlySince": "2026-12-01T00:00:00Z",
	})
	plan := rollback.PlanRollback(target, current, action.Object{}, now)
	require.Len(t, plan.Operations, 1)
	assert.Equal(t, action.Object{
		"name": json.RawMessage(`"r"`),
		"mode": json.RawMessage("null"),
	}, plan.Operations[0].Data, "back to enforce, dated by the rule service")
}
