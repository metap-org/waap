//go:build integration

package requestdata_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/audit"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/policypg"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/secrets"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/metap/pkg/testkit"
	alerting "github.com/metap-org/waap/m-management/alerting/entities"
	"github.com/metap-org/waap/m-management/requestdata"
	zones "github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// With the real permission service on a real database: a tenant-wide analyst sees an incident's
// address once the resource is granted to the role, and an account's own admin sees it in that
// account without any grant (UC-09).
func TestWhoSeesRequestDataOnARealDatabase(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewPostgres(t)
	registry := metadata.NewMetadataRegistry()
	for _, def := range []metadata.EntityDefinition{
		zones.AccountEntity(), zones.DomainEntity(), zones.ZoneGroupEntity(), zones.ZoneEntity(), alerting.IncidentEntity(),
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

	account, err := crud.Create(ctx, model.Accounts, action.Object{
		model.FieldName: raw(t, "Shop"),
		model.FieldSlug: raw(t, "shop-"+uuid.NewString()[:8]),
	}, admin, nil)
	require.NoError(t, err)
	apex := uuid.NewString()[:8] + ".test"
	domain, err := crud.Create(ctx, model.Domains, action.Object{
		model.FieldApexDomain:         raw(t, apex),
		model.FieldAccountID:          raw(t, account.ID.String()),
		model.FieldClaimKey:           raw(t, account.ID.String()+"/"+apex),
		model.FieldVerificationToken:  raw(t, "tok"),
		model.FieldVerificationMethod: raw(t, model.VerificationMethodDNSTxt),
		model.FieldVerificationStatus: raw(t, model.VerificationUnverified),
	}, admin, nil)
	require.NoError(t, err)
	zone, err := crud.Create(ctx, model.Zones, action.Object{
		model.FieldHostname:       raw(t, "www.shop.test"),
		model.FieldProtectionMode: raw(t, "monitor"),
		model.FieldOriginAddress:  raw(t, "203.0.113.1"),
		model.FieldDomainID:       raw(t, domain.ID.String()),
		model.FieldAccountID:      raw(t, account.ID.String()),
	}, admin, nil)
	require.NoError(t, err)
	_, err = crud.Create(ctx, model.Incidents, action.Object{
		model.FieldTitle:     raw(t, "12 blocks from 203.0.113.7 in 15m"),
		model.FieldZoneID:    raw(t, zone.ID.String()),
		model.FieldAccountID: raw(t, account.ID.String()),
		"severity":           raw(t, "high"),
	}, admin, nil)
	require.NoError(t, err)

	for _, entity := range []string{model.Incidents, model.Zones} {
		_, err := perms.SyncBasicPolicies(ctx, tenant, entity, []permission.RoleActionGrant{{
			Role:    "security_analyst",
			HasRole: true,
			Action:  "read",
		}}, nil)
		require.NoError(t, err)
	}
	b := requestdata.New(crud, crud, perms)
	title := func(rc *permission.RequestContext) string {
		res, err := b.List(ctx, model.Incidents, query.ListInput{Limit: 5}, rc)
		require.NoError(t, err)
		require.Len(t, res.Data, 1)
		var s string
		require.NoError(t, json.Unmarshal(res.Data[0].Data[model.FieldTitle], &s))
		return s
	}
	analyst := &permission.RequestContext{
		TenantID: tenant.String(),
		UserID:   uuid.NewString(),
		Roles:    []string{"security_analyst"},
		HasRoles: true,
	}
	assert.Equal(t, "12 blocks from … in 15m", title(analyst))

	// Nor by asking: a query about a hidden value answers as much as showing it.
	jql := `title ~ "203.0.113.7"`
	for _, ask := range []query.ListInput{{JQL: &jql}, {Sort: ptr(model.FieldTitle)}} {
		_, err = b.List(ctx, model.Incidents, ask, analyst)
		require.ErrorContains(t, err, "forbidden")
		_, err = b.List(ctx, model.Incidents, ask, admin)
		require.NoError(t, err)
	}

	// Saving back the title as it was read keeps the stored one; another hidden title is refused.
	_, err = perms.SyncBasicPolicies(ctx, tenant, model.Incidents, []permission.RoleActionGrant{
		{Role: "security_analyst", HasRole: true, Action: "read"},
		{Role: "security_analyst", HasRole: true, Action: "update"},
	}, nil)
	require.NoError(t, err)
	listed, err := b.List(ctx, model.Incidents, query.ListInput{Limit: 5}, analyst)
	require.NoError(t, err)
	id := listed.Data[0].ID
	version := listed.Data[0].Version
	saved, err := b.Update(ctx, model.Incidents, id, version,
		action.Object{model.FieldTitle: raw(t, "12 blocks from … in 15m")}, analyst, nil)
	require.NoError(t, err)
	_, err = b.Update(ctx, model.Incidents, id, saved.Version,
		action.Object{model.FieldTitle: raw(t, "3 blocks from … in 1m")}, analyst, nil)
	require.Error(t, err)
	stored, err := crud.Get(ctx, model.Incidents, id, admin)
	require.NoError(t, err)
	assert.JSONEq(t, `"12 blocks from 203.0.113.7 in 15m"`,
		string(stored.Record.Data[model.FieldTitle]))

	_, err = perms.SyncBasicPolicies(ctx, tenant, permission.ResourceKey(requestdata.Resource),
		[]permission.RoleActionGrant{{
			Role:    "security_analyst",
			HasRole: true,
			Action:  requestdata.ActionRead,
		}}, nil)
	require.NoError(t, err)
	assert.Equal(
		t,
		"12 blocks from 203.0.113.7 in 15m",
		title(analyst),
		"granted in the role editor",
	)

	accountAdmin := &permission.RequestContext{
		TenantID: tenant.String(),
		UserID:   uuid.NewString(),
		HasRoles: true,
		ScopedRoles: []permission.ScopedRole{{
			Role:      permission.RoleAdmin,
			ScopeType: model.ScopeAccount,
			ScopeID:   account.ID.String(),
		}},
	}
	assert.Equal(t, "12 blocks from 203.0.113.7 in 15m", title(accountAdmin),
		"an account's admin sees its own account's request data")

	// A history entry is judged by the zone of its record.
	viewer := &permission.RequestContext{
		TenantID: tenant.String(),
		UserID:   uuid.NewString(),
		Roles:    []string{"viewer"},
		HasRoles: true,
	}
	for rc, want := range map[*permission.RequestContext]string{
		viewer:       `{"title":{"after":"1 event from … in 1m"}}`,
		accountAdmin: `{"title":{"after":"1 event from 203.0.113.7 in 1m"}}`,
	} {
		page := action.AuditPage{Data: []audit.Row{{
			Diff: json.RawMessage(`{"title":{"after":"1 event from 203.0.113.7 in 1m"}}`),
		}}}
		require.NoError(t, requestdata.HideHistory(b, ctx, model.Incidents, id, rc, &page))
		assert.JSONEq(t, want, string(page.Data[0].Diff))
	}
}

func ptr(s string) *string { return &s }
