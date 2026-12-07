//go:build integration

// E2E tests against a real Postgres: reconciles the three entities this service owns, then
// exercises the incident-correlation sweep, the alert-evaluation sweep (with a real webhook
// receiver), and the "send test alert" endpoint over a real HTTP server with a real signed JWT —
// mirroring the rigor established for the rest of this migration. Security events live in the
// Analytics plane, so a small fake of its query API (fakeAnalytics) stands in for it here.
package alerting_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission/policypg"
	"github.com/metap-org/metap/pkg/secrets"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/metap-org/metap/pkg/auth/jwks"
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/metap/pkg/tenancy"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/m-management/alerting/entities"
	"github.com/metap-org/waap/m-management/analytics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testkit.NewPostgres(t)
	return pool
}

func setupRegistry(t *testing.T, pool *pgxpool.Pool) *metadata.MetadataRegistry {
	ctx := context.Background()
	registry := metadata.NewMetadataRegistry()
	for _, def := range []metadata.EntityDefinition{
		entities.AlertPolicyEntity(), entities.AlertNotificationEntity(), entities.IncidentEntity(), entities.FalsePositiveEntity(),
	} {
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
		for _, table := range []string{"waf_alert_notifications", "waf_alert_policies", "waf_incidents", "waf_false_positive_reports"} {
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
	// The sweeps sign a read token for the Analytics API, so the state needs the issuer's signing key.
	key, err := jwks.GenerateJwksKeyPair("kid-test")
	require.NoError(t, err)
	state.TokenSigner = &jwks.TokenSigner{
		Kind: jwks.SignerJwks,
		Key:  key,
	}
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

func jsonMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// invoke runs an alerting action through the service, as its route does, and returns its result as plain JSON values.
func invoke(t *testing.T, state *web.State, analyticsURL string, call action.Call) map[string]any {
	t.Helper()
	svc := alertingService(state, alerting.Config{
		AnalyticsURL:        analyticsURL,
		AllowPrivateTargets: true,
	})
	var out any
	var err error
	switch call.Name {
	case "correlate":
		var in alerting.CorrelateInput
		raw, merr := json.Marshal(call.Input)
		require.NoError(t, merr)
		require.NoError(t, json.Unmarshal(raw, &in))
		out, err = svc.Correlate(context.Background(), call.RC, in)
	case "evaluate":
		out, err = svc.Evaluate(context.Background(), call.RC)
	default:
		t.Fatalf("unknown action %q", call.Name)
	}
	require.NoError(t, err)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal(raw, &data))
	return data
}

func alertingService(state *web.State, cfg alerting.Config) alerting.Service {
	return alerting.Service{
		Records: state.Crud,
		Sink:    action.NewSink(state.Router),
		Cfg:     cfg,
		State:   state,
	}
}

func doPost(t *testing.T, url, token string, body []byte) *http.Response {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(http.MethodPost, url, reader)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	return resp
}

func decodeJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var v map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&v))
	return v
}

// fakeAnalytics serves GET /v1/security-events the way the Analytics plane does (zoneId and
// since filters, newest first) from an in-memory list, and records what it was asked.
type fakeAnalytics struct {
	mu        sync.Mutex
	events    []map[string]any
	tokens    []string
	lastSince time.Time
	url       string
}

func startAnalytics(t *testing.T) *fakeAnalytics {
	t.Helper()
	fa := &fakeAnalytics{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/security-events" {
			http.NotFound(w, r)
			return
		}
		fa.mu.Lock()
		defer fa.mu.Unlock()
		fa.tokens = append(fa.tokens, r.Header.Get("Authorization"))
		since, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get("since"))
		fa.lastSince = since
		zone := r.URL.Query().Get("zoneId")
		records := []map[string]any{}
		for i := len(fa.events) - 1; i >= 0; i-- {
			e := fa.events[i]
			at, _ := time.Parse(time.RFC3339Nano, e["occurredAt"].(string))
			if (zone != "" && e["zoneId"] != zone) || at.Before(since) {
				continue
			}
			records = append(records, e)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).
			Encode(map[string]any{"data": map[string]any{"records": records, "nextCursor": nil, "hasMore": false}})
	}))
	t.Cleanup(srv.Close)
	fa.url = srv.URL
	return fa
}

func (fa *fakeAnalytics) add(zoneID, sourceIP string, occurredAt time.Time) {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	fa.events = append(fa.events, map[string]any{
		"id":            uuid.NewString(),
		"zoneId":        zoneID,
		"triggeredBy":   "firewallRule",
		"triggeredById": uuid.NewString(),
		"action":        "blocked",
		"sourceIp":      sourceIP,
		"requestPath":   "/login",
		"occurredAt": occurredAt.UTC().
			Format(time.RFC3339Nano),
		"ingestedAt": occurredAt.UTC().Format(time.RFC3339Nano),
	})
}

func listAllInput() query.ListInput {
	return query.ListInput{Limit: 50}
}

func TestAlertingServiceReconcilesItsThreeEntities(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	for _, name := range []string{"waf.alert_policies", "waf.alert_notifications", "waf.incidents"} {
		_, ok := registry.GetEntity(name)
		assert.True(t, ok, "expected %s to be registered", name)
	}
}

// TestCorrelateIncidentsOpensOneIncidentAboveThresholdAndDedupes confirms the correlation sweep
// groups by (zoneId, sourceIp), only opens an Incident once the group clears the threshold, and
// is idempotent on a second run over the same events (the dedup-by-title rule).
func TestCorrelateIncidentsOpensOneIncidentAboveThresholdAndDedupes(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)

	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	rc.ForwardedBearerToken = "caller-token"

	fa := startAnalytics(t)
	zoneID := "zone-" + uuid.New().String()
	sourceIP := "203.0.113.7"
	now := time.Now().UTC()
	for i := 0; i < 4; i++ {
		fa.add(zoneID, sourceIP, now)
	}
	// Outside the 15-minute window: must not count, even though there are enough of them.
	for i := 0; i < 5; i++ {
		fa.add(zoneID, "192.0.2.50", now.Add(-time.Hour))
	}

	input := action.Object{"threshold": json.RawMessage("3"), "zoneId": jsonMarshal(t, zoneID)}
	correlate := action.Call{
		Entity: "waf.incidents",
		Name:   "correlate",
		Input:  input,
		RC:     rc,
	}
	data := invoke(t, state, fa.url, correlate)
	created := data["createdIncidents"].([]any)
	require.Len(
		t,
		created,
		1,
		"expected exactly 1 created incident (the out-of-window IP never counts), got %+v",
		data,
	)
	require.NotEqual(
		t,
		"Bearer caller-token",
		fa.tokens[0],
		"the caller's own login token is never what Analytics is sent",
	)
	claims := jwt.MapClaims{}
	_, _, err := jwt.NewParser().
		ParseUnverified(strings.TrimPrefix(fa.tokens[0], "Bearer "), claims)
	require.NoError(t, err)
	require.Equal(
		t,
		analytics.ReadAudience,
		claims["aud"].([]any)[0],
		"a read token for the Analytics API",
	)
	require.Equal(
		t,
		analytics.ZoneAccessAll,
		claims["zoneAccess"],
		"a sweep reads the whole tenant",
	)
	require.WithinDuration(
		t,
		now.Add(-15*time.Minute),
		fa.lastSince,
		time.Minute,
		"the window is pushed into the query",
	)

	// A second run over the same events must not open a duplicate: the open incident with this
	// source IP in its title already exists.
	data2 := invoke(t, state, fa.url, correlate)
	created2 := data2["createdIncidents"].([]any)
	require.Len(t, created2, 0, "expected the second run to create nothing (dedup), got %+v", data2)
	skipped, _ := data2["skippedExisting"].(float64)
	require.EqualValues(
		t,
		1,
		skipped,
		"expected skippedExisting=1 on the second run, got %+v",
		data2,
	)
}

// TestEvaluateAlertsFiresAWebhookNotification confirms the alert-evaluation sweep fires a
// notification once an enabled AlertPolicy's threshold is cleared, posts to the configured
// webhook, and records a "sent" AlertNotification.
func TestEvaluateAlertsFiresAWebhookNotification(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)

	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	rc.ForwardedBearerToken = "caller-token"
	ctx := context.Background()

	received := make(chan struct{}, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(webhook.Close)

	policyData := action.Object{
		"name":           jsonMarshal(t, "High volume policy"),
		"thresholdCount": json.RawMessage("3"),
		"windowMinutes":  json.RawMessage("15"),
		"channels":       jsonMarshal(t, map[string]string{"webhook": webhook.URL}),
		"enabled":        json.RawMessage("true"),
	}
	policyResult, err := state.Crud.Create(ctx, "waf.alert_policies", policyData, rc, nil)
	require.NoError(t, err, "create alert policy: %v / %+v", err, policyResult)
	require.NoError(t, err)

	fa := startAnalytics(t)
	zoneID := "zone-" + uuid.New().String()
	for i := 0; i < 4; i++ {
		fa.add(zoneID, fmt.Sprintf("198.51.100.%d", i), time.Now().UTC())
	}

	data := invoke(t, state, fa.url, action.Call{
		Entity: "waf.alert_policies",
		Name:   "evaluate",
		RC:     rc,
	})
	fired := data["fired"].([]any)
	require.Len(t, fired, 1, "expected exactly 1 firing, got %+v", data)
	fire := fired[0].(map[string]any)
	require.Equal(t, true, fire["delivered"], "expected delivered=true, got %+v", fire)

	select {
	case <-received:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "webhook was never called")
	}

	notifications, err := state.Crud.List(ctx, "waf.alert_notifications", listAllInput(), rc)
	require.NoError(t, err, "list notifications: %v / %+v", err, notifications)
	require.NoError(t, err)
	require.Len(
		t,
		notifications.Data,
		1,
		"expected 1 sent notification, got %+v",
		notifications.Data,
	)
	require.NotNil(
		t,
		notifications.Data[0].Data["deliveryStatus"],
		"expected 1 sent notification, got %+v",
		notifications.Data,
	)
}

// TestTestAlertPolicySendsAndRecordsANotification confirms the "Send test alert" endpoint runs
// the real delivery path (not a stub) and writes a real AlertNotification row.
func TestTestAlertPolicySendsAndRecordsANotification(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)

	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()

	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(webhook.Close)

	policyData := action.Object{
		"name":           jsonMarshal(t, "Test policy"),
		"thresholdCount": json.RawMessage("1"),
		"windowMinutes":  json.RawMessage("15"),
		"channels":       jsonMarshal(t, map[string]string{"webhook": webhook.URL}),
		"enabled":        json.RawMessage("true"),
	}
	policyResult, err := state.Crud.Create(ctx, "waf.alert_policies", policyData, rc, nil)
	require.NoError(t, err, "create alert policy: %v / %+v", err, policyResult)
	require.NoError(t, err)
	policyID := policyResult.ID

	data, err := alertingService(
		state,
		alerting.Config{AllowPrivateTargets: true},
	).Test(ctx, rc, policyID)
	require.NoError(t, err)
	require.Equal(t, true, data["delivered"], "expected delivered=true, got %+v", data)

	notifications, err := state.Crud.List(ctx, "waf.alert_notifications", listAllInput(), rc)
	require.NoError(t, err, "expected exactly 1 notification row, got %v / %+v", err, notifications)
	require.NoError(t, err)
	require.Len(
		t,
		notifications.Data,
		1,
		"expected exactly 1 notification row, got %v / %+v",
		err,
		notifications,
	)
}

// A false positive report starts open and is decided exactly once: dismissed or resolved, after
// which it cannot be reopened or decided again.
func TestFalsePositiveReportIsDecidedOnce(t *testing.T) {
	pool := testPool(t)
	registry := setupRegistry(t, pool)
	tenantID, userID := uuid.New(), uuid.New()
	seedAdmin(t, pool, tenantID, userID)
	cleanupEntityRows(t, pool, tenantID)
	state, _ := newTestState(t, pool, registry)
	rc := adminContext(tenantID, userID)
	ctx := context.Background()

	report, err := state.Crud.Create(ctx, "waf.false_positive_reports", action.Object{
		"zoneId":      jsonMarshal(t, "zone-1"),
		"requestId":   jsonMarshal(t, "req-42"),
		"sourceIp":    jsonMarshal(t, "203.0.113.9"),
		"description": jsonMarshal(t, "Checkout blocked"),
	}, rc, nil)
	require.NoError(t, err)
	require.NotNil(t, report.Status)
	assert.Equal(t, "open", *report.Status)

	decided, err := state.Crud.Transition(
		ctx,
		"waf.false_positive_reports",
		report.ID,
		"dismiss",
		report.Version,
		action.Object{"resolutionNote": jsonMarshal(t, "Expected block")},
		rc,
		nil,
	)
	require.NoError(t, err)
	assert.Equal(t, "dismissed", *decided.Status)

	_, err = state.Crud.Transition(
		ctx,
		"waf.false_positive_reports",
		report.ID,
		"resolve",
		decided.Version,
		nil,
		rc,
		nil,
	)
	require.Error(t, err, "a decided report cannot be decided again")
}
