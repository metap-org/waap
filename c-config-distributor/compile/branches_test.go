package compile

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/ruleset"
)

func TestStatusComesFromTheDataOrTheEnvelope(t *testing.T) {
	assert.True(t, Publishable(record("z", strPtr("active"), nil)))
	assert.False(t, Publishable(record("z", nil, nil)))

	compiled, ok := CompileZone(
		record("z", strPtr("paused"), map[string]any{"hostname": "a.test"}),
		"t1", nil, nil, nil,
	)
	require.True(t, ok)
	assert.Equal(t, "paused", compiled.Status)
	assert.Equal(t, "monitor", compiled.ProtectionMode)

	compiled, ok = CompileZone(
		record("z", nil, map[string]any{"hostname": "a.test"}),
		"t1", nil, nil, nil,
	)
	require.True(t, ok)
	assert.Equal(t, "pending", compiled.Status)
}

func TestEveryAuthoredNameOfAnActionFieldAndOperator(t *testing.T) {
	for raw, want := range map[string]ruleset.Action{
		"block":     ruleset.ActionBlock,
		"challenge": ruleset.ActionChallenge,
		"allow":     ruleset.ActionAllow,
		"log":       ruleset.ActionLog,
		"":          ruleset.ActionLog,
	} {
		assert.Equal(t, want, actionFrom(raw), raw)
	}
	for want, names := range map[ruleset.Field][]string{
		ruleset.FieldUriPath:      {"uri.path", "uriPath"},
		ruleset.FieldUriQuery:     {"uri.query", "uriQuery"},
		ruleset.FieldMethod:       {"method", "http.method"},
		ruleset.FieldHeader:       {"header", "http.header"},
		ruleset.FieldSourceIp:     {"ip", "source.ip", "sourceIp"},
		ruleset.FieldSourceIpCidr: {"ip.cidr", "sourceIpCidr"},
		ruleset.FieldCountry:      {"country", "geo.country"},
		ruleset.FieldUserAgent:    {"userAgent", "http.userAgent"},
	} {
		for _, name := range names {
			got, ok := fieldFrom(name)
			assert.True(t, ok, name)
			assert.Equal(t, want, got, name)
		}
	}
	for want, names := range map[ruleset.Op][]string{
		ruleset.OpEq:          {"eq", "equals"},
		ruleset.OpNotEq:       {"ne", "neq", "notEquals"},
		ruleset.OpContains:    {"contains"},
		ruleset.OpNotContains: {"notContains"},
		ruleset.OpContainsCi:  {"containsCi", "icontains"},
		ruleset.OpStartsWith:  {"startsWith"},
		ruleset.OpEndsWith:    {"endsWith"},
		ruleset.OpIn:          {"in"},
		ruleset.OpNotIn:       {"notIn"},
		ruleset.OpRegex:       {"regex"},
	} {
		for _, name := range names {
			got, ok := opFrom(name)
			assert.True(t, ok, name)
			assert.Equal(t, want, got, name)
		}
	}
}

func TestConditionsThatCannotBeRepresented(t *testing.T) {
	long := strings.Repeat("a", MaxMatchValueLength+1)
	for name, condition := range map[string]string{
		"not an object":       `[1]`,
		"all is not a list":   `{"all":1}`,
		"any is not a list":   `{"any":1}`,
		"bad member of all":   `{"all":[1]}`,
		"bad member of any":   `{"any":[1]}`,
		"bad inside not":      `{"not":1}`,
		"no field":            `{"op":"eq","value":"x"}`,
		"field is not text":   `{"field":1,"op":"eq","value":"x"}`,
		"no operator":         `{"field":"uriPath","value":"x"}`,
		"operator not text":   `{"field":"uriPath","op":1,"value":"x"}`,
		"value too long":      `{"field":"uriPath","op":"eq","value":"` + long + `"}`,
		"list value too long": `{"field":"uriPath","op":"in","values":["` + long + `"]}`,
		"regex without value": `{"field":"uriPath","op":"regex","values":["x"]}`,
		"regex too long":      `{"field":"uriPath","op":"regex","value":"` + strings.Repeat("a", MaxRegexLength+1) + `"}`,
		"condition too large": `"` + strings.Repeat("a", MaxMatchBytes) + `"`,
		"value is an object":  `{"field":"uriPath","op":"eq","value":{}}`,
	} {
		_, ok := ParseMatch(json.RawMessage(condition))
		assert.False(t, ok, name)
	}
}

func TestNumbersAndBooleansAreComparedAsText(t *testing.T) {
	for condition, want := range map[string]string{
		`{"field":"uriPath","op":"eq","value":42}`:   "42",
		`{"field":"uriPath","op":"eq","value":true}`: "true",
	} {
		expr, ok := ParseMatch(json.RawMessage(condition))
		require.True(t, ok, condition)
		assert.Equal(t, want, *expr.Predicate.Value)
	}
}

func TestDefaultsOfARuleAndAPolicyThatSayNothing(t *testing.T) {
	rule, ok := compileRule(record("r", nil, map[string]any{"ruleType": "rateLimit"}))
	require.True(t, ok)
	assert.Equal(t, "unnamed", rule.Name)
	assert.EqualValues(t, 1000, rule.Priority)
	assert.Equal(t, &ruleset.RateLimit{
		Threshold:     100,
		WindowSeconds: 60,
	}, rule.RateLimit)

	plain, ok := compileRule(record("r", nil, nil))
	require.True(t, ok)
	assert.Equal(t, "waf", plain.RuleType)

	policy, ok := compileDdos(record("d", nil, nil))
	require.True(t, ok)
	assert.Equal(t, "medium", policy.Sensitivity)
	assert.EqualValues(t, 500, policy.RequestRateThreshold)
	assert.EqualValues(t, defaultBurstWindowSeconds, policy.BurstWindowSeconds)
	assert.EqualValues(t, 1000, policy.Priority)
}

func TestAnAccessListEntryNeedsATypeAndAValue(t *testing.T) {
	compiled, ok := CompileZone(
		record("z", nil, map[string]any{"hostname": "a.test"}),
		"t1", nil, nil, []management.Record{record("a", nil, nil)},
	)
	require.True(t, ok)
	assert.Empty(t, compiled.Rules)

	_, ok = compileIPAccessList(record("a", nil, map[string]any{"value": "10.0.0.1"}))
	assert.False(t, ok)
	_, ok = compileIPAccessList(record("a", nil, map[string]any{"type": "blacklist"}))
	assert.False(t, ok)
}

func TestAnUnreadableExpiryNeverDropsAProtection(t *testing.T) {
	assert.False(t, expired(record("r", nil, map[string]any{"expiresAt": "soon"})))
}

func TestUnderAttackEndsWithItsTime(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	zone := func(until string) management.Record {
		return record("z", nil, map[string]any{"underAttackUntil": until})
	}

	assert.Nil(t, underAttackUntil(zone(""), "a.test", at))
	assert.Nil(t, underAttackUntil(zone("tomorrow"), "a.test", at))
	assert.Nil(t, underAttackUntil(zone("2026-12-01T11:00:00Z"), "a.test", at))
	got := underAttackUntil(zone("2026-12-01T20:00:00+07:00"), "a.test", at)
	require.NotNil(t, got)
	assert.Equal(t, time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC), *got)
}

func TestTheOriginKeyIsTheOneTheSlotNames(t *testing.T) {
	zone := func(fields map[string]any) management.Record { return record("z", nil, fields) }
	keys := map[string]any{"originKeyA": "ka", "originKeyB": "kb"}
	with := func(slot any) map[string]any {
		out := map[string]any{"originKeySlot": slot}
		for k, v := range keys {
			out[k] = v
		}
		return out
	}

	assert.Equal(t, "ka", originAuth(zone(with("a"))))
	assert.Equal(t, "kb", originAuth(zone(with("b"))))
	assert.Empty(t, originAuth(zone(with(nil))), "no slot, no lock")
	assert.Empty(t, originAuth(zone(with("c"))))
	assert.Empty(t, originAuth(zone(map[string]any{"originKeySlot": "a"})), "an empty slot")
}

func TestARulesModeDecidesWhetherItIsLogOnly(t *testing.T) {
	for mode, want := range map[any]bool{"logOnly": true, "enforce": false, nil: false} {
		fields := map[string]any{}
		if mode != nil {
			fields["mode"] = mode
		}
		rule, ok := compileRule(record("r", nil, fields))
		require.True(t, ok)
		assert.Equal(t, want, rule.LogOnly, mode)
	}
}
