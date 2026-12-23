package cdn_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/cdn"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const good = `
presets:
  - name: fastly
    header: Fastly-Client-IP
    ranges: [151.101.0.0/16]
  - name: cloudflare
    header: CF-Connecting-IP
    source: https://www.cloudflare.com/ips/
    updatedAt: "2026-12-23"
    ranges: [173.245.48.0/20, "2400:cb00::/32"]
  - name: cloudfront
    header: X-Forwarded-For
`

func TestPresetsAreReadAndChecked(t *testing.T) {
	p, err := cdn.Parse([]byte(good))
	require.NoError(t, err)
	all := p.All()
	require.Len(t, all, 3)
	assert.Equal(t, model.CDNCloudflare, all[0].Name, "in the order of Providers")
	assert.Equal(t, []string{}, all[2].Ranges, "no ranges reads as an empty list")
	cf, ok := p.CDNPreset(model.CDNCloudflare)
	require.True(t, ok)
	assert.Equal(t, "CF-Connecting-IP", cf.Header)
	_, ok = p.CDNPreset(model.CDNCustom)
	assert.False(t, ok)

	for name, raw := range map[string]string{
		"not yaml":  "presets: [",
		"unknown":   "presets: [{name: akamai, header: True-Client-IP}]",
		"twice":     "presets: [{name: fastly, header: X-A}, {name: fastly, header: X-B}]",
		"header":    "presets: [{name: fastly, header: Host}]",
		"private":   "presets: [{name: fastly, header: X-A, ranges: [10.0.0.0/8]}]",
		"too broad": "presets: [{name: fastly, header: X-A, ranges: [8.0.0.0/4]}]",
	} {
		_, err := cdn.Parse([]byte(raw))
		assert.Error(t, err, name)
	}
}

func TestLoad(t *testing.T) {
	none, err := cdn.Load("")
	require.NoError(t, err)
	assert.Empty(t, none.All(), "no file: no presets")
	_, err = cdn.Load(filepath.Join(t.TempDir(), "missing.yaml"))
	assert.Error(t, err)

	path := filepath.Join(t.TempDir(), "presets.yaml")
	require.NoError(t, os.WriteFile(path, []byte(good), 0o600))
	p, err := cdn.Load(path)
	require.NoError(t, err)
	assert.Len(t, p.All(), 3)
}

// The file the deployment ships must load as it is.
func TestTheShippedPresetsLoad(t *testing.T) {
	p, err := cdn.Load("../../../m-deploy/config/cdn-presets.yaml")
	require.NoError(t, err)
	assert.Len(t, p.All(), 3)
}

func TestTheActionListsThePresets(t *testing.T) {
	p, err := cdn.Parse([]byte(good))
	require.NoError(t, err)
	app := webtest.New(t, entities.ZoneEntity())
	app.Mount(func(r *web.Router, state *web.State) { cdn.Routes(p)(r, state) })
	app.AssertProtected()
	assert.True(t, app.State.ActionRouted(model.Zones, model.ActionCDNPresets))
	app.As("admin").Post("/api/waf.zones/actions/cdnPresets", nil).Want(200)

	got, err := p.List(t.Context(), nil)
	require.NoError(t, err)
	assert.Len(t, got.Presets, 3)
}
