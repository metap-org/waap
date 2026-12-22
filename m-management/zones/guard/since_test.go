package guard_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func object(pairs map[string]any) action.Object {
	out := action.Object{}
	for k, v := range pairs {
		out[k], _ = json.Marshal(v)
	}
	return out
}

func TestTheServerDatesAMoveToHoldingBack(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	stamp := `"2026-12-22T10:00:00.000Z"`
	monitor := object(
		map[string]any{"protectionMode": "monitor", "monitorSince": "2026-12-01T00:00:00Z"},
	)
	enforce := object(map[string]any{"protectionMode": "enforce"})
	for name, tc := range map[string]struct {
		before, data action.Object
		want         string // "" = not written
	}{
		"a new zone in monitor":        {nil, object(map[string]any{"protectionMode": "monitor"}), stamp},
		"a new zone that enforces":     {nil, enforce, ""},
		"to monitor":                   {enforce, monitor, stamp},
		"still monitor keeps the date": {monitor, monitor, ""},
		"to enforce clears it":         {monitor, enforce, "null"},
		"the mode not named":           {monitor, object(map[string]any{"monitorSince": "x"}), ""},
	} {
		got := guard.StampMonitorSince(tc.before, tc.data, now)
		if tc.want == "" {
			assert.NotContains(t, got, model.FieldMonitorSince, name)
		} else {
			assert.JSONEq(t, tc.want, string(got[model.FieldMonitorSince]), name)
		}
	}

	rule := guard.StampLogOnlySince(nil, object(map[string]any{"mode": "logOnly"}), now)
	assert.JSONEq(t, stamp, string(rule[model.FieldLogOnlySince]))
	assert.True(t, guard.NamesMode(model.FirewallRules, rule))
	assert.False(t, guard.NamesMode(model.Zones, rule))
}
