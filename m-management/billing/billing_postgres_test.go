//go:build integration

// Against a real Postgres: which plan the billing domain resolves for an account. Plans and subscriptions are the operator's rows; the asking account is a scoped admin.
package billing_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/permission/policypg"
	"github.com/metap-org/metap/pkg/secrets"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/metap-org/metap/pkg/web"

	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/billing/entities"
	"github.com/metap-org/waap/model"
)

// singleTenant is the one tenant waap runs under; billing reads its rows as that tenant.
var singleTenant = uuid.MustParse(model.SingleTenantID)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testkit.NewPostgres(t)
	return pool
}

func seedAdmin(t *testing.T, pool *pgxpool.Pool, tenantID, userID uuid.UUID) {
	ctx := context.Background()
	_, err := pool.Exec(
		ctx,
		"INSERT INTO meta_user_roles (user_id, role) VALUES ($1, 'admin')",
		userID,
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		pool.Exec(context.Background(), "DELETE FROM meta_user_roles")
	})
}

func genRSAKeyPair(t *testing.T) (privatePEM string, publicKey *rsa.PublicKey) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privBytes := x509.MarshalPKCS1PrivateKey(key)
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: privBytes,
	})
	return string(privPEM), &key.PublicKey
}

func newTestState(
	t *testing.T,
	pool *pgxpool.Pool,
	registry *metadata.MetadataRegistry,
) (*web.State, string) {
	router := tenancy.NewSingleDatabaseRouter(pool, secrets.EnvStore{})
	permissions := permission.NewPermissionService(policypg.NewPostgresPolicyStore(router))
	var mdPtr atomic.Pointer[metadata.MetadataRegistry]
	mdPtr.Store(registry)
	privPEM, pubKey := genRSAKeyPair(t)
	state := web.NewState(pool, registry, &mdPtr, permissions, privPEM, pubKey, router)
	return state, privPEM
}

func adminContext(tenantID, userID uuid.UUID) *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: tenantID.String(),
		UserID:   userID.String(),
		Roles:    []string{"admin"},
		HasRoles: true,
	}
}

func obj(t *testing.T, kv map[string]any) action.Object {
	out := action.Object{}
	for k, v := range kv {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		out[k] = b
	}
	return out
}

// accountAdminContext is an admin whose role is held inside one account only: not an operator.
func accountAdminContext(tenantID, userID, account uuid.UUID) *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: tenantID.String(),
		UserID:   userID.String(),
		ScopedRoles: []permission.ScopedRole{
			{Role: "admin", ScopeType: "account", ScopeID: account.String()},
		},
	}
}

func cleanBilling(t *testing.T, pool *pgxpool.Pool, tenant uuid.UUID) {
	t.Cleanup(func() {
		for _, table := range []string{"waf_plan_change_requests", "waf_subscriptions", "waf_plans"} {
			pool.Exec(context.Background(), "DELETE FROM "+table)
		}
	})
}

func setupRegistryAll(t *testing.T, pool *pgxpool.Pool) *metadata.MetadataRegistry {
	registry := metadata.NewMetadataRegistry()
	for _, def := range []metadata.EntityDefinition{entities.PlanEntity(), entities.SubscriptionEntity(), entities.PlanChangeRequestEntity()} {
		require.NoError(t, registry.Register(def))
		_, err := reconciler.ReconcileWithScope(
			context.Background(),
			pool,
			uuid.Nil,
			def,
			nil,
			reconciler.ScopeAllTenants,
		)
		require.NoError(t, err, "reconcile %s", def.Name)
	}
	return registry
}

func idOf(o action.Object) uuid.UUID {
	var s string
	_ = json.Unmarshal(o["id"], &s)
	id, _ := uuid.Parse(s)
	return id
}

// Two requests at once for one account cannot both wait, and two deciders at once cannot both
// win (audit 08 #4): the database lets one waiting request per account in.
func TestConcurrentPlanRequestsAndDecisionsLetOneThrough(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistryAll(t, pool)
	tenant, account, userID := singleTenant, uuid.New(), uuid.New()
	seedAdmin(t, pool, tenant, userID)
	cleanBilling(t, pool, tenant)
	state, _ := newTestState(t, pool, registry)
	ctx := context.Background()
	opRC, acctRC := adminContext(tenant, userID), accountAdminContext(tenant, userID, account)
	src := &billing.PlanSource{
		Enforce: true,
		Backend: state.Crud,
	}
	acct := account.String()
	mk := func(name string, zones int, def bool) action.Record {
		r, err := state.Crud.Create(
			ctx,
			"waf.plans",
			obj(
				t,
				map[string]any{
					"name":            name,
					"maxZones":        zones,
					"maxRulesPerZone": zones * 5,
					"isDefault":       def,
					"enabled":         true,
				},
			),
			opRC,
			nil,
		)
		require.NoError(t, err)
		return r
	}
	small, big := mk("Small", 1, true), mk("Big", 10, false)

	const n = 6
	var wg sync.WaitGroup
	var asked atomic.Int32
	var requestID atomic.Value
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, err := src.RequestPlanChange(
				ctx,
				acctRC,
				acct,
				big.ID.String(),
				"",
			); err == nil {
				asked.Add(1)
				requestID.Store(idOf(got))
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, asked.Load(), "only one request waits per account")

	var decided atomic.Int32
	var approved atomic.Bool // which decision won the race: it is not the same on every run
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(approve bool) {
			defer wg.Done()
			if _, err := src.DecidePlanChange(
				ctx,
				opRC,
				requestID.Load().(uuid.UUID),
				approve,
				"",
				time.Now(),
			); err == nil {
				decided.Add(1)
				approved.Store(approve)
			}
		}(i%2 == 0)
	}
	wg.Wait()
	assert.EqualValues(t, 1, decided.Load(), "only one decision is taken")

	// Decided: the account can ask again, for a plan other than the one it is on now (asking for the
	// plan it already has is refused, which is what happens when the approval won the race).
	other := big
	if approved.Load() {
		other = small
	}
	_, err := src.RequestPlanChange(ctx, acctRC, acct, other.ID.String(), "")
	assert.NoError(t, err)
}
