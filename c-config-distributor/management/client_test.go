package management_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/waap/c-config-distributor/compile"
	"github.com/metap-org/waap/c-config-distributor/management"
)

const (
	zoneID = "7d9f0c1e-2222-4b7a-9c11-000000000001"
	ruleID = "7d9f0c1e-2222-4b7a-9c11-000000000002"
)

// api answers by path and query, and remembers what was asked.
type api struct {
	answers map[string]string
	status  int
	asked   []string
}

func (a *api) client(t *testing.T) *management.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		if r.URL.RawQuery != "" {
			key += "?" + r.URL.RawQuery
		}
		a.asked = append(a.asked, key)
		if a.status != 0 {
			w.WriteHeader(a.status)
			return
		}
		body, ok := a.answers[key]
		if !ok {
			body = `{"data":[],"page":{}}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"tenantId":"t1"}`))
	return management.New(server.URL, httpx.NewStaticServiceTokenSource("h."+claims+".s"))
}

func TestEveryPageIsRead(t *testing.T) {
	a := &api{answers: map[string]string{
		"/api/waf.zones?limit=50":           `{"data":[{"id":"` + zoneID + `","data":{}}],"page":{"nextCursor":"p2"}}`,
		"/api/waf.zones?cursor=p2&limit=50": `{"data":[{"id":"` + ruleID + `","data":{}}],"page":{}}`,
	}}

	zones, err := a.client(t).AllZones(context.Background())

	require.NoError(t, err)
	require.Len(t, zones, 2)
	assert.Equal(t, ruleID, zones[1].ID)
}

func TestEachReadAsksForItsOwnEntityAndZone(t *testing.T) {
	a := &api{}
	c, ctx := a.client(t), context.Background()
	for _, read := range []func() ([]management.Record, error){
		func() ([]management.Record, error) { return c.DdosPoliciesFor(ctx, "z") },
		func() ([]management.Record, error) { return c.RulesFor(ctx, "z") },
		func() ([]management.Record, error) { return c.GlobalRulesFor(ctx) },
		func() ([]management.Record, error) { return c.IPAccessListsFor(ctx, "z") },
		func() ([]management.Record, error) { return c.GlobalIPAccessListsFor(ctx) },
	} {
		records, err := read()
		require.NoError(t, err)
		assert.Empty(t, records)
	}

	assert.Equal(t, []string{
		"/api/waf.ddos_policies?limit=50&zoneId=z",
		"/api/waf.firewall_rules?limit=50&zoneId=z",
		"/api/waf.firewall_rules?limit=50&zoneId=",
		"/api/waf.ip_access_lists?limit=100&zoneId=z",
		"/api/waf.ip_access_lists?limit=100&zoneId=",
	}, a.asked)
}

// The client keeps only the fields it lists: one left out is silently absent at compile time.
func TestAnExpiryReadFromTheAPIEndsTheEntryAtTheEdge(t *testing.T) {
	past := `"expiresAt":"2000-01-01T00:00:00Z"`
	a := &api{answers: map[string]string{
		"/api/waf.zones/" + zoneID: `{"data":{"id":"` + zoneID +
			`","status":"active","data":{"hostname":"a.test"}}}`,
		"/api/waf.firewall_rules?limit=50&zoneId=z": `{"data":[{"id":"` + ruleID + `","data":{` + past + `}}],"page":{}}`,
		"/api/waf.ip_access_lists?limit=100&zoneId=z": `{"data":[{"id":"` + ruleID +
			`","data":{"type":"blacklist","value":"10.0.0.1",` + past + `}}],"page":{}}`,
	}}
	c, ctx := a.client(t), context.Background()

	zone, err := c.Zone(ctx, zoneID)
	require.NoError(t, err)
	rules, err := c.RulesFor(ctx, "z")
	require.NoError(t, err)
	lists, err := c.IPAccessListsFor(ctx, "z")
	require.NoError(t, err)
	compiled, ok := compile.CompileZone(*zone, "t1", nil, rules, lists)

	require.True(t, ok)
	assert.Empty(t, compiled.Rules)
	tenant, _ := zone.Str("tenantId")
	assert.Equal(t, "t1", tenant)
}

func TestWhatIsMissingIsNotAnError(t *testing.T) {
	a := &api{status: http.StatusNotFound}
	c, ctx := a.client(t), context.Background()

	zone, err := c.Zone(ctx, zoneID)
	require.NoError(t, err)
	assert.Nil(t, zone)
	zones, err := c.AllZones(ctx)
	require.NoError(t, err)
	assert.Empty(t, zones)
	zone, err = c.Zone(ctx, "not-an-id")
	require.NoError(t, err)
	assert.Nil(t, zone)
}

func TestAnUnavailableAPIIsAnError(t *testing.T) {
	a := &api{status: http.StatusBadGateway}
	c, ctx := a.client(t), context.Background()

	_, err := c.Zone(ctx, zoneID)
	assert.ErrorContains(t, err, "reading waf.zones")
	_, err = c.AllZones(ctx)
	assert.ErrorContains(t, err, "listing waf.zones")
}

func TestAReportBecomesAFalsePositiveRecord(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = r.URL.Path + " " + string(b)
		_, _ = w.Write([]byte(`{"data":{"id":"` + ruleID + `","data":{}}}`))
	}))
	t.Cleanup(server.Close)
	c := management.New(server.URL, httpx.NewStaticServiceTokenSource("h.e30.s"))
	require.NoError(t, c.RecordFalsePositive(context.Background(), management.FalsePositive{
		ZoneID:      zoneID,
		RayID:       "18a2",
		SourceIP:    "203.0.113.7",
		Description: "logging in",
	}))
	assert.Contains(t, body, "/api/waf.false_positive_reports ")
	assert.Contains(t, body, `"requestId":"18a2"`)
	assert.NotContains(t, body, "reporterContact", "empty fields are left out")

	a := &api{status: http.StatusForbidden}
	assert.Error(
		t,
		a.client(t).RecordFalsePositive(context.Background(), management.FalsePositive{}),
	)
}

func TestAPublishedVersionIsSentToManagement(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = r.URL.Path + " " + string(b)
		_, _ = w.Write([]byte(`{"data":{"id":"` + ruleID + `","data":{}}}`))
	}))
	t.Cleanup(server.Close)
	c := management.New(server.URL, httpx.NewStaticServiceTokenSource("h.e30.s"))
	require.NoError(t, c.RecordVersion(context.Background(), management.PublishedVersion{
		ZoneID:         zoneID,
		ContentVersion: 42,
		Sources:        map[string]any{"zone": "z"},
		Compiled:       map[string]any{"hostname": "a.test"},
	}))
	assert.Contains(t, body, "/api/waf.config_versions ")
	assert.Contains(t, body, `"contentVersion":42`)

	assert.Error(t, c.RecordVersion(context.Background(), management.PublishedVersion{
		Sources: func() {},
	}), "a snapshot that is not JSON")
	a := &api{status: http.StatusForbidden}
	assert.Error(t, a.client(t).RecordVersion(context.Background(), management.PublishedVersion{}))
}
