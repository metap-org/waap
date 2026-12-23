package compile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/c-config-distributor/ruleset"
	"github.com/metap-org/waap/model"
)

func TestWhereTheClientAddressComesFrom(t *testing.T) {
	presets := map[string]model.CDNPreset{
		model.CDNCloudflare: {
			Name:   model.CDNCloudflare,
			Header: "CF-Connecting-IP",
			Ranges: []string{"173.245.48.0/20", "2400:cb00::/32"},
		},
		model.CDNFastly: {Name: model.CDNFastly, Header: "Fastly-Client-IP"},
	}
	at := func(data map[string]any) *ruleset.ClientIPSource {
		return ClientIP(record("z1", nil, data), presets)
	}

	assert.Nil(t, at(map[string]any{}), "reached directly")
	assert.Nil(t, at(map[string]any{"clientIpSource": "direct", "cdnProvider": "cloudflare"}))

	got := at(map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "cloudflare",
		"trustedRanges":  []string{"198.51.100.0/24", "173.245.48.0/20"},
		"cdnOnly":        true,
	})
	require.NotNil(t, got)
	assert.Equal(t, &ruleset.ClientIPSource{
		Header:  "CF-Connecting-IP",
		Trusted: []string{"173.245.48.0/20", "2400:cb00::/32", "198.51.100.0/24"},
		CDNOnly: true,
	}, got, "the provider's ranges, then the zone's, once each")

	got = at(map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "custom",
		"clientIpHeader": "X-Client-IP",
		"trustedRanges":  []string{"198.51.100.0/24"},
	})
	require.NotNil(t, got)
	assert.Equal(t, "X-Client-IP", got.Header)
	assert.False(t, got.CDNOnly)

	assert.Nil(t, at(map[string]any{"clientIpSource": "cdn", "cdnProvider": "fastly"}),
		"a provider with no ranges and none of its own: direct")
	assert.Nil(t, at(map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "custom",
		"trustedRanges":  []string{"198.51.100.0/24"},
	}), "no header: direct")
}
