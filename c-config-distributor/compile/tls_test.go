package compile

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/metap-org/waap/c-config-distributor/ruleset"
)

// The origin as the zone declares it (ADR-0056): what the edge used to ignore.
func TestTheOriginIsCompiledAsDeclared(t *testing.T) {
	at := func(data map[string]any) *ruleset.Origin { return Origin(record("z1", nil, data)) }

	assert.Equal(t, &ruleset.Origin{Scheme: "http", Host: "10.0.0.5"},
		at(map[string]any{"originAddress": "10.0.0.5"}), "no protocol: http")
	assert.Equal(t, &ruleset.Origin{
		Scheme:     "https",
		Host:       "10.0.0.5",
		Port:       8443,
		HostHeader: "origin.example.com",
		TLSMode:    ruleset.TLSStrict,
	}, at(map[string]any{
		"originAddress":    "10.0.0.5",
		"originProtocol":   "https",
		"originPort":       8443,
		"originHostHeader": "origin.example.com",
	}))
	assert.Equal(t, ruleset.TLSNoVerify, at(map[string]any{
		"originAddress": "https://10.0.0.5",
		"originTlsMode": "noVerify",
	}).TLSMode)
	assert.Empty(t, at(map[string]any{
		"originAddress": "10.0.0.5",
		"originTlsMode": "noVerify",
	}).TLSMode, "no certificate over http")
	assert.Nil(t, at(map[string]any{"originAddress": "ftp://x"}), "falls back to the address")
}

func TestTheHTTPSSettingsAreCompiled(t *testing.T) {
	at := func(data map[string]any) *ruleset.HTTPSSettings { return HTTPS(record("z1", nil, data)) }

	assert.Nil(t, at(map[string]any{}))
	assert.Nil(t, at(map[string]any{"hstsMaxAge": nil, "hstsPreload": true}), "no max-age, no HSTS")
	assert.Equal(
		t,
		&ruleset.HTTPSSettings{Redirect: true},
		at(map[string]any{"httpsRedirect": true}),
	)
	assert.Equal(t, &ruleset.HTTPSSettings{HSTS: &ruleset.HSTS{MaxAge: 0}},
		at(map[string]any{"hstsMaxAge": 0}), "0 takes a policy back")
	assert.Equal(t, &ruleset.HTTPSSettings{HSTS: &ruleset.HSTS{
		MaxAge:            31536000,
		IncludeSubdomains: true,
		Preload:           true,
	}}, at(map[string]any{
		"hstsMaxAge":            31536000,
		"hstsIncludeSubdomains": true,
		"hstsPreload":           true,
	}))
}
