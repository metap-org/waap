package domain_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/domain"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// proves is what the outside world answers to the ownership check.
func (f *fixture) proves(proven bool, err error) {
	f.net.EXPECT().
		CheckOwnership(any1, "dnsTxt", "example.com", "", "tok").
		Return(proven, map[string]any{}, err)
}

func (f *fixture) verify(t *testing.T) (domain.Verification, error) {
	return f.Verify(t.Context(), f.who, f.id, domain.VerifyInput{})
}

func TestVerifyMarksTheDomainAndItsZones(t *testing.T) {
	f := newFixture(t)
	f.proves(true, nil)
	got, err := f.verify(t)
	require.NoError(t, err)
	assert.True(t, got.OwnershipVerified)
	assert.Equal(
		t,
		[]string{"update waf.domains", "update waf.zones", "update waf.zones"},
		f.records.Log(),
	)
	assert.Equal(t, "verified", f.records.Written(model.Zones)["verificationStatus"])
	require.Len(t, f.sink.Entries, 1)
}

func TestVerifyWritesNothingWithoutProof(t *testing.T) {
	f := newFixture(t)
	f.proves(false, nil)
	got, err := f.verify(t)
	require.NoError(t, err)
	assert.False(t, got.OwnershipVerified)
	assert.Empty(t, f.records.Log())
}

// A zone that cannot be updated does not undo the proof of the domain.
func TestVerifyStandsWhenAZoneCannotFollow(t *testing.T) {
	for _, breakIt := range []func(*fixture){
		func(f *fixture) { f.records.FailReads("list", model.Zones) },
		func(f *fixture) { f.records.FailWrites(model.Zones) },
	} {
		f := newFixture(t)
		f.proves(true, nil)
		breakIt(f)
		got, err := f.verify(t)
		require.NoError(t, err)
		assert.True(t, got.OwnershipVerified)
	}
}

func TestVerifyFailures(t *testing.T) {
	for name, arrange := range map[string]func(*fixture){
		"domain cannot be read": func(f *fixture) { f.records.FailReads("get", model.Domains) },
		"network":               func(f *fixture) { f.proves(false, actiontest.ErrDown) },
		"domain cannot be written": func(f *fixture) {
			f.proves(true, nil)
			f.records.FailWrites(model.Domains)
		},
		"caller without a tenant": func(f *fixture) {
			f.proves(true, nil)
			f.who.TenantID = "x"
		},
	} {
		f := newFixture(t)
		arrange(f)
		_, err := f.verify(t)
		assert.Error(t, err, name)
		assert.Empty(t, f.sink.Entries, name)
	}
}

func TestVerifyNeedsAnApexDomain(t *testing.T) {
	f := newFixture(t)
	f.records.Stored[f.id] = action.Record{
		ID:      f.id,
		Entity:  model.Domains,
		Version: 1,
	}
	_, err := f.verify(t)
	assert.Equal(t, 400, actiontest.Status(err))
}
