package proxy

import (
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forward sends req to the origin at base as the zone "example.com" would, with the given secret.
func forward(rec http.ResponseWriter, req *http.Request, base, secret string) error {
	return Forward(NewClients(), rec, req, Upstream{Base: base}, Hop{
		ClientIP:   "203.0.113.1",
		Host:       "example.com",
		OriginAuth: secret,
	}, 5)
}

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
		forward(rec, req, origin.URL, ""),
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
	err := forward(rec, req, origin.URL, "")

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
		forward(rec, req, origin.URL, ""),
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
			forward(rec, req, origin.URL, secret),
		)
		return got
	}
	assert.Equal(t, []string{"zone-secret"}, forward("zone-secret"))
	assert.Empty(t, forward(""), "no lock: the client's header is dropped and none is sent")
}

// Over https the origin's certificate is checked against the Host header the zone names (also the
// SNI), unless the zone chose noVerify (ADR-0056).
func TestForwardChecksTheOriginCertificate(t *testing.T) {
	var host, proto string
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, proto = r.Host, r.Header.Get("X-Forwarded-Proto")
	}))
	defer origin.Close()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())

	send := func(clients *Clients, up Upstream, hop Hop) error {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Forwarded-Proto", "https") // the client's word counts for nothing
		up.Base = origin.URL
		return Forward(clients, httptest.NewRecorder(), req, up, hop, 5)
	}
	visitor := Hop{
		Host:  "shop.test",
		Proto: "http",
	}
	err := send(NewClients(), Upstream{}, visitor)
	assert.Equal(t, ErrUnreachable, err.(*Error).Kind, "a certificate nobody vouches for")

	require.NoError(t, send(NewClients(), Upstream{NoVerify: true}, visitor))
	assert.Equal(t, "shop.test", host, "the visitor's hostname by default")
	assert.Equal(t, "http", proto)

	// The test server's certificate names example.com: strict passes once the name matches.
	trusted := newClients(roots)
	err = send(trusted, Upstream{}, visitor)
	assert.Error(t, err, "shop.test is not a name on the certificate")
	require.NoError(t, send(trusted, Upstream{HostHeader: "example.com"}, Hop{
		Host:  "shop.test",
		Proto: "https",
	}))
	assert.Equal(t, "example.com", host)
	assert.Equal(t, "https", proto)
	assert.Same(
		t,
		trusted.For("https", "example.com", false),
		trusted.For("https", "example.com", false),
	)
	assert.NotSame(
		t,
		trusted.For("https", "example.com", false),
		trusted.For("https", "example.com", true),
	)
}

// The zone's HSTS policy, set by the edge, replaces the origin's; without one the origin's stays.
func TestForwardKeepsTheEdgesHSTS(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderHSTS, "max-age=1")
	}))
	defer origin.Close()

	rec := httptest.NewRecorder()
	rec.Header().Set(HeaderHSTS, "max-age=31536000")
	require.NoError(t, forward(rec, httptest.NewRequest("GET", "/", nil), origin.URL, ""))
	assert.Equal(t, []string{"max-age=31536000"}, rec.Header().Values(HeaderHSTS))

	rec = httptest.NewRecorder()
	require.NoError(t, forward(rec, httptest.NewRequest("GET", "/", nil), origin.URL, ""))
	assert.Equal(t, []string{"max-age=1"}, rec.Header().Values(HeaderHSTS))
}
