//go:build integration

// E2E tests against a real Postgres: reconciles all 5 entities this service owns via the real
// reconciler package, then exercises GuardedZonesBackend's guards and the custom HTTP routes
// through a real CrudService + PermissionService + a real signed JWT, mirroring the rigor
// established for the rest of this migration.
package integration_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/permission/policypg"
	"github.com/metap-org/metap/pkg/secrets"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/metap-org/metap/pkg/web"
	scanentities "github.com/metap-org/waap/m-management/scanning/entities"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/m-management/zones/zonegroup"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testkit.NewPostgres(t)
	return pool
}

// zoneInput names zone.PresetInput where a local called zone hides the package.
type zoneInput = zone.PresetInput

// zoneService is the zone service the way main.go builds it, for tests that call its actions.
func zoneService(state *web.State, plans model.PlanLookup) *zone.Service {
	return zone.NewService(zone.Deps{
		Records: state.Crud,
		Guards: guard.ZoneChecks{
			Records: state.Crud,
			Plans:   plans,
			Locks:   state.Router,
		},
		Editors:  zone.RuleEditors{Permissions: state.Permissions},
		Creators: zone.RuleEditors{Permissions: state.Permissions},
		Sink:     action.NewSink(state.Router),
		Groups: guard.Groups{
			Records:     state.Crud,
			Permissions: state.Permissions,
			Locks:       state.Router,
		},
		Roles: zonegroup.Roles{Router: state.Router},
		Reports: policy.Reports{
			Records: state.Crud,
			Plans:   plans,
		},
		Presets: presets.Applier{
			State:   state,
			Guarded: func(s *web.State) *guard.Backend { return zones.Guarded(s.Crud, plans, s.Router, nil) },
		},
	})
}

// setupRegistry reconciles all 5 of this service's entities against pool, same boot-time order
// main.go uses, and returns the resulting MetadataRegistry.
func setupRegistry(t *testing.T, pool *pgxpool.Pool) *metadata.MetadataRegistry {
	ctx := context.Background()
	registry := metadata.NewMetadataRegistry()
	defs := []metadata.EntityDefinition{
		// A domain belongs to an account (ADR-0057): the account table first.
		entities.AccountEntity(),
		entities.DomainEntity(),
		entities.ZoneGroupEntity(),
		entities.ZoneEntity(),
		entities.DdosPolicyEntity(),
		entities.FirewallRuleEntity(),
		entities.IPAccessListEntity(),
		entities.PolicyVersionEntity(),
		entities.ConfigVersionEntity(),
		entities.ChangeRequestEntity(),
		// A transfer stops the old account's scheduled scans of the zone (ADR-0058).
		scanentities.ScanJobEntity(),
	}
	for _, def := range defs {
		require.NoError(t, registry.Register(def), "register %s", def.Name)
		_, err := reconciler.ReconcileWithScope(
			ctx,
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

func cleanupEntityRows(t *testing.T, pool *pgxpool.Pool, tenantID uuid.UUID) {
	t.Cleanup(func() {
		ctx := context.Background()
		for _, table := range []string{"waf_change_requests", "waf_accounts", "waf_config_versions", "waf_policy_versions", "waf_ip_access_lists", "waf_firewall_rules", "waf_ddos_policies", "waf_zones", "waf_domains"} {
			pool.Exec(ctx, "DELETE FROM "+table)
		}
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

// freshApex returns a random apex domain — waf.domains.apexDomain is globally unique (not
// tenant-scoped, same as the Rust original: the reconciler's unique index is a plain
// `WHERE deleted = false` partial index, no tenant_id in its key), so every test that touches
// it needs its own value rather than a shared literal like "example.com" to stay independent of
// both other tests in the same run and leftover rows from a previous run against this same
// persistent dev database.
func freshApex(t *testing.T) string {
	t.Helper()
	return strings.ReplaceAll(uuid.New().String(), "-", "") + ".test"
}

func jsonMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// A suspended zone is not a dead end: it can be activated again, and the activate guard still
// applies (verified domain, some protection config), so suspending never becomes a way round it.
func TestSuspendedZoneCanBeActivatedAgain(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE data->>'apexDomain' = $1 OR apex_domain = $1",
			apex,
		)
	})

	backend := zones.Guarded(state.Crud, nil, nil, nil)
	zone, err := backend.Create(ctx, "waf.zones", action.Object{
		"hostname": jsonMarshal(
			t,
			"back."+apex,
		),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
	}, rc, nil)
	require.NoError(t, err)
	policy, err := backend.Create(ctx, "waf.ddos_policies", action.Object{
		"zoneId": jsonMarshal(t, zone.ID.String()), "sensitivity": jsonMarshal(t, "medium"),
		"requestRateThreshold": jsonMarshal(t, 100), "burstWindow": jsonMarshal(t, 10),
		"action": jsonMarshal(t, "log"), "priority": jsonMarshal(t, 1),
	}, rc, nil)
	require.NoError(t, err)

	service := zoneService(state, nil)
	sync := func() {
		t.Helper()
		_, err := service.SyncConfigState(ctx, rc, zone.ID)
		require.NoError(t, err)
	}
	version := func() int32 {
		t.Helper()
		got, err := state.Crud.Get(ctx, "waf.zones", zone.ID, rc)
		require.NoError(t, err)
		return got.Record.Version
	}
	status := func() string {
		got, err := state.Crud.Get(ctx, "waf.zones", zone.ID, rc)
		require.NoError(t, err)
		s, _ := got.Record.Data["status"].MarshalJSON()
		return string(s)
	}
	move := func(verb string) error {
		_, err := state.Crud.Transition(ctx, "waf.zones", zone.ID, action.Move{
			Action:          verb,
			ExpectedVersion: version(),
		}, nil, rc, nil)
		return err
	}

	// Ready to activate: the domain is verified and the zone has protection config.
	sync()
	_, err = state.Crud.Update(
		ctx,
		"waf.zones",
		zone.ID,
		version(),
		action.Object{"verificationStatus": jsonMarshal(t, "verified")},
		rc,
		nil,
	)
	require.NoError(t, err)
	require.NoError(t, move("activate"))
	require.NoError(t, move("suspend"))
	assert.Equal(t, `"suspended"`, status())

	// Suspended, then activated again.
	require.NoError(t, move("activate"), "a suspended zone must be able to come back")
	assert.Equal(t, `"active"`, status())

	// The guard still applies from suspended: with no protection config left, activating is refused.
	require.NoError(t, move("suspend"))
	_, err = backend.Delete(ctx, "waf.ddos_policies", policy.ID, policy.Version, rc, nil)
	require.NoError(t, err)
	sync()
	err = move("activate")
	require.Error(t, err, "a suspended zone with no config must not activate")
	assert.Equal(t, `"suspended"`, status())
}

func jsonString0(raw json.RawMessage) string { var s string; _ = json.Unmarshal(raw, &s); return s }

func jsonNum(t *testing.T, v any) float64 {
	t.Helper()
	switch x := v.(type) {
	case json.RawMessage:
		var f float64
		require.NoError(t, json.Unmarshal(x, &f))
		return f
	case float64:
		return x
	case int:
		return float64(x)
	}
	t.Fatalf("not a number: %T", v)
	return 0
}

// Concurrent creates cannot overshoot the plan: the count and the create happen under one lock per
// quota scope (audit 08 #5), so exactly the allowed number get through.
func TestConcurrentCreatesDoNotOvershootThePlan(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE data->>'apexDomain' = $1 OR apex_domain = $1",
			apex,
		)
	})
	const allowed, attempts = 2, 8
	client := planLookupFunc(func(context.Context, uuid.UUID) (model.PlanResolution, error) {
		return model.PlanResolution{
			Enforced: true,
			Plan: model.Plan{
				Name:            "Small",
				MaxZones:        allowed,
				MaxRulesPerZone: 1,
			},
		}, nil
	})
	backend := zones.Guarded(state.Crud, client, nil, nil)

	var wg sync.WaitGroup
	var created atomic.Int32
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := backend.Create(
				ctx,
				"waf.zones",
				action.Object{
					"hostname": jsonMarshal(t, fmt.Sprintf("c%d.%s", i, apex)),
					"originAddress": jsonMarshal(
						t,
						"1.2.3.4",
					),
					"protectionMode": jsonMarshal(t, "monitor"),
				},
				rc,
				nil,
			)
			if err == nil {
				created.Add(1)
			}
		}(i)
	}
	wg.Wait()
	assert.EqualValues(t, allowed, created.Load(), "only the plan's allowance gets through")
}

// With the database lock the count-then-create also holds across callers that already hold a connection,
// as a preset's step does: units that wait for the lock and plain creates that need one connection
// to make progress must not starve a small pool. Eight callers share a pool of three; the old
// in-process lock left the plain creates without a connection while the units waited for the mutex
// one of them held, and the test hung.
func TestPlanLimitLockDoesNotStarveASmallPool(t *testing.T) {
	t.Setenv(
		"METAP_TEST_POOL_MAX",
		"4",
	) // the reconcile in setupRegistry needs 2; three callers share what is left
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE data->>'apexDomain' = $1 OR apex_domain = $1",
			apex,
		)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	const allowed = 3
	plans := planLookupFunc(func(context.Context, uuid.UUID) (model.PlanResolution, error) {
		return model.PlanResolution{
			Enforced: true,
			Plan: model.Plan{
				Name:            "Small",
				MaxZones:        allowed,
				MaxRulesPerZone: 100,
			},
		}, nil
	})
	backend := zones.Guarded(state.Crud, plans, state.Router, nil)
	newZone := func(ctx context.Context, name string) error {
		_, err := backend.Create(
			ctx,
			"waf.zones",
			action.Object{
				"hostname": jsonMarshal(t, name+"."+apex),
				"originAddress": jsonMarshal(
					t,
					"1.2.3.4",
				),
				"protectionMode": jsonMarshal(t, "monitor"),
			},
			rc,
			nil,
		)
		return err
	}

	var wg sync.WaitGroup
	var created atomic.Int32
	// Some callers create inside a unit of work (they hold their connection while they wait for the lock)...
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			uctx, unit, err := state.Router.BeginUnit(ctx, tenantID)
			if err != nil {
				return
			}
			if err := newZone(uctx, fmt.Sprintf("u%d", i)); err != nil {
				unit.Rollback(ctx)
				return
			}
			if unit.Commit(ctx) == nil {
				created.Add(1)
			}
		}(i)
	}
	// ...and others plainly, which need a connection to make progress.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if newZone(ctx, fmt.Sprintf("p%d", i)) == nil {
				created.Add(1)
			}
		}(i)
	}
	wg.Wait()
	require.NoError(
		t,
		ctx.Err(),
		"the callers finished instead of waiting for each other's connections",
	)
	assert.EqualValues(t, allowed, created.Load(), "and the limit still holds")
}

func second(_ action.Record, err error) error { return err }

type planLookupFunc func(context.Context, uuid.UUID) (model.PlanResolution, error)

// Resolve makes the func a billing.PlanLookup.
func (f planLookupFunc) Resolve(
	ctx context.Context,
	account uuid.UUID,
) (model.PlanResolution, error) {
	return f(ctx, account)
}

// A preset is applied as one unit: when its second rule is refused by the plan, the zone has
// neither that rule nor the DDoS policy and the first rule the same call already created, and no
// version was recorded (the earlier code left the partial preset behind).
func TestApplyPresetThatHitsAPlanLimitLeavesNothingBehind(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE data->>'apexDomain' = $1 OR apex_domain = $1",
			apex,
		)
	})

	zone, err := zones.Guarded(state.Crud, nil, nil, nil).
		Create(ctx, "waf.zones", action.Object{"hostname": jsonMarshal(t, "a."+apex), "originAddress": jsonMarshal(t, "1.2.3.4"), "protectionMode": jsonMarshal(t, "monitor")}, rc, nil)
	require.NoError(t, err)

	// One rule per zone: the "api" preset wants two.
	oneRule := planLookupFunc(func(context.Context, uuid.UUID) (model.PlanResolution, error) {
		return model.PlanResolution{
			Enforced: true,
			Plan: model.Plan{
				Name:            "Tiny",
				MaxZones:        model.Unlimited,
				MaxRulesPerZone: 1,
			},
		}, nil
	})
	service := zoneService(state, oneRule)

	count := func(entity string) int {
		res, err := state.Crud.List(ctx, entity, query.ListInput{
			Limit:   50,
			Filters: [][2]string{{"zoneId", zone.ID.String()}},
		}, rc)
		require.NoError(t, err)
		return len(res.Data)
	}
	rulesBefore, policiesBefore := count("waf.firewall_rules"), count("waf.ddos_policies")

	_, err = service.ApplyPreset(ctx, rc, zone.ID, zoneInput{Preset: "api"})
	se, ok := action.AsError(err)
	require.True(t, ok, "got %v", err)
	assert.Equal(
		t,
		"plan_limit_reached",
		se.Code,
		"the plan's refusal reaches the caller with its own code",
	)

	assert.Equal(
		t,
		rulesBefore,
		count("waf.firewall_rules"),
		"the rule created before the refusal is gone",
	)
	assert.Equal(t, policiesBefore, count("waf.ddos_policies"), "so is the DDoS policy")
}
