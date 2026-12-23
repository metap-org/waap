package zone_test

import (
	"testing"

	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What a zone may say about TLS (ADR-0056), judged on the settings it would have after the write.
func TestTLSSettingsAreChecked(t *testing.T) {
	f := newFixture(t)
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	ctx := t.Context()
	update := func(values map[string]any) map[string][]string {
		_, err := f.Update(ctx, f.who, f.id, f.records.Stored[f.id].Version, fields(values), nil)
		if err == nil {
			return nil
		}
		return fieldErrorsOf(t, err)
	}
	year := model.HSTSPreloadMinMaxAge

	got := update(map[string]any{"originTlsMode": "noVerify"})
	assert.Contains(t, got, model.FieldOriginTLSNote, "noVerify needs a reason")
	assert.Nil(
		t,
		update(map[string]any{"originTlsMode": "noVerify", "originTlsNote": "self-signed"}),
	)
	assert.Nil(t, update(map[string]any{"originTlsMode": "strict"}), "the note stays, harmless")

	assert.Contains(t, update(map[string]any{"hstsMaxAge": -1}), model.FieldHSTSMaxAge)
	assert.Contains(
		t,
		update(map[string]any{"hstsMaxAge": model.HSTSMaxAgeLimit + 1}),
		model.FieldHSTSMaxAge,
	)
	assert.Contains(t, update(map[string]any{"hstsMaxAge": 1.5}), model.FieldHSTSMaxAge)
	assert.Contains(t, update(map[string]any{"hstsIncludeSubdomains": true}), model.FieldHSTSMaxAge,
		"an option without a max-age sends nothing")
	assert.Contains(
		t,
		update(map[string]any{"hstsMaxAge": year, "hstsPreload": true}),
		model.FieldHSTSPreload,
	)
	assert.Contains(t, update(map[string]any{
		"hstsMaxAge":            600,
		"hstsIncludeSubdomains": true,
		"hstsPreload":           true,
	}), model.FieldHSTSPreload)
	assert.Nil(t, update(map[string]any{"hstsMaxAge": year, "hstsIncludeSubdomains": true}))
	// The stored max-age and subdomains count for a write that only turns preload on.
	assert.Nil(t, update(map[string]any{"hstsPreload": true}))
	assert.Nil(
		t,
		update(map[string]any{"hstsMaxAge": 0, "hstsPreload": false}),
		"max-age 0 takes HSTS back",
	)
	assert.Nil(t, update(map[string]any{"httpsRedirect": true}), "the redirect needs nothing else")
}

func TestANewZoneIsCheckedForTLSToo(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	_, err := f.Create(t.Context(), f.who, fields(map[string]any{"originTlsMode": "noVerify"}), nil)
	got := fieldErrorsOf(t, err)
	require.Contains(t, got, model.FieldOriginTLSNote)
	assert.Empty(t, f.records.Log())
}
