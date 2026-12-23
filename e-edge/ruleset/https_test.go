package ruleset

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A rule-set without an origin (schema 7) keeps reaching originAddress as before.
func TestUpstreamFallsBackToTheOriginAddress(t *testing.T) {
	z := CompiledZone{OriginAddress: "10.0.0.5:8080"}
	base, hostHeader, noVerify := z.Upstream()
	assert.Equal(t, "10.0.0.5:8080", base)
	assert.Empty(t, hostHeader)
	assert.False(t, noVerify)
	assert.False(t, z.RedirectsToHTTPS())
	assert.Empty(t, z.HSTSHeader())
}

func TestOriginBase(t *testing.T) {
	for _, tc := range []struct {
		origin Origin
		want   string
	}{
		{Origin{Scheme: "http", Host: "origin.test"}, "http://origin.test"},
		{Origin{Scheme: "https", Host: "10.0.0.5", Port: 8443}, "https://10.0.0.5:8443"},
		{Origin{Scheme: "https", Host: "2001:db8::1", Port: 443}, "https://[2001:db8::1]:443"},
		{Origin{Scheme: "http", Host: "[2001:db8::1]"}, "http://[2001:db8::1]"},
	} {
		assert.Equal(t, tc.want, tc.origin.Base())
	}
	z := CompiledZone{Origin: &Origin{Scheme: "https", Host: "o.test", TLSMode: TLSStrict}}
	_, _, noVerify := z.Upstream()
	assert.False(t, noVerify, "strict checks the certificate")
}

func TestHSTSHeader(t *testing.T) {
	assert.Equal(t, "max-age=0", HSTS{}.Header(), "max-age 0 takes a policy back")
	z := CompiledZone{HTTPS: &HTTPSSettings{HSTS: &HSTS{MaxAge: 600, IncludeSubdomains: true}}}
	assert.Equal(t, "max-age=600; includeSubDomains", z.HSTSHeader())
	assert.False(t, z.RedirectsToHTTPS())
}
