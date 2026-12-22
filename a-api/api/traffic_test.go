package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/waap/a-api/store"
	"github.com/metap-org/waap/a-api/traffic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTraffic adds counts in memory and totals them per zone, as the table does.
type fakeTraffic struct {
	rows []traffic.Row
	fail error
}

var _ store.TrafficRepository = (*fakeTraffic)(nil)

func (f *fakeTraffic) AddRequests(_ context.Context, rows []traffic.Row) error {
	if f.fail != nil {
		return f.fail
	}
	f.rows = append(f.rows, rows...)
	return nil
}

func (f *fakeTraffic) Requests(
	_ context.Context,
	s scope.Scope,
	zoneID string,
	since time.Time,
) (int64, error) {
	if f.fail != nil {
		return 0, f.fail
	}
	st, err := traffic.PlanTotal("t", s, zoneID, since)
	if err != nil {
		return 0, err
	}
	if st.Empty {
		return 0, nil
	}
	var total int64
	for _, r := range f.rows {
		if r.ZoneID == zoneID && !r.Day.Before(since) {
			total += int64(r.Requests)
		}
	}
	return total, nil
}

func trafficServer(t *testing.T, tr store.TrafficRepository) http.Handler {
	t.Helper()
	srv := &Server{
		Events:      &fakeStore{},
		Traffic:     tr,
		Verifier:    fakeVerifier{},
		IngestToken: "secret",
		Now:         func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) },
	}
	return srv.Handler()
}

func TestRequestCountsAddUpPerZone(t *testing.T) {
	tr := &fakeTraffic{}
	h := trafficServer(t, tr)
	z1 := uuid.NewString()
	body := `{"counts":[{"zoneId":"` + z1 + `","day":"2026-12-21","requests":7000},` +
		`{"zoneId":"` + z1 + `","day":"2026-12-22","requests":4000}]}`

	rec, _ := do(t, h, "POST", "/v1/zone-requests/ingest", "good", body)
	assert.Equal(t, http.StatusForbidden, rec.Code, "the ingest secret is required")
	rec, _ = do(t, h, "POST", "/v1/zone-requests/ingest", "reader", body, IngestHeader, "secret")
	assert.Equal(t, http.StatusForbidden, rec.Code, "a read token cannot write")
	rec, out := do(t, h, "POST", "/v1/zone-requests/ingest", "good", body, IngestHeader, "secret")
	require.Equal(t, http.StatusAccepted, rec.Code)
	assert.EqualValues(t, 2, out["data"].(map[string]any)["accepted"])

	rec, out = do(t, h, "GET", "/v1/zone-requests?zoneId="+z1+"&since=2026-12-15", "reader", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.EqualValues(t, 11000, out["data"].(map[string]any)["requests"])
	rec, out = do(t, h, "GET", "/v1/zone-requests?zoneId="+z1+"&since=2026-12-22", "reader", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.EqualValues(t, 4000, out["data"].(map[string]any)["requests"])

	rec, out = do(t, h, "GET", "/v1/zone-requests?zoneId="+z1+"&since=2026-12-15", "reader-z1", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.EqualValues(t, 0, out["data"].(map[string]any)["requests"], "a zone it may not read")
	rec, _ = do(t, h, "GET", "/v1/zone-requests?zoneId="+z1+"&since=2026-12-15", "good", "")
	assert.Equal(t, http.StatusForbidden, rec.Code, "read with a read token only")
}

func TestRequestCountRefusals(t *testing.T) {
	tr := &fakeTraffic{}
	h := trafficServer(t, tr)
	post := func(body string) int {
		rec, _ := do(t, h, "POST", "/v1/zone-requests/ingest", "good", body, IngestHeader, "secret")
		return rec.Code
	}
	assert.Equal(t, http.StatusBadRequest, post(`{`))
	assert.Equal(
		t,
		http.StatusBadRequest,
		post(`{"counts":[{"zoneId":"x","day":"2026-12-22","requests":1}]}`),
	)
	assert.Empty(t, tr.rows)
	many := `{"counts":[` + strings.TrimSuffix(
		strings.Repeat(`{},`, maxRequestCounts+1),
		",",
	) + `]}`
	assert.Equal(t, http.StatusRequestEntityTooLarge, post(many))

	get := func(query string) int {
		rec, _ := do(t, h, "GET", "/v1/zone-requests"+query, "reader", "")
		return rec.Code
	}
	assert.Equal(t, http.StatusBadRequest, get("?zoneId=z1"))
	assert.Equal(t, http.StatusBadRequest, get("?since=2026-12-01"))

	tr.fail = errors.New("clickhouse is down")
	ok := `{"counts":[{"zoneId":"` + uuid.NewString() + `","day":"2026-12-22","requests":1}]}`
	assert.Equal(t, http.StatusServiceUnavailable, post(ok))
	assert.Equal(t, http.StatusInternalServerError, get("?zoneId=z1&since=2026-12-01"))

	none := trafficServer(t, nil)
	rec, _ := do(t, none, "POST", "/v1/zone-requests/ingest", "good", ok, IngestHeader, "secret")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "not kept here")
	rec, _ = do(t, none, "GET", "/v1/zone-requests?zoneId=z1&since=2026-12-01", "reader", "")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
