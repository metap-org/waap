//go:build integration

package analytics_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/policypg"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/secrets"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/metap-org/waap/m-management/zoneaccount"
	zones "github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With the real permission service: a role held inside an account reads the events of that account's
// zones and no others, however the role was granted the read.
func TestAnAccountRoleReadsTheEventsOfItsZones(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewPostgres(t)
	registry := metadata.NewMetadataRegistry()
	for _, def := range []metadata.EntityDefinition{
		zones.AccountEntity(), zones.DomainEntity(), zones.ZoneGroupEntity(), zones.ZoneEntity(),
	} {
		require.NoError(t, registry.Register(def))
		_, err := reconciler.ReconcileWithScope(ctx, pool, uuid.Nil, def, nil,
			reconciler.ScopeAllTenants)
		require.NoError(t, err, def.Name)
	}
	router := tenancy.NewSingleDatabaseRouter(pool, secrets.EnvStore{})
	perms := permission.NewPermissionService(policypg.NewPostgresPolicyStore(router))
	var md atomic.Pointer[metadata.MetadataRegistry]
	md.Store(registry)
	crud := action.NewService(router, &md, perms)
	tenant := uuid.MustParse(model.SingleTenantID)
	admin := &permission.RequestContext{
		TenantID: tenant.String(),
		UserID:   uuid.NewString(),
		Roles:    []string{permission.RoleAdmin},
		HasRoles: true,
	}
	raw := func(v string) json.RawMessage {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return b
	}
	account := func() string {
		a, err := crud.Create(ctx, model.Accounts, action.Object{
			model.FieldName: raw("A"),
			model.FieldSlug: raw("a-" + uuid.NewString()[:8]),
		}, admin, nil)
		require.NoError(t, err)
		return a.ID.String()
	}
	zone := func(account string) string {
		apex := uuid.NewString()[:8] + ".test"
		d, err := crud.Create(ctx, model.Domains, action.Object{
			model.FieldApexDomain:         raw(apex),
			model.FieldAccountID:          raw(account),
			model.FieldClaimKey:           raw(account + "/" + apex),
			model.FieldVerificationToken:  raw("tok"),
			model.FieldVerificationMethod: raw(model.VerificationMethodDNSTxt),
			model.FieldVerificationStatus: raw(model.VerificationUnverified),
		}, admin, nil)
		require.NoError(t, err)
		z, err := crud.Create(ctx, model.Zones, action.Object{
			model.FieldHostname:       raw("www." + apex),
			model.FieldProtectionMode: raw("monitor"),
			model.FieldOriginAddress:  raw("203.0.113.1"),
			model.FieldDomainID:       raw(d.ID.String()),
			model.FieldAccountID:      raw(account),
		}, admin, nil)
		require.NoError(t, err)
		return z.ID.String()
	}
	mine, other, empty := account(), account(), account()
	z1, z2 := zone(mine), zone(mine)
	theirs := zone(other)

	grant := func(resource, role string) {
		_, err := perms.SyncBasicPolicies(ctx, tenant, resource, []permission.RoleActionGrant{{
			Role:    role,
			HasRole: true,
			Action:  "read",
		}}, nil)
		require.NoError(t, err)
	}
	grant(model.SecurityEvents, "analyst")
	grant(permission.ResourceKey(analytics.EventsResource), "watcher")

	srv, reqs, _ := fakeAnalyticsAPI(t)
	key, signer := newSigner(t)
	events, err := analytics.NewBackend(analytics.NewClient(srv.URL), signer, perms)
	require.NoError(t, err)
	backend := zoneaccount.NewByZone(events, crud)
	read := func(held ...permission.ScopedRole) (any, error) {
		rc := &permission.RequestContext{
			TenantID:    tenant.String(),
			UserID:      uuid.NewString(),
			HasRoles:    true,
			ScopedRoles: held,
		}
		_, err := backend.List(ctx, model.SecurityEvents, query.ListInput{Limit: 10}, rc)
		if err != nil {
			return nil, err
		}
		claims := readClaims(t, (*reqs)[len(*reqs)-1].Header.Get("Authorization"), key)
		require.Equal(t, analytics.ZoneAccessLimited, claims[analytics.ClaimZoneAccess])
		return claims[analytics.ClaimZones], nil
	}
	in := func(role, account string) permission.ScopedRole {
		return permission.ScopedRole{
			Role:      role,
			ScopeType: model.ScopeAccount,
			ScopeID:   account,
		}
	}

	for _, role := range []string{"analyst", "watcher", permission.RoleAdmin} {
		got, err := read(in(role, mine))
		require.NoError(t, err, role)
		assert.ElementsMatch(t, []any{z1, z2}, got, role)
	}
	got, err := read(in("analyst", mine), permission.ScopedRole{
		Role:      "analyst",
		ScopeType: model.ScopeZone,
		ScopeID:   theirs,
	})
	require.NoError(t, err)
	assert.ElementsMatch(t, []any{z1, z2, theirs}, got, "a role on one more zone adds that zone")

	got, err = read(in("analyst", empty))
	require.NoError(t, err)
	assert.Equal(t, []any{uuid.Nil.String()}, got, "an account with no zone has no events")

	// A zone that came from another account is read from then on: what came before is the other's.
	moved := zone(mine)
	got1, err := crud.Get(ctx, model.Zones, uuid.MustParse(moved), admin)
	require.NoError(t, err)
	_, err = crud.Update(ctx, model.Zones, got1.Record.ID, got1.Record.Version, action.Object{
		model.FieldTransferredAt: raw("2026-12-20T00:00:00.000Z"),
	}, admin, nil)
	require.NoError(t, err)
	since := model.ZoneSince(moved, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	got, err = read(in("analyst", mine))
	require.NoError(t, err)
	assert.ElementsMatch(t, []any{z1, z2, since}, got)
	got, err = read(permission.ScopedRole{
		Role:      "analyst",
		ScopeType: model.ScopeZone,
		ScopeID:   moved,
	})
	require.NoError(t, err)
	assert.Equal(t, []any{since}, got, "through a role on the zone too")

	_, err = read(in("nobody", mine))
	refused, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, 403, refused.Status)
}
