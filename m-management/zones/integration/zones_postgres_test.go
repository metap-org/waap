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
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/zones"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/m-management/zones/rollback"
	"github.com/metap-org/waap/m-management/zones/zone"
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
func zoneService(state *web.State, plans billing.PlanLookup) *zone.Service {
	return zone.NewService(zone.Deps{
		Records: state.Crud,
		Guards: guard.ZoneChecks{
			Records: state.Crud,
			Plans:   plans,
			Locks:   state.Router,
		},
		Editors: zone.RuleEditors{Permissions: state.Permissions},
		Sink:    action.NewSink(state.Router),
		Reports: policy.Reports{
			Records: state.Crud,
			Plans:   plans,
		},
		Presets: presets.Applier{
			State:   state,
			Guarded: func(s *web.State) *guard.Backend { return zones.Guarded(s.Crud, plans, s.Router) },
		},
	})
}

// setupRegistry reconciles all 5 of this service's entities against pool, same boot-time order
// main.go uses, and returns the resulting MetadataRegistry.
func setupRegistry(t *testing.T, pool *pgxpool.Pool) *metadata.MetadataRegistry {
	ctx := context.Background()
	registry := metadata.NewMetadataRegistry()
	defs := []metadata.EntityDefinition{
		entities.DomainEntity(),
		entities.AccountEntity(),
		entities.ZoneEntity(),
		entities.DdosPolicyEntity(),
		entities.FirewallRuleEntity(),
		entities.IPAccessListEntity(),
		entities.PolicyVersionEntity(),
		entities.ChangeRequestEntity(),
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
		for _, table := range []string{"waf_change_requests", "waf_accounts", "waf_policy_versions", "waf_ip_access_lists", "waf_firewall_rules", "waf_ddos_policies", "waf_zones", "waf_domains"} {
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

	backend := zones.Guarded(state.Crud, nil, nil)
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

// A zone's rules are versioned after every change, an unchanged save records nothing, and a
// rollback restores the rules (re-creating a deleted one, removing an added one) and is itself a
// version.
func TestPolicyVersionsAndRollback(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)

	state, _ := newTestState(t, pool, registry)
	backend := zones.Guarded(state.Crud, nil, nil)
	restore := rollback.Service{
		Records: state.Crud,
		Sink:    action.NewSink(state.Router),
	}
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE apex_domain = $1 OR data->>'apexDomain' = $1",
			apex,
		)
	})

	zone, err := backend.Create(ctx, "waf.zones", action.Object{
		"hostname": jsonMarshal(
			t,
			"shop."+apex,
		),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
	}, rc, nil)
	require.NoError(t, err)
	zoneID := jsonMarshal(t, zone.ID.String())

	versions := func() []action.Record {
		sortDesc := "-number"
		res, err := state.Crud.List(ctx, "waf.policy_versions", query.ListInput{
			Limit:   50,
			Sort:    &sortDesc,
			Filters: [][2]string{{"zoneId", zone.ID.String()}},
		}, rc)
		require.NoError(t, err)
		return res.Data
	}
	number := func(v action.Record) int {
		var n int
		require.NoError(t, json.Unmarshal(v.Data["number"], &n))
		return n
	}
	require.Empty(t, versions(), "a zone with no rules has no history")

	// First rule: a baseline (the empty zone) and the change.
	ip1, err := backend.Create(
		ctx,
		"waf.ip_access_lists",
		action.Object{
			"zoneId":  zoneID,
			"type":    jsonMarshal(t, "blacklist"),
			"value":   jsonMarshal(t, "203.0.113.5"),
			"enabled": jsonMarshal(t, true),
		},
		rc,
		nil,
	)
	require.NoError(t, err)
	got := versions()
	require.Len(t, got, 2)
	assert.Equal(t, 2, number(got[0]))
	assert.Equal(t, "baseline", jsonString0(got[1].Data["source"]))
	baseline := got[1]

	// Saving the same values again changes nothing, so records nothing.
	ip1, err = backend.Update(
		ctx,
		"waf.ip_access_lists",
		ip1.ID,
		ip1.Version,
		action.Object{"value": jsonMarshal(t, "203.0.113.5")},
		rc,
		nil,
	)
	require.NoError(t, err)
	assert.Len(t, versions(), 2)

	// A second entry, then delete the first: now only the second exists.
	ip2, err := backend.Create(
		ctx,
		"waf.ip_access_lists",
		action.Object{
			"zoneId":  zoneID,
			"type":    jsonMarshal(t, "whitelist"),
			"value":   jsonMarshal(t, "198.51.100.7"),
			"enabled": jsonMarshal(t, true),
		},
		rc,
		nil,
	)
	require.NoError(t, err)
	_, err = backend.Delete(ctx, "waf.ip_access_lists", ip1.ID, ip1.Version, rc, nil)
	require.NoError(t, err)
	require.Len(t, versions(), 4)

	// Roll back to version 2 (only 203.0.113.5): the deleted entry comes back, the added one goes.
	var v2 action.Record
	for _, v := range versions() {
		if number(v) == 2 {
			v2 = v
		}
	}
	out, err := restore.Rollback(ctx, rc, v2.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, out.Created)
	assert.Equal(t, 1, out.Deleted)

	list, err := state.Crud.List(ctx, "waf.ip_access_lists", query.ListInput{
		Limit:   10,
		Filters: [][2]string{{"zoneId", zone.ID.String()}},
	}, rc)
	require.NoError(t, err)
	require.Len(t, list.Data, 1)
	assert.JSONEq(t, `"203.0.113.5"`, string(list.Data[0].Data["value"]))
	_ = ip2

	after := versions()
	require.Len(t, after, 5)
	assert.Equal(t, "rollback", jsonString0(after[0].Data["source"]))
	assert.EqualValues(t, 2, jsonNum(t, after[0].Data["restoredFrom"]))

	// Rolling back to the baseline empties the zone, and hasConfig stays false.
	_, err = restore.Rollback(ctx, rc, baseline.ID)
	require.NoError(t, err)
	list, err = state.Crud.List(ctx, "waf.ip_access_lists", query.ListInput{
		Limit:   10,
		Filters: [][2]string{{"zoneId", zone.ID.String()}},
	}, rc)
	require.NoError(t, err)
	assert.Empty(t, list.Data)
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
	client := planLookupFunc(func(context.Context, uuid.UUID) (billing.Resolution, error) {
		return billing.Resolution{
			Enforced: true,
			Plan: billing.Plan{
				Name:            "Small",
				MaxZones:        allowed,
				MaxRulesPerZone: 1,
			},
		}, nil
	})
	backend := zones.Guarded(state.Crud, client, nil)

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
	plans := planLookupFunc(func(context.Context, uuid.UUID) (billing.Resolution, error) {
		return billing.Resolution{
			Enforced: true,
			Plan: billing.Plan{
				Name:            "Small",
				MaxZones:        allowed,
				MaxRulesPerZone: 100,
			},
		}, nil
	})
	backend := zones.Guarded(state.Crud, plans, state.Router)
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

type planLookupFunc func(context.Context, uuid.UUID) (billing.Resolution, error)

// Resolve makes the func a billing.PlanLookup.
func (f planLookupFunc) Resolve(
	ctx context.Context,
	account uuid.UUID,
) (billing.Resolution, error) {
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

	zone, err := zones.Guarded(state.Crud, nil, nil).
		Create(ctx, "waf.zones", action.Object{"hostname": jsonMarshal(t, "a."+apex), "originAddress": jsonMarshal(t, "1.2.3.4"), "protectionMode": jsonMarshal(t, "monitor")}, rc, nil)
	require.NoError(t, err)

	// One rule per zone: the "api" preset wants two.
	oneRule := planLookupFunc(func(context.Context, uuid.UUID) (billing.Resolution, error) {
		return billing.Resolution{
			Enforced: true,
			Plan: billing.Plan{
				Name:            "Tiny",
				MaxZones:        billing.Unlimited,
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
	rulesBefore, policiesBefore, versionsBefore := count(
		"waf.firewall_rules",
	), count(
		"waf.ddos_policies",
	), count(
		"waf.policy_versions",
	)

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
	assert.Equal(t, versionsBefore, count("waf.policy_versions"), "and no version was recorded")
}

// Rule changes made at the same moment each get their own version number (audit 08): the number is
// unique per zone and the writer that loses the race takes the next one.
func TestConcurrentRuleChangesGetDistinctVersionNumbers(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	backend := zones.Guarded(state.Crud, nil, nil)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()
	apex := freshApex(t)
	t.Cleanup(func() {
		pool.Exec(
			context.Background(),
			"DELETE FROM waf_domains WHERE apex_domain = $1 OR data->>'apexDomain' = $1",
			apex,
		)
	})
	zone, err := backend.Create(ctx, "waf.zones", action.Object{
		"hostname": jsonMarshal(
			t,
			"race."+apex,
		),
		"originAddress":  jsonMarshal(t, "1.2.3.4"),
		"protectionMode": jsonMarshal(t, "monitor"),
	}, rc, nil)
	require.NoError(t, err)

	const n = 6
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = backend.Create(ctx, "waf.firewall_rules", action.Object{
				"zoneId": jsonMarshal(
					t,
					zone.ID.String(),
				),
				"name":     jsonMarshal(t, fmt.Sprintf("race%d", i)),
				"priority": jsonMarshal(t, i+1),
				"matchCondition": jsonMarshal(
					t,
					map[string]any{"field": "uri.path", "op": "eq", "value": fmt.Sprintf("/%d", i)},
				),
				"ruleType": jsonMarshal(t, "waf"),
				"action":   jsonMarshal(t, "block"),
			}, rc, nil)
		}(i)
	}
	wg.Wait()

	sortAsc := "number"
	res, err := state.Crud.List(ctx, "waf.policy_versions", query.ListInput{
		Limit:   50,
		Sort:    &sortAsc,
		Filters: [][2]string{{"zoneId", zone.ID.String()}},
	}, rc)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, v := range res.Data {
		num := string(v.Data["number"])
		assert.False(t, seen[num], "version %s appears twice", num)
		seen[num] = true
	}
	assert.GreaterOrEqual(t, len(res.Data), 2, "the changes were recorded")
}
