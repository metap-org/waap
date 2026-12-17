package proxy

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForwardBuffersABodyWithinTheLimit(t *testing.T) {
	var got string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	defer origin.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/x", strings.NewReader("hello"))
	require.NoError(
		t,
		Forward(BuildClient(), rec, req, origin.URL, "203.0.113.1", "example.com", "", 5),
	)
	assert.Equal(t, "hello", got)
}

func TestForwardRefusesABodyOverTheLimitWithoutReachingTheOrigin(t *testing.T) {
	reached := false
	origin := httptest.NewServer(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }),
	)
	defer origin.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/x", strings.NewReader("hello!"))
	err := Forward(BuildClient(), rec, req, origin.URL, "203.0.113.1", "example.com", "", 5)

	var perr *Error
	require.True(t, errors.As(err, &perr))
	assert.Equal(t, ErrBodyTooLarge, perr.Kind)
	assert.False(t, reached, "an oversized body must be refused before the origin is called")
}

// The scanner's pass is for the edge only: the origin never sees it.
func TestForwardDropsTheScannerPass(t *testing.T) {
	var pass, edge string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pass, edge = r.Header.Get("X-Waf-Scanner"), r.Header.Get("X-Waf-Edge")
	}))
	defer origin.Close()

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Waf-Scanner", "v1.1.x")
	rec := httptest.NewRecorder()
	require.NoError(
		t,
		Forward(BuildClient(), rec, req, origin.URL, "203.0.113.1", "example.com", "", 5),
	)
	assert.Empty(t, pass)
	assert.Equal(t, "1", edge)
}

// The origin lock (ADR-0051): the zone's secret is sent, a client's own copy never is.
func TestForwardSendsOnlyTheZonesOriginSecret(t *testing.T) {
	var got []string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values(OriginAuthHeader)
	}))
	defer origin.Close()

	forward := func(secret string) []string {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set(OriginAuthHeader, "forged")
		rec := httptest.NewRecorder()
		require.NoError(
			t,
			Forward(BuildClient(), rec, req, origin.URL, "203.0.113.1", "example.com", secret, 5),
		)
		return got
	}
	assert.Equal(t, []string{"zone-secret"}, forward("zone-secret"))
	assert.Empty(t, forward(""), "no lock: the client's header is dropped and none is sent")
}
