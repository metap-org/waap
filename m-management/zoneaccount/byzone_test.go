package zoneaccount_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zoneaccount"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// spy records which zones the store behind ByZone was asked for, on every read.
type spy struct {
	action.Backend
	asked []string
}

func (s *spy) see(rc *permission.RequestContext) {
	s.asked = nil
	for _, sr := range rc.ScopedRoles {
		s.asked = append(s.asked, sr.Role+" "+sr.ScopeType+" "+sr.ScopeID)
	}
}

func (s *spy) List(
	_ context.Context,
	_ string,
	_ query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	s.see(rc)
	return action.ListResult{}, nil
}

func (s *spy) Aggregate(
	_ context.Context,
	_ string,
	_ query.AggregateSpec,
	rc *permission.RequestContext,
) ([]json.RawMessage, error) {
	s.see(rc)
	return nil, nil
}

func (s *spy) Get(
	_ context.Context,
	_ string,
	_ uuid.UUID,
	rc *permission.RequestContext,
) (action.GetResult, error) {
	s.see(rc)
	return action.GetResult{}, nil
}

func (s *spy) GetMany(
	_ context.Context,
	_ string,
	_ []uuid.UUID,
	rc *permission.RequestContext,
) ([]action.GetManyResult, error) {
	s.see(rc)
	return nil, nil
}

// readEach runs every read of ByZone for who.
func readEach(
	t *testing.T,
	b zoneaccount.ByZone,
	who *permission.RequestContext,
	check func(name string, err error),
) {
	t.Helper()
	_, err := b.List(t.Context(), model.SecurityEvents, query.ListInput{}, who)
	check("list", err)
	_, err = b.Aggregate(t.Context(), model.SecurityEvents, query.AggregateSpec{}, who)
	check("aggregate", err)
	_, err = b.Get(t.Context(), model.SecurityEvents, uuid.New(), who)
	check("get", err)
	_, err = b.GetMany(t.Context(), model.SecurityEvents, nil, who)
	check("batch", err)
}

// A role in an account, or on a zone, reads the events of those zones; a zone that came from
// another account from that moment on only.
func TestScopedRolesReadTheirZones(t *testing.T) {
	zones := &actiontest.Records{}
	account, empty := uuid.NewString(), uuid.NewString()
	own, moved, unclear := uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	zones.Store(model.Zones, own, map[string]any{model.FieldAccountID: account})
	zones.Store(model.Zones, moved, map[string]any{
		model.FieldAccountID:     account,
		model.FieldTransferredAt: at.Format(time.RFC3339),
	})
	zones.Store(model.Zones, unclear, map[string]any{model.FieldTransferredAt: "yesterday"})
	nothing := "viewer zone " + uuid.Nil.String()

	for name, c := range map[string]struct {
		scope, id string
		want      []string
	}{
		"account": {model.ScopeAccount, account, []string{
			"viewer zone " + own.String(),
			"viewer zone " + model.ZoneSince(moved.String(), at),
		}},
		"account without zones":   {model.ScopeAccount, empty, []string{nothing}},
		"zone":                    {model.ScopeZone, own.String(), []string{"viewer zone " + own.String()}},
		"zone that is gone":       {model.ScopeZone, uuid.NewString(), []string{nothing}},
		"not a zone id":           {model.ScopeZone, "x", []string{nothing}},
		"unknown transfer time":   {model.ScopeZone, unclear.String(), []string{nothing}},
		"a scope of other things": {"team", own.String(), []string{nothing}},
	} {
		inner := &spy{}
		who := actiontest.Caller()
		held := permission.ScopedRole{
			Role:      "viewer",
			ScopeType: c.scope,
			ScopeID:   c.id,
		}
		who.ScopedRoles = []permission.ScopedRole{held}
		readEach(t, zoneaccount.NewByZone(inner, zones), who, func(read string, err error) {
			require.NoError(t, err, "%s: %s", name, read)
			assert.ElementsMatch(t, c.want, inner.asked, "%s: %s", name, read)
		})
		assert.Equal(t, []permission.ScopedRole{held}, who.ScopedRoles, "the caller is not changed")
	}
}

// The same scope held twice is looked up once and keeps both roles; system-wide roles pass as they
// are, without asking for any zone.
func TestRolesThatNeedNoLookup(t *testing.T) {
	zones, inner := &actiontest.Records{}, &spy{}
	id := uuid.New()
	zones.Store(model.Zones, id, map[string]any{})
	who := actiontest.Caller()
	for _, role := range []string{"viewer", "analyst"} {
		who.ScopedRoles = append(who.ScopedRoles, permission.ScopedRole{
			Role:      role,
			ScopeType: model.ScopeZone,
			ScopeID:   id.String(),
		})
	}
	b := zoneaccount.NewByZone(inner, zones)
	_, err := b.List(t.Context(), model.SecurityEvents, query.ListInput{}, who)
	require.NoError(t, err)
	assert.Equal(t,
		[]string{"viewer zone " + id.String(), "analyst zone " + id.String()}, inner.asked)

	zones.FailRead = func(_, _ string) error { return actiontest.ErrDown }
	_, err = b.List(
		t.Context(),
		model.SecurityEvents,
		query.ListInput{},
		actiontest.Caller("admin"),
	)
	require.NoError(t, err)
	assert.Empty(t, inner.asked)
}

// More zones than one page holds are all found.
func TestAnAccountWithManyZones(t *testing.T) {
	zones, inner := &actiontest.Records{}, &spy{}
	account := uuid.NewString()
	for range model.DefaultMaxListLimit + 1 {
		zones.Store(model.Zones, uuid.New(), map[string]any{model.FieldAccountID: account})
	}
	who := actiontest.Caller()
	who.ScopedRoles = []permission.ScopedRole{{
		Role:      "viewer",
		ScopeType: model.ScopeAccount,
		ScopeID:   account,
	}}
	_, err := zoneaccount.NewByZone(inner, zones).
		List(t.Context(), model.SecurityEvents, query.ListInput{}, who)
	require.NoError(t, err)
	assert.Len(t, inner.asked, model.DefaultMaxListLimit+1)
}

// Zones that cannot be read stop the read: guessing would show too much or nothing at all.
func TestZonesThatCannotBeRead(t *testing.T) {
	for _, scope := range []string{model.ScopeAccount, model.ScopeZone} {
		zones := &actiontest.Records{}
		zones.FailRead = func(_, _ string) error { return actiontest.ErrDown }
		who := actiontest.Caller()
		who.ScopedRoles = []permission.ScopedRole{{
			Role:      "viewer",
			ScopeType: scope,
			ScopeID:   uuid.NewString(),
		}}
		readEach(t, zoneaccount.NewByZone(&spy{}, zones), who, func(read string, err error) {
			require.Error(t, err, "%s: %s", scope, read)
		})
	}
}
