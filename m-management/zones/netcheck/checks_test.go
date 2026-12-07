package netcheck

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolver is a DNS-over-HTTPS server answering from a table keyed "TYPE name".
func resolver(t *testing.T, answers map[string][]string) Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var out []string
		for _, data := range answers[r.URL.Query().Get("type")+" "+r.URL.Query().Get("name")] {
			out = append(out, `{"data":"`+data+`"}`)
		}
		_, _ = w.Write([]byte(`{"Answer":[` + strings.Join(out, ",") + `]}`))
	}))
	t.Cleanup(server.Close)
	return Config{
		DoHURL:          server.URL,
		EdgeCNAMETarget: "edge.test",
	}
}

func TestCheckRouting(t *testing.T) {
	cfg := resolver(
		t,
		map[string][]string{
			"CNAME shop.test":  {"shop.edge.test."},
			"CNAME other.test": {"else.where."},
		},
	)
	routed, checked := cfg.CheckRouting("shop.test")
	assert.True(t, routed)
	assert.Equal(t, []string{"shop.edge.test"}, checked["cname"])
	routed, _ = cfg.CheckRouting("other.test")
	assert.False(t, routed)
}

func TestCheckOwnershipByDNS(t *testing.T) {
	cfg := resolver(t, map[string][]string{"TXT _waf-verify.example.com": {`\"tok\"`, "tok"}})
	prove := func(token string) bool {
		ok, _, err := cfg.CheckOwnership(
			t.Context(),
			model.VerificationMethodDNSTxt,
			"example.com",
			"",
			token,
		)
		require.NoError(t, err)
		return ok
	}
	assert.True(t, prove("tok"))
	assert.False(t, prove("other"))
	assert.False(t, prove(""))
}

func TestCheckOwnershipByFileNeedsATokenAndTheApex(t *testing.T) {
	cfg := resolver(t, nil)
	ok, _, err := cfg.CheckOwnership(
		t.Context(),
		model.VerificationMethodHTTPFile,
		"example.com",
		"",
		"",
	)
	require.NoError(t, err)
	assert.False(t, ok)
	_, _, err = cfg.CheckOwnership(
		t.Context(),
		model.VerificationMethodHTTPFile,
		"example.com",
		"evil.test",
		"tok",
	)
	assert.Error(t, err)
	_, _, err = cfg.CheckOwnership(t.Context(), "carrier-pigeon", "example.com", "", "tok")
	se, isAction := action.AsError(err)
	require.True(t, isAction)
	assert.EqualValues(t, 422, se.Status)
}

// A resolver that cannot be asked or understood answers nothing.
func TestAnUnusableResolverAnswersNothing(t *testing.T) {
	garbage := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		),
	)
	t.Cleanup(garbage.Close)
	for _, url := range []string{"://bad", "http://[::1]:namedport", "http://127.0.0.1:1", garbage.URL} {
		assert.Empty(t, Config{DoHURL: url}.dnsLookup("a.test", "A"), url)
	}
}

func TestResolveHostnameSaysWhereTheSiteIs(t *testing.T) {
	cfg := resolver(t, map[string][]string{
		"A a.test": {
			"192.0.2.1",
		},
		"AAAA six.test":    {"2001:db8::1"},
		"CNAME alias.test": {"host.example."},
		"CNAME live.test":  {"x.edge.test."},
	})
	for host, want := range map[string]struct{ origin, warning string }{
		"a.test": {origin: "192.0.2.1"}, "six.test": {origin: "2001:db8::1"}, "alias.test": {origin: "host.example"},
		"live.test": {warning: "pointsToEdge"}, "none.test": {warning: "unresolved"},
	} {
		view, err := cfg.ResolveHostname(t.Context(), host)
		require.NoError(t, err)
		assert.Equal(t, want.origin, view.SuggestedOrigin, host)
		assert.Equal(t, want.warning, strings.Join(view.Warnings, ","), host)
	}
}

func TestResolveAddrsAsksTheResolverFirst(t *testing.T) {
	cfg := resolver(t, map[string][]string{"A a.test": {"192.0.2.1", "not-an-ip"}})
	got, err := cfg.resolveAddrs(t.Context(), "a.test")
	require.NoError(t, err)
	assert.Len(t, got, 1)
	got, err = cfg.resolveAddrs(t.Context(), "localhost") // falls back to the system's resolver
	require.NoError(t, err)
	assert.NotEmpty(t, got)
	_, err = cfg.resolveAddrs(t.Context(), "nothing.invalid")
	assert.Error(t, err)
}

func TestOriginSpecOfAZone(t *testing.T) {
	spec := OriginSpecOf(action.Object{
		model.FieldOriginAddress: []byte(`"a"`), model.FieldOriginProtocol: []byte(`"http"`),
		model.FieldOriginPort: []byte(`81`), model.FieldOriginHostHeader: []byte(`"h"`),
	})
	assert.Equal(t, OriginSpec{
		Address:    "a",
		Protocol:   "http",
		Port:       81,
		HostHeader: "h",
	}, spec)
}

// serveVerification points the ownership file at a local server for one test.
func serveVerification(t *testing.T, url string) {
	old := verificationURL
	t.Cleanup(func() { verificationURL = old })
	verificationURL = func(string, string) string { return url }
}

func TestCheckOwnershipByFile(t *testing.T) {
	site := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("tok\n")) },
		),
	)
	t.Cleanup(site.Close)
	assert.Equal(
		t,
		"http://example.com/.well-known/waf-verify/tok",
		verificationURL("example.com", "tok"),
	)
	prove := func() (bool, error) {
		ok, _, err := Config{
			AllowPrivateTargets: true,
		}.CheckOwnership(
			t.Context(),
			model.VerificationMethodHTTPFile,
			"example.com",
			"",
			"tok",
		)
		return ok, err
	}

	serveVerification(t, site.URL)
	ok, err := prove()
	require.NoError(t, err)
	assert.True(t, ok)

	serveVerification(t, "http://127.0.0.1:1/") // nothing listens: not proven, no error
	ok, err = prove()
	require.NoError(t, err)
	assert.False(t, ok)

	serveVerification(t, "http://a b/")
	_, err = prove()
	assert.Error(t, err)
}

func TestProbeOriginOfAnImpossibleAddress(t *testing.T) {
	got := Config{}.ProbeOrigin(t.Context(), OriginSpec{})
	assert.Equal(t, false, got["reachable"])
	got = Config{}.ProbeOrigin(t.Context(), OriginSpec{
		Address:    "2001:db8::1",
		HostHeader: "h.test",
	})
	assert.Equal(t, false, got["reachable"])
}

// The resolver client follows no redirects.
func TestResolverRedirectsAreNotFollowed(t *testing.T) {
	server := httptest.NewServer(http.RedirectHandler("http://127.0.0.1:1/", http.StatusFound))
	t.Cleanup(server.Close)
	assert.Empty(t, Config{DoHURL: server.URL}.dnsLookup("a.test", "A"))
}

// Without a Host header the origin's own name is sent; an address no request can be built from
// is reported, not requested.
func TestProbeOriginDefaultsTheHostHeader(t *testing.T) {
	for _, address := range []string{"192.0.2.1", "a b", "a\x7fb"} {
		got := Config{}.ProbeOrigin(t.Context(), OriginSpec{Address: address})
		assert.Equal(t, false, got["reachable"], address)
	}
}
