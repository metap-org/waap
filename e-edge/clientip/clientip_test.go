package clientip

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func from(peer string, headers ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://zone.test/", nil)
	r.RemoteAddr = peer + ":4000"
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	return r
}

func TestWithNothingConfiguredTheHeadersAreIgnored(t *testing.T) {
	r, err := New("", nil)
	require.NoError(t, err)
	assert.Equal(
		t,
		"203.0.113.9",
		r.Of(from("203.0.113.9", "X-Forwarded-For", "10.0.0.1", "X-Real-IP", "10.0.0.2")).String(),
	)
}

// What a caller puts in front of the list must never become their address.
func TestForwardedForIsReadFromTheRightPastTrustedProxies(t *testing.T) {
	r, err := New("x-forwarded-for", []string{"10.0.0.0/8"})
	require.NoError(t, err)
	got := r.Of(from("10.0.0.5", "X-Forwarded-For", "1.2.3.4, 198.51.100.7, 10.0.0.9"))
	assert.Equal(t, "198.51.100.7", got.String(), "the forged first entry is not reached")
	assert.Equal(
		t,
		"203.0.113.9",
		r.Of(from("203.0.113.9", "X-Forwarded-For", "1.2.3.4")).String(),
		"an untrusted peer is the client",
	)
}

func TestASingleValueHeaderCountsOnlyFromATrustedProxy(t *testing.T) {
	r, err := New("X-Real-IP", []string{"10.0.0.1"})
	require.NoError(t, err)
	assert.Equal(t, "198.51.100.7", r.Of(from("10.0.0.1", "X-Real-IP", "198.51.100.7")).String())
	assert.Equal(t, "203.0.113.9", r.Of(from("203.0.113.9", "X-Real-IP", "1.2.3.4")).String())
	assert.Equal(
		t,
		"10.0.0.1",
		r.Of(from("10.0.0.1", "X-Real-IP", "1.2.3.4", "X-Real-IP", "198.51.100.7")).String(),
		"sent twice",
	)
	assert.Equal(
		t,
		"10.0.0.1",
		r.Of(from("10.0.0.1", "X-Real-IP", "1.2.3.4, 5.6.7.8")).String(),
		"not one address",
	)
}

func TestAHeaderWithoutATrustedProxyIsRefused(t *testing.T) {
	_, err := New("X-Forwarded-For", nil)
	assert.ErrorContains(t, err, "TRUSTED_PROXIES")
	_, err = New("", []string{"not-an-address"})
	assert.Error(t, err)
}

func cdn(header string, ranges ...string) *Zone {
	z := &Zone{Header: header}
	for _, r := range ranges {
		z.Trusted = append(z.Trusted, netip.MustParsePrefix(r))
	}
	return z
}

// ADR-0054: the zone's header counts only when the request came from the zone's CDN.
func TestAZoneBehindItsCDNReadsTheHeaderFromTheCDNOnly(t *testing.T) {
	direct, err := New("", nil)
	require.NoError(t, err)
	cf := cdn("CF-Connecting-IP", "198.51.100.0/24", "2001:db8::/32")

	ip, via := direct.OfZone(from("198.51.100.7", "CF-Connecting-IP", "203.0.113.5"), cf)
	assert.Equal(t, "203.0.113.5", ip.String())
	assert.True(t, via)
	ip, via = direct.OfZone(from("192.0.2.9", "CF-Connecting-IP", "203.0.113.5"), cf)
	assert.Equal(
		t,
		"192.0.2.9",
		ip.String(),
		"a forged header from outside the CDN is not believed",
	)
	assert.False(t, via)
	ip, via = direct.OfZone(from("2001:db8::1", "CF-Connecting-IP", "2001:db8:ffff::9"), cf)
	assert.Equal(t, "2001:db8:ffff::9", ip.String(), "IPv6 too")
	assert.True(t, via)

	ip, via = direct.OfZone(
		from("198.51.100.7", "CF-Connecting-IP", "1.1.1.1", "CF-Connecting-IP", "2.2.2.2"),
		cf,
	)
	assert.Equal(t, "198.51.100.7", ip.String(), "sent twice: neither is believed")
	assert.True(t, via, "it still came through the CDN")
	ip, _ = direct.OfZone(from("198.51.100.7", "CF-Connecting-IP", "not an address"), cf)
	assert.Equal(t, "198.51.100.7", ip.String())

	ip, via = direct.OfZone(from("192.0.2.9", "CF-Connecting-IP", "203.0.113.5"), nil)
	assert.Equal(t, "192.0.2.9", ip.String(), "a zone reached directly")
	assert.False(t, via)
}

func TestForwardedForBehindACDNIsReadPastEveryTrustedHop(t *testing.T) {
	// This node sits behind its own balancer (10.0.0.0/8) that appends to X-Forwarded-For.
	node, err := New("X-Forwarded-For", []string{"10.0.0.0/8"})
	require.NoError(t, err)
	z := cdn("x-forwarded-for", "198.51.100.0/24")

	ip, via := node.OfZone(from("10.0.0.5",
		"X-Forwarded-For", "6.6.6.6, 203.0.113.5, 198.51.100.20, 198.51.100.7"), z)
	assert.Equal(
		t,
		"203.0.113.5",
		ip.String(),
		"past the CDN's hops; the forged first entry is not reached",
	)
	assert.True(t, via)

	ip, via = node.OfZone(from("10.0.0.5", "X-Forwarded-For", "198.51.100.20, 198.51.100.7"), z)
	assert.Equal(t, "198.51.100.7", ip.String(), "only CDN hops: the address that connected")
	assert.True(t, via)
	ip, _ = node.OfZone(from("10.0.0.5", "X-Forwarded-For", "junk, 198.51.100.7"), z)
	assert.Equal(t, "198.51.100.7", ip.String(), "an entry that is not an address ends the walk")
	ip, via = node.OfZone(from("10.0.0.5", "X-Forwarded-For", "203.0.113.5, 192.0.2.9"), z)
	assert.Equal(t, "192.0.2.9", ip.String(), "connected from outside the CDN")
	assert.False(t, via)
}

func TestAnAddressThatDoesNotParseIsNotFromTheCDN(t *testing.T) {
	direct, err := New("", nil)
	require.NoError(t, err)
	r := from("x")
	r.RemoteAddr = "garbage"
	ip, via := direct.OfZone(r, cdn("CF-Connecting-IP", "0.0.0.0/0"))
	assert.Nil(t, ip)
	assert.False(t, via)
}

// The visitor's scheme comes from the TLS terminator in front, never from the client (ADR-0056).
func TestProtoIsBelievedOnlyFromATrustedProxy(t *testing.T) {
	r, err := New("", []string{"10.0.0.0/8"})
	require.NoError(t, err)
	req := func(peer, proto string) *http.Request {
		q := httptest.NewRequest("GET", "/", nil)
		q.RemoteAddr = peer + ":5555"
		if proto != "" {
			q.Header.Set("X-Forwarded-Proto", proto)
		}
		return q
	}
	assert.Equal(t, "https", r.Proto(req("10.0.0.2", "https")))
	assert.Equal(
		t,
		"https",
		r.Proto(req("10.0.0.2", "HTTPS, http")),
		"the first hop is the visitor's",
	)
	assert.Equal(t, "http", r.Proto(req("10.0.0.2", "")))
	assert.Equal(t, "http", r.Proto(req("10.0.0.2", "http, https")))
	assert.Equal(t, "http", r.Proto(req("203.0.113.9", "https")), "a client's own claim")
	tlsReq := req("203.0.113.9", "")
	tlsReq.TLS = &tls.ConnectionState{}
	assert.Equal(t, "https", r.Proto(tlsReq))
}
