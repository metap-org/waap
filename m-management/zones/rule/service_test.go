package rule

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actionmock"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Unit tests of the rule service against metap's generated actionmock.Backend: no database. The
// end-to-end behavior stays in ../zones_postgres_test.go and ../changes_postgres_test.go.

func newRules(t *testing.T) (*Service, *actionmock.Backend) {
	t.Helper()
	inner := actionmock.NewBackend(t)
	return NewService(Deps{Records: inner}), inner
}

func testRC() *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: uuid.NewString(),
		UserID:   uuid.NewString(),
		Roles:    []string{"admin"},
		HasRoles: true,
	}
}

func obj(t *testing.T, pairs map[string]any) action.Object {
	t.Helper()
	out := action.Object{}
	for k, v := range pairs {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		out[k] = b
	}
	return out
}

func TestInvalidFirewallMatchConditionIsRejectedBeforeReachingCrud(t *testing.T) {
	s, _ := newRules(t) // no expectations: the record service must not be called
	data := obj(t, map[string]any{"matchCondition": map[string]any{"nonsense": true}})

	for name, call := range map[string]func() (action.Record, error){
		"create": func() (action.Record, error) {
			return s.Create(context.Background(), "waf.firewall_rules", testRC(), data, nil)
		},
		"update": func() (action.Record, error) {
			return s.Update(context.Background(), "waf.firewall_rules", testRC(), uuid.New(), 1, data, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := call()
			se, ok := action.AsError(err)
			require.True(t, ok, "got %v", err)
			assert.EqualValues(t, 422, se.Status)
			assert.Contains(t, se.FieldErrors, "matchCondition")
		})
	}
}

func TestInvalidIPAccessListValueIsRejectedBeforeReachingCrud(t *testing.T) {
	s, _ := newRules(t)
	data := obj(t, map[string]any{"value": "999.1.1.1/40"})

	_, err := s.Create(context.Background(), "waf.ip_access_lists", testRC(), data, nil)
	se, ok := action.AsError(err)
	require.True(t, ok, "got %v", err)
	assert.EqualValues(t, 422, se.Status)
	assert.Equal(t, []string{"not a valid IP address or CIDR"}, se.FieldErrors["value"])

	_, err = s.Update(
		context.Background(),
		"waf.ip_access_lists",
		testRC(),
		uuid.New(),
		1,
		data,
		nil,
	)
	se, ok = action.AsError(err)
	require.True(t, ok, "got %v", err)
	assert.EqualValues(t, 422, se.Status)
}

func TestValidIPAccessListValuePassesThroughUnchanged(t *testing.T) {
	s, inner := newRules(t)
	rc := testRC()
	data := obj(t, map[string]any{"value": "10.0.0.0/8"})
	// A record with no zone is global, so change control looks at every account.
	inner.EXPECT().
		List(mock.Anything, "waf.accounts", mock.Anything, mock.Anything).
		Return(action.ListResult{}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.ip_access_lists", data, rc, (*string)(nil)).
		Return(action.Record{ID: uuid.New()}, nil)

	_, err := s.Create(context.Background(), "waf.ip_access_lists", rc, data, nil)
	require.NoError(t, err)
}

func TestGlobalDdosPolicyIsWrittenAsSent(t *testing.T) {
	s, inner := newRules(t)
	rc := testRC()
	data := obj(t, map[string]any{"threshold": 100})
	inner.EXPECT().
		List(mock.Anything, "waf.accounts", mock.Anything, mock.Anything).
		Return(action.ListResult{}, nil)
	inner.EXPECT().
		Create(mock.Anything, "waf.ddos_policies", data, rc, (*string)(nil)).
		Return(action.Record{ID: uuid.New()}, nil)

	_, err := s.Create(context.Background(), "waf.ddos_policies", rc, data, nil)
	require.NoError(t, err)
}

// The account of a rule is its zone's, never the client's: an accountId in the request is dropped
// when the zone cannot be read or has none, and replaced by the zone's when it has one (audit 08 #7).
func TestRuleAccountIsTheZonesNotTheClients(t *testing.T) {
	rc := testRC()
	zoneID, zoneAccount, forged := uuid.New(), uuid.New(), uuid.New()
	rule := func() action.Object {
		return obj(
			t,
			map[string]any{
				"zoneId":    zoneID.String(),
				"accountId": forged.String(),
				"action":    "block",
			},
		)
	}
	// A change request being published skips change control, and no version is kept: only the account is under test.
	ctx := guard.Publishing(versions.WithoutVersions(context.Background()))

	for name, c := range map[string]struct {
		zone   action.GetResult
		err    error
		expect func(action.Object) bool
	}{
		"zone not readable": {err: assert.AnError, expect: func(d action.Object) bool { _, has := d["accountId"]; return !has }},
		"zone with no account": {
			zone:   action.GetResult{Record: action.Record{Data: action.Object{}}},
			expect: func(d action.Object) bool { _, has := d["accountId"]; return !has },
		},
		"zone with an account": {
			zone:   action.GetResult{Record: action.Record{Data: obj(t, map[string]any{"accountId": zoneAccount.String()})}},
			expect: func(d action.Object) bool { return string(d["accountId"]) == `"`+zoneAccount.String()+`"` },
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, inner := newRules(t)
			inner.EXPECT().Get(mock.Anything, "waf.zones", zoneID, rc).Return(c.zone, c.err)
			inner.EXPECT().
				Create(mock.Anything, "waf.firewall_rules", mock.MatchedBy(c.expect), rc, (*string)(nil)).
				Return(action.Record{ID: uuid.New()}, nil)
			_, err := s.Create(ctx, "waf.firewall_rules", rc, rule(), nil)
			require.NoError(t, err)
		})
	}
}
