//go:build integration

// Lookups that rest on a list filter. Each of these once returned every record of the tenant,
// because the filter's field was not declared in the list view and was silently dropped.
package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/domain"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// txtResolver answers the ownership lookup of one domain with its token.
func txtResolver(t *testing.T, name, token string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answers := []map[string]string{}
		if strings.TrimSuffix(r.URL.Query().Get("name"), ".") == name {
			answers = append(answers, map[string]string{"data": `"` + token + `"`})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Answer": answers})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Proving one domain verifies the zones under it, and no other zone of the tenant.
func TestVerifyingADomainLeavesOtherDomainsZonesUnverified(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	state, _ := newTestState(t, pool, registry)
	api := zones.Guarded(state.Crud, nil, state.Router, nil)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	zone := func(host string) action.Record {
		r, err := api.Create(ctx, model.Zones, action.Object{
			"hostname": jsonMarshal(t, host),
			"originAddress": jsonMarshal(
				t,
				"203.0.114.10",
			),
			"protectionMode": jsonMarshal(t, "monitor"),
		}, rc, nil)
		require.NoError(t, err)
		return r
	}
	mine, notMine := freshApex(t), freshApex(t)
	under, other := zone("a."+mine), zone("a."+notMine)

	owned, err := state.Crud.Get(
		ctx,
		model.Domains,
		uuid.MustParse(text(under, model.FieldDomainID)),
		rc,
	)
	require.NoError(t, err)
	cfg := zones.Config{
		DoHURL: txtResolver(
			t,
			"_waf-verify."+mine,
			text(owned.Record, model.FieldVerificationToken),
		),
	}
	verifier := domain.NewService(domain.Deps{
		Records: state.Crud,
		Guards:  guard.DomainChecks{Records: state.Crud},
		Net:     cfg,
		Sink:    action.NewSink(state.Router),
	})
	_, err = verifier.Verify(ctx, rc, owned.Record.ID, domain.VerifyInput{})
	require.NoError(t, err)

	status := func(id uuid.UUID) string {
		got, err := state.Crud.Get(ctx, model.Zones, id, rc)
		require.NoError(t, err)
		return text(got.Record, model.FieldVerificationStatus)
	}
	assert.Equal(
		t,
		model.VerificationVerified,
		status(under.ID),
		"the zone under the proved domain",
	)
	assert.NotEqual(
		t,
		model.VerificationVerified,
		status(other.ID),
		"a zone under a domain nobody proved",
	)
}

// A zone with no account named goes to the tenant's default account, not to whichever account
// happens to be listed first.
func TestANewZoneGoesToTheDefaultAccount(t *testing.T) {
	f := newOwnershipFixture(t)
	other, err := f.create(
		model.Accounts,
		map[string]any{model.FieldName: "Client A", model.FieldSlug: "client-a"},
	)
	require.NoError(t, err)
	zone, err := f.create(model.Zones, zoneData("a."+freshApex(t), nil))
	require.NoError(t, err)
	assert.NotEqual(t, other.ID.String(), text(zone, model.FieldAccountID))

	account, err := f.direct.Get(
		context.Background(),
		model.Accounts,
		uuid.MustParse(text(zone, model.FieldAccountID)),
		f.rc,
	)
	require.NoError(t, err)
	assert.Equal(t, "default", text(account.Record, model.FieldSlug))

	// And an account with no zone running can be closed, whatever runs in the others.
	got, err := f.direct.Get(context.Background(), model.Zones, zone.ID, f.rc)
	require.NoError(t, err)
	_, err = f.direct.Update(
		context.Background(),
		model.Zones,
		zone.ID,
		got.Record.Version,
		action.Object{
			"hasConfig":          jsonMarshal(t, true),
			"verificationStatus": jsonMarshal(t, "verified"),
		},
		f.rc,
		nil,
	)
	require.NoError(t, err)
	got, err = f.direct.Get(context.Background(), model.Zones, zone.ID, f.rc)
	require.NoError(t, err)
	_, err = f.api.Transition(
		context.Background(),
		model.Zones,
		zone.ID,
		action.Move{
			Action:          model.ZoneActivate,
			ExpectedVersion: got.Record.Version,
		},
		nil,
		f.rc,
		nil,
	)
	require.NoError(t, err)
	_, err = f.api.Transition(
		context.Background(),
		model.Accounts,
		other.ID,
		action.Move{
			Action:          "close",
			ExpectedVersion: other.Version,
		},
		nil,
		f.rc,
		nil,
	)
	assert.NoError(t, err, "no zone of this account is running")
}

type ownershipFixture struct {
	t   *testing.T
	api action.Backend
	rc  *permission.RequestContext
	// direct is the unguarded service, the path verifyDns itself writes through.
	direct action.Backend
	create func(entity string, data map[string]any) (action.Record, error)
	update func(r action.Record, entity string, data map[string]any) (action.Record, error)
}

func newOwnershipFixture(t *testing.T) ownershipFixture {
	t.Helper()
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	state, _ := newTestState(t, pool, registry)
	api := zones.Guarded(state.Crud, nil, state.Router, nil)
	rc := adminContext(tenantID, userID)
	object := func(data map[string]any) action.Object {
		out := action.Object{}
		for k, v := range data {
			out[k] = jsonMarshal(t, v) // a json.RawMessage or nil goes through as read
		}
		return out
	}
	return ownershipFixture{
		t:      t,
		api:    api,
		rc:     rc,
		direct: state.Crud,
		create: func(entity string, data map[string]any) (action.Record, error) {
			return api.Create(context.Background(), entity, object(data), rc, nil)
		},
		update: func(r action.Record, entity string, data map[string]any) (action.Record, error) {
			return api.Update(context.Background(), entity, r.ID, r.Version, object(data), rc, nil)
		},
	}
}

func zoneData(hostname string, extra map[string]any) map[string]any {
	data := map[string]any{
		model.FieldHostname: hostname, "originAddress": "203.0.114.10", "protectionMode": "monitor",
	}
	for k, v := range extra {
		data[k] = v
	}
	return data
}

func text(r action.Record, field string) string { return jsonString0(r.Data[field]) }
