package zone_test

import (
	"testing"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func answer(reachable bool, status int) map[string]any {
	return map[string]any{
		"reachable": reachable,
		"status":    status,
	}
}

// probes answers a probe without the key with plain, and one with the key with keyed.
func (f *fixture) probes(plain, keyed map[string]any) {
	f.net.EXPECT().
		ProbeOrigin(any1, mock.MatchedBy(func(s netcheck.OriginSpec) bool { return s.AuthKey == "" })).
		Return(plain).Maybe()
	f.net.EXPECT().
		ProbeOrigin(any1, mock.MatchedBy(func(s netcheck.OriginSpec) bool { return s.AuthKey == "k-a" })).
		Return(keyed).Maybe()
}

func (f *fixture) withKey() {
	f.store(map[string]any{
		"hostname":               "shop.example.com",
		"originAddress":          "203.0.113.7",
		model.FieldOriginKeyA:    "k-a",
		model.FieldOriginKeySlot: model.OriginKeySlotA,
	})
}

func TestTheOriginLockIsJudgedFromOutsideTheEdge(t *testing.T) {
	for name, c := range map[string]struct {
		key          bool
		plain, keyed map[string]any
		want         string
	}{
		"answers anyone":            {false, answer(true, 200), nil, model.OriginLockExposed},
		"a 404 is still an answer":  {true, answer(true, 404), nil, model.OriginLockExposed},
		"locked to the edge's IPs":  {false, answer(false, 0), nil, model.OriginLockLocked},
		"refuses without the key":   {true, answer(true, 403), answer(true, 200), model.OriginLockLocked},
		"refuses the edge too":      {true, answer(true, 401), answer(true, 403), model.OriginLockEdgeRefused},
		"down for the edge as well": {true, answer(false, 0), answer(false, 0), model.OriginLockEdgeRefused},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if c.key {
				f.withKey()
			}
			f.probes(c.plain, c.keyed)

			view, err := f.CheckOriginLock(t.Context(), f.who, f.id)
			require.NoError(t, err)
			assert.Equal(t, c.want, view.State)
			written := f.records.Written(model.Zones)
			assert.Equal(t, c.want, written[model.FieldOriginLock])
			assert.NotEmpty(t, written[model.FieldOriginLockCheckedAt])
			assert.Nil(t, written[model.FieldOriginLockNote])
		})
	}
}

func TestAnOriginLockCheckNeedsAnOrigin(t *testing.T) {
	f := newFixture(t)
	f.store(map[string]any{"hostname": "shop.example.com"})
	_, err := f.CheckOriginLock(t.Context(), f.who, f.id)
	assert.Equal(t, 400, actiontest.Status(err))

	f = newFixture(t)
	f.records.FailReads("get", model.Zones)
	_, err = f.CheckOriginLock(t.Context(), f.who, f.id)
	assert.ErrorIs(t, err, actiontest.ErrDown)

	f = newFixture(t)
	f.store(map[string]any{
		"originAddress":          "203.0.113.7",
		"originHostHeader":       "origin.example.com",
		model.FieldOriginKeySlot: "c",
	})
	f.net.EXPECT().ProbeOrigin(any1, mock.MatchedBy(func(s netcheck.OriginSpec) bool {
		return s.HostHeader == "origin.example.com" && s.AuthKey == ""
	})).Return(answer(false, 0))
	view, err := f.CheckOriginLock(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, model.OriginLockLocked, view.State, "an unknown slot holds no key")
}

func TestSkippingTheOriginLockNeedsAReason(t *testing.T) {
	f := newFixture(t)
	for _, note := range []string{"", "   ", string(make([]byte, 501))} {
		_, err := f.SkipOriginLock(t.Context(), f.who, f.id, zoneSkip(note))
		assert.Equal(t, 422, actiontest.Status(err))
	}

	view, err := f.SkipOriginLock(t.Context(), f.who, f.id, zoneSkip("  shared hosting  "))
	require.NoError(t, err)
	assert.Equal(t, model.OriginLockSkipped, view.State)
	written := f.records.Written(model.Zones)
	assert.Equal(t, "shared hosting", written[model.FieldOriginLockNote])
	assert.Equal(t, model.OriginLockSkipped, written[model.FieldOriginLock])

	f.records.FailReads("get", model.Zones)
	_, err = f.SkipOriginLock(t.Context(), f.who, f.id, zoneSkip("x"))
	assert.ErrorIs(t, err, actiontest.ErrDown)
}

func TestTheOriginLockGuideIsTheNetworksSettings(t *testing.T) {
	f := newFixture(t)
	f.net.EXPECT().LockGuide().Return(netcheck.LockGuide{Header: model.HeaderOriginAuth})
	guide, err := f.OriginLockGuide(t.Context(), f.who)
	require.NoError(t, err)
	assert.Equal(t, model.HeaderOriginAuth, guide.Header)
}

func zoneSkip(note string) zone.SkipOriginLockInput {
	return zone.SkipOriginLockInput{Note: note}
}
