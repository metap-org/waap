package guard_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRecordsCannotClaimWhatTheServerDecides(t *testing.T) {
	for _, tc := range []struct {
		entity, field string
		value         any
		status        int
	}{
		{model.Zones, "verificationStatus", "verified", 422},
		{model.Zones, "verificationStatus", "unverified", 200},
		{model.Zones, "hasConfig", true, 422},
		{model.Zones, "hasConfig", false, 200},
		{model.Zones, "underAttackUntil", "2030-01-01T00:00:00Z", 422},
		{model.Zones, "underAttackUntil", nil, 200},
		{model.Zones, "transferCodeHash", "abc", 422},
		{model.Zones, "transferredAt", nil, 200},
		{model.Domains, "verificationStatus", nil, 200},
	} {
		_, err := guard.RefuseOwnershipClaims(tc.entity, obj(map[string]any{tc.field: tc.value}))
		assert.Equal(
			t,
			tc.status,
			actiontest.Status(err),
			"%s.%s=%v",
			tc.entity,
			tc.field,
			tc.value,
		)
	}
	// A zone drops the status; a domain gets the server's.
	zone, err := guard.RefuseOwnershipClaims(
		model.Zones,
		obj(map[string]any{"verificationStatus": "unverified"}),
	)
	require.NoError(t, err)
	assert.Empty(t, zone)
	domain, err := guard.RefuseOwnershipClaims(model.Domains, nil)
	require.NoError(t, err)
	assert.Contains(t, string(domain[model.FieldVerificationToken]), "waf-verify-")
}

func TestChangesCannotMoveWhatProvesOwnership(t *testing.T) {
	for _, tc := range []struct {
		entity, field string
		value         any
		status        int
	}{
		{model.Zones, "name", "n", 200},
		{model.Zones, "hostname", "api.example.com", 200},
		{model.Zones, "hostname", "www.other.org", 422},
		{model.Zones, "hostname", 7, 422},
		{model.Zones, "verificationStatus", "unverified", 200}, // was absent
		{model.Zones, "verificationStatus", "verified", 422},
		{model.Zones, "hasConfig", false, 200}, // was absent
		{model.Zones, "hasConfig", true, 422},
		{model.Zones, "underAttackUntil", "2030-01-01T00:00:00Z", 422},
		{model.Zones, "transferOfferedBy", "me", 422},
		{model.Zones, "zoneGroupId", "00000000-0000-0000-0000-000000000001", 422},
		{model.Zones, "zoneGroupId", nil, 200}, // is in none
		{model.Zones, "domainId", "other", 422},
		{model.Zones, "domainId", map[string]any{"a": 1}, 422},
		{model.Zones, "onboardingReminders", 0, 200}, // never reminded
		{model.Zones, "onboardingReminders", nil, 200},
		{model.Zones, "onboardingReminders", 3, 422},
		{model.Zones, "onboardingRemindedAt", "2030-01-01T00:00:00Z", 422},
		{model.Domains, "verificationToken", "tok", 200}, // unchanged
		{model.Domains, "apexDomain", "other.org", 422},
	} {
		f := newFixture()
		id := f.zone
		if tc.entity == model.Domains {
			id = f.domain
		}
		err := guard.CheckOwnership(
			t.Context(),
			f.records,
			tc.entity,
			id,
			obj(map[string]any{tc.field: tc.value}),
			f.who,
		)
		assert.Equal(
			t,
			tc.status,
			actiontest.Status(err),
			"%s.%s=%v",
			tc.entity,
			tc.field,
			tc.value,
		)
	}
}

func TestOwnershipReportsWhatItCannotRead(t *testing.T) {
	f := newFixture()
	f.records.FailReads("get", model.Domains)
	claim := obj(map[string]any{"apexDomain": "other.org"})
	assert.ErrorIs(
		t,
		guard.DomainChecks{Records: f.records}.CheckChange(t.Context(), f.domain, claim, f.who),
		actiontest.ErrDown,
	)
	f.records.FailReads("get", model.Zones)
	claim = obj(map[string]any{"hostname": "x.test"})
	assert.ErrorIs(
		t,
		guard.ZoneChecks{Records: f.records}.CheckChange(t.Context(), f.zone, claim, f.who),
		actiontest.ErrDown,
	)
}

// Stored or sent text that is not JSON is never "the same value".
func TestUnreadableValuesCountAsChanged(t *testing.T) {
	f := newFixture()
	bad := obj(nil)
	bad[model.FieldDomainID] = []byte("{")
	assert.Equal(
		t,
		422,
		actiontest.Status(
			guard.CheckOwnership(t.Context(), f.records, model.Zones, f.zone, bad, f.who),
		),
	)
	bad[model.FieldDomainID] = []byte("{")
	assert.Equal(
		t,
		422,
		actiontest.Status(
			guard.CheckOwnership(t.Context(), f.records, model.Zones, f.zone, bad, f.who),
		),
	)
	f.records.Stored[f.zone].Data[model.FieldDomainID] = []byte("{")
	next := obj(map[string]any{"domainId": "x"})
	assert.Equal(
		t,
		422,
		actiontest.Status(
			guard.CheckOwnership(t.Context(), f.records, model.Zones, f.zone, next, f.who),
		),
	)
}

// Objects and lists are never compared: sending one is a change.
func TestStructuredValuesCountAsChanged(t *testing.T) {
	f := newFixture()
	f.records.Stored[f.zone].Data[model.FieldDomainID] = []byte(`{"a":1}`)
	same := obj(map[string]any{"domainId": map[string]any{"a": 1}})
	assert.Equal(
		t,
		422,
		actiontest.Status(
			guard.CheckOwnership(t.Context(), f.records, model.Zones, f.zone, same, f.who),
		),
	)
}
