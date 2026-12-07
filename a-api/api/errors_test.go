package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/waap/a-api/events"
)

type downStore struct{ fakeStore }

var errDown = errors.New("clickhouse: connection refused")

func (*downStore) Ping(context.Context) error { return errDown }

func (*downStore) Get(context.Context, scope.Scope, uuid.UUID) (events.Event, error) {
	return events.Event{}, errDown
}

func TestAStoreThatIsDown(t *testing.T) {
	h := (&Server{
		Store:    &downStore{},
		Verifier: fakeVerifier{},
	}).Handler()

	rec, _ := do(t, h, "GET", "/health", "", "")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	rec, _ = do(t, h, "GET", "/v1/security-events/"+uuid.NewString(), "reader", "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "clickhouse", "the cause is logged, not echoed")
}

func TestRefusedRequests(t *testing.T) {
	h := (&Server{
		Store:    &fakeStore{},
		Verifier: fakeVerifier{},
	}).Handler()
	for _, path := range []string{
		"/v1/security-events?limit=many",
		"/v1/security-events?sort=zoneId",
		"/v1/security-events?since=soon",
	} {
		rec, _ := do(t, h, "GET", path, "reader", "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
	}

	rec, _ := do(t, h, "GET", "/v1/security-events/not-an-id", "reader", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	rec, _ = do(t, h, "POST", "/v1/security-events/ingest", "good", `[`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec, _ = do(t, h, "GET", "/v1/security-events?sort=-occurredAt", "reader", "")
	assert.Equal(t, http.StatusOK, rec.Code)
}

// With no clock injected the server reads the real one.
func TestIngestUsesTheWallClockByDefault(t *testing.T) {
	st := &fakeStore{}
	h := (&Server{
		Store:    st,
		Verifier: fakeVerifier{},
	}).Handler()

	rec, _ := do(t, h, "POST", "/v1/security-events/ingest", "good", `{"events":[{}]}`)
	assert.Equal(t, http.StatusAccepted, rec.Code)

	cursor := events.EncodeCursor(events.Event{ID: uuid.New()})
	rec, _ = do(
		t,
		h,
		"GET",
		"/v1/security-events?until=2026-01-01T00:00:00Z&cursor="+cursor,
		"reader",
		"",
	)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, cursor, st.listQ.Cursor)
	assert.NotNil(t, st.listQ.Range.Until)
}
