package zone_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/waap/m-management/zones/cdn"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withPresets rebuilds the service under test with the operator's CDN presets.
func (f *fixture) withPresets(t *testing.T, yaml string) {
	t.Helper()
	presets, err := cdn.Parse([]byte(yaml))
	require.NoError(t, err)
	f.Service = zone.NewService(zone.Deps{
		Records: f.records,
		Sink:    f.sink,
		Editors: f.editors,
		Guards:  f.guards,
		Net:     f.net,
		Reports: f.reports,
		Presets: f.presets,
		CDN:     presets,
	})
}

const cloudflareOnly = `
presets:
  - name: cloudflare
    header: CF-Connecting-IP
    ranges: [173.245.48.0/20]
  - name: fastly
    header: Fastly-Client-IP
`

// fieldErrors is the field errors of a refused write.
func fieldErrorsOf(t *testing.T, err error) map[string][]string {
	t.Helper()
	wantStatus(t, 422, err)
	e, ok := action.AsError(err)
	require.True(t, ok)
	return e.FieldErrors
}

func TestAZoneBehindACDNIsCheckedAgainstThePresets(t *testing.T) {
	f := newFixture(t)
	f.withPresets(t, cloudflareOnly)
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	ctx := t.Context()
	update := func(values map[string]any) error {
		_, err := f.Update(ctx, f.who, f.id, 1, fields(values), nil)
		f.store(map[string]any{"hostname": "shop.example.com", "status": "active"})
		return err
	}

	// A provider with header and ranges configured needs nothing more.
	require.NoError(t, update(map[string]any{"clientIpSource": "cdn", "cdnProvider": "cloudflare"}))
	// Direct needs nothing at all.
	require.NoError(t, update(map[string]any{"clientIpSource": "direct"}))

	got := fieldErrorsOf(t, update(map[string]any{"clientIpSource": "cdn"}))
	assert.Contains(t, got[model.FieldCDNProvider][0], "required")

	// A provider the operator has not given ranges yet: the zone declares its own.
	got = fieldErrorsOf(t, update(map[string]any{"clientIpSource": "cdn", "cdnProvider": "fastly"}))
	assert.Contains(t, got[model.FieldTrustedRanges][0], "no ranges")
	require.NoError(t, update(map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "fastly",
		"trustedRanges":  []string{"151.101.0.0/16"},
	}))

	// Custom: a header and ranges of its own.
	got = fieldErrorsOf(t, update(map[string]any{"clientIpSource": "cdn", "cdnProvider": "custom"}))
	assert.Contains(t, got[model.FieldClientIPHeader][0], "required")
	assert.Contains(t, got[model.FieldTrustedRanges][0], "required")

	got = fieldErrorsOf(t, update(map[string]any{
		"clientIpHeader": "Host",
		"trustedRanges":  []string{"10.0.0.0/8"},
	}))
	assert.Contains(t, got[model.FieldClientIPHeader][0], "cannot carry")
	assert.Contains(t, got[model.FieldTrustedRanges][0], "not a public range")
	got = fieldErrorsOf(t, update(map[string]any{"trustedRanges": "198.51.100.0/24"}))
	assert.Contains(t, got[model.FieldTrustedRanges][0], "list")
}

// What is already stored counts: a write of one field is judged with the others.
func TestTheStoredSettingsCount(t *testing.T) {
	f := newFixture(t)
	f.withPresets(t, cloudflareOnly)
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	f.store(map[string]any{
		"hostname":       "shop.example.com",
		"clientIpSource": "cdn",
		"cdnProvider":    "custom",
		"clientIpHeader": "X-Client-IP",
		"trustedRanges":  []string{"198.51.100.0/24"},
	})
	_, err := f.Update(t.Context(), f.who, f.id, 1, fields(map[string]any{"cdnOnly": true}), nil)
	require.NoError(t, err)

	f.store(
		map[string]any{
			"hostname":       "shop.example.com",
			"clientIpSource": "cdn",
			"cdnProvider":    "custom",
		},
	)
	_, err = f.Update(t.Context(), f.who, f.id, 1, fields(map[string]any{"cdnOnly": true}), nil)
	wantStatus(t, 422, err)
	_, err = f.Transition(
		t.Context(),
		f.who,
		f.id,
		"pause",
		1,
		fields(map[string]any{"cdnOnly": true}),
		nil,
	)
	wantStatus(t, 422, err)
}

func TestANewZoneIsCheckedToo(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	_, err := f.Create(t.Context(), f.who, fields(map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "cloudflare",
	}), nil)
	got := fieldErrorsOf(t, err)
	assert.Contains(t, got[model.FieldTrustedRanges][0], "no ranges",
		"without presets, a named provider has no ranges")
	assert.Empty(t, f.records.Log())

	f.records.FailReads("get", model.Zones)
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	_, err = f.Update(t.Context(), f.who, f.id, 1, fields(map[string]any{"cdnOnly": true}), nil)
	wantStatus(t, 500, err)
}
