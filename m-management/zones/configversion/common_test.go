package configversion_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/configversion"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// store is versions some of which a caller with wider roles than the zone's reads.
type store struct {
	*actiontest.Records
	wide map[uuid.UUID]bool
	err  error // of the read with the wider roles
}

func zoneOnly(rc *permission.RequestContext) bool {
	for _, sr := range rc.ScopedRoles {
		if sr.ScopeType == model.ScopeZoneHistory {
			return true
		}
	}
	return false
}

func (s *store) GetMany(
	ctx context.Context,
	entity string,
	ids []uuid.UUID,
	rc *permission.RequestContext,
) ([]action.GetManyResult, error) {
	if zoneOnly(rc) {
		return s.Records.GetMany(ctx, entity, ids, rc)
	}
	var out []action.GetManyResult
	for _, id := range ids {
		if s.wide[id] {
			out = append(out, action.GetManyResult{ID: id})
		}
	}
	return out, s.err
}

func (s *store) Aggregate(
	context.Context,
	string,
	query.AggregateSpec,
	*permission.RequestContext,
) ([]json.RawMessage, error) {
	return []json.RawMessage{}, nil
}

const (
	sources = `{"zone":{"id":"z"},"firewallRules":[{"id":"own"}],
		"globalFirewallRules":[{"id":"g1"}],"globalIpAccessLists":[{"id":"g2"}]}`
	compiled = `{"hostname":"a.test","rules":[{"id":"own"},{"id":"g1"},{"id":"g2"}]}`
)

func newStore() (*store, configversion.Backend) {
	s := &store{
		Records: &actiontest.Records{},
		wide:    map[uuid.UUID]bool{},
	}
	return s, configversion.New(s, nil, 0)
}

func (s *store) version(sources, compiled string) uuid.UUID {
	id := uuid.New()
	data := map[string]any{"number": 1}
	if sources != "" {
		data["sources"] = json.RawMessage(sources)
	}
	if compiled != "" {
		data["compiled"] = json.RawMessage(compiled)
	}
	s.Store(model.ConfigVersions, id, data)
	return id
}

// member reaches one zone through its group.
func member() *permission.RequestContext {
	who := actiontest.Caller()
	for _, scope := range []string{model.ScopeZoneGroup, model.ScopeZone, model.ScopeZoneHistory} {
		who.ScopedRoles = append(who.ScopedRoles, permission.ScopedRole{
			Role:      "viewer",
			ScopeType: scope,
			ScopeID:   "x",
		})
	}
	return who
}

// Whoever reaches a version only through its zone gets it without the rules for every zone, on
// every read; one they also read through their account is whole.
func TestCommonRulesAreLeftOut(t *testing.T) {
	s, b := newStore()
	hidden, whole := s.version(sources, compiled), s.version(sources, compiled)
	s.wide[whole] = true
	check := func(id uuid.UUID, data action.Object) {
		if id == whole {
			assert.JSONEq(t, sources, string(data["sources"]))
			assert.JSONEq(t, compiled, string(data["compiled"]))
			return
		}
		assert.JSONEq(t, `{"zone":{"id":"z"},"firewallRules":[{"id":"own"}]}`,
			string(data["sources"]))
		assert.JSONEq(t, `{"hostname":"a.test","rules":[{"id":"own"}]}`, string(data["compiled"]))
	}
	who := member()
	listed, err := b.List(t.Context(), model.ConfigVersions, query.ListInput{Limit: 5}, who)
	require.NoError(t, err)
	require.Len(t, listed.Data, 2)
	for _, r := range listed.Data {
		check(r.ID, r.Data)
	}
	many, err := b.GetMany(t.Context(), model.ConfigVersions, []uuid.UUID{hidden, whole}, who)
	require.NoError(t, err)
	require.Len(t, many, 2)
	for _, r := range many {
		check(r.ID, r.Record.Data)
	}
	for _, id := range []uuid.UUID{hidden, whole} {
		one, err := b.Get(t.Context(), model.ConfigVersions, id, who)
		require.NoError(t, err)
		check(id, one.Record.Data)
	}

	s.err = action.Forbidden("no other role") // reads no version through anything else
	one, err := b.Get(t.Context(), model.ConfigVersions, hidden, who)
	require.NoError(t, err)
	check(hidden, one.Record.Data)
	assert.JSONEq(t, compiled, string(s.Stored[hidden].Data["compiled"]), "the stored one is whole")

	one, err = b.Get(t.Context(), model.ConfigVersions, hidden, actiontest.Caller("viewer"))
	require.NoError(t, err)
	assert.JSONEq(t, sources, string(one.Record.Data["sources"]), "a system-wide role")
}

// A snapshot that cannot be told apart is not shown at all.
func TestAnUnreadableSnapshotIsLeftOut(t *testing.T) {
	for name, c := range map[string]struct {
		sources, compiled string
		keepsSources      bool
	}{
		"no sources":           {"", compiled, false},
		"sources not a map":    {`[]`, compiled, false},
		"common not a list":    {`{"globalFirewallRules":7}`, compiled, false},
		"compiled not a map":   {sources, `[]`, true},
		"compiled missing":     {sources, "", true},
		"compiled rules wrong": {sources, `{"rules":7}`, true},
	} {
		s, b := newStore()
		id := s.version(c.sources, c.compiled)
		one, err := b.Get(t.Context(), model.ConfigVersions, id, member())
		require.NoError(t, err, name)
		assert.NotContains(t, one.Record.Data, "compiled", name)
		if c.keepsSources {
			assert.Contains(t, one.Record.Data, "sources", name)
		} else {
			assert.NotContains(t, one.Record.Data, "sources", name)
		}
	}
}

// Asking what a snapshot holds would answer the same question as showing it.
func TestAskingAboutCommonRulesIsRefused(t *testing.T) {
	_, b := newStore()
	text := `Compiled ~ "secret"`
	group := "sources"
	list := func(who *permission.RequestContext, in query.ListInput) int {
		_, err := b.List(t.Context(), model.ConfigVersions, in, who)
		return actiontest.Status(err)
	}
	count := func(who *permission.RequestContext, spec query.AggregateSpec) int {
		_, err := b.Aggregate(t.Context(), model.ConfigVersions, spec, who)
		return actiontest.Status(err)
	}
	assert.Equal(t, 403, list(member(), query.ListInput{JQL: &text}))
	assert.Equal(t, 403, list(member(), query.ListInput{Filters: [][2]string{{"sources", "x"}}}))
	assert.Equal(t, 200, list(member(), query.ListInput{Filters: [][2]string{{"zoneId", "x"}}}))
	assert.Equal(t, 200, list(actiontest.Caller("viewer"), query.ListInput{JQL: &text}))
	assert.Equal(t, 403, count(member(), query.AggregateSpec{GroupBy: &group}))
	assert.Equal(t, 200, count(member(), query.AggregateSpec{Metrics: []string{"count"}}))
}

func TestVersionsThatCannotBeRead(t *testing.T) {
	s, b := newStore()
	id := s.version(sources, compiled)
	read := func(want error) {
		t.Helper()
		_, err := b.List(t.Context(), model.ConfigVersions, query.ListInput{Limit: 5}, member())
		assert.ErrorIs(t, err, want)
		_, err = b.Get(t.Context(), model.ConfigVersions, id, member())
		assert.ErrorIs(t, err, want)
		_, err = b.GetMany(t.Context(), model.ConfigVersions, []uuid.UUID{id}, member())
		assert.ErrorIs(t, err, want)
	}
	s.err = actiontest.ErrDown // which of them the caller sees whole cannot be told
	read(actiontest.ErrDown)
	s.FailRead = func(_, _ string) error { return actiontest.ErrDown }
	read(actiontest.ErrDown)
}
