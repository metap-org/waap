package zone_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// underDomain puts the zone under test, and as many other zones in the given states, under one
// verified domain, and returns the domain's id.
func (f *fixture) underDomain(others ...string) uuid.UUID {
	domain := uuid.New()
	f.records.Store(model.Domains, domain, map[string]any{
		"apexDomain":         "example.com",
		"verificationStatus": model.VerificationVerified,
		"verificationToken":  "old-token",
	})
	f.store(map[string]any{
		"hostname": "shop.example.com",
		"status":   model.ZoneStatusActive,
		"domainId": domain.String(),
	})
	for _, status := range others {
		f.records.Store(model.Zones, uuid.New(), map[string]any{
			"hostname": uuid.NewString() + ".example.com",
			"status":   status,
			"domainId": domain.String(),
		})
	}
	return domain
}

// quotaWrite is a plan limit that lets the write through.
func (f *fixture) quotaWrite(
	ctx context.Context,
	_ action.Object,
	_ *permission.RequestContext,
	write func(context.Context) error,
) error {
	return write(ctx)
}

func (f *fixture) change(status string) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.ChangeRequests, id, map[string]any{
		"zoneId": f.id.String(),
		"status": status,
	})
	return id
}

// removed stores the zone under test as removed at the given time.
func (f *fixture) removed(at time.Time) {
	f.store(map[string]any{
		"hostname":        f.id.String() + ".removed.invalid",
		"removedHostname": "shop.example.com",
		"removedAt":       at.UTC().Format(standard.TimestampMillis),
		"status":          model.ZoneStatusRemoved,
	})
}

func TestRemoveTakesTheZoneOffAndFreesItsHostname(t *testing.T) {
	f := newFixture(t)
	domain := f.underDomain(model.ZoneStatusRemoved)
	draft, review, published := f.change(model.ChangeDraft), f.change(model.ChangePendingReview),
		f.change(model.ChangePublished)

	out, err := f.Remove(t.Context(), f.who, f.id)
	require.NoError(t, err)

	assert.Equal(t, model.ZoneStatusRemoved, out.Status)
	assert.Equal(t, "shop.example.com", out.Hostname)
	assert.Equal(t, 2, out.CancelledChanges)
	assert.True(t, out.DomainReleased, "the other zone of the apex was removed already")
	assert.NotEmpty(t, out.RestoreUntil)

	stored := f.records.Stored[f.id].Data
	assert.JSONEq(t, `"`+f.id.String()+`.removed.invalid"`, string(stored["hostname"]))
	assert.JSONEq(t, `"shop.example.com"`, string(stored["removedHostname"]))
	assert.Equal(t, "remove", f.records.Writes[0].Action)
	for id, want := range map[uuid.UUID]string{
		draft:     model.ChangeCancelled,
		review:    model.ChangeCancelled,
		published: model.ChangePublished,
	} {
		assert.JSONEq(t, `"`+want+`"`, string(f.records.Stored[id].Data["status"]))
	}
	assert.JSONEq(t, `"unverified"`, string(f.records.Stored[domain].Data["verificationStatus"]))
	assert.NotEqual(t, `"old-token"`, string(f.records.Stored[domain].Data["verificationToken"]))
	assert.Len(t, f.sink.Entries, 1)
}

func TestRemoveKeepsTheDomainOfAnApexStillServed(t *testing.T) {
	f := newFixture(t)
	domain := f.underDomain(model.ZoneStatusPaused)

	out, err := f.Remove(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.False(t, out.DomainReleased)
	assert.JSONEq(t, `"verified"`, string(f.records.Stored[domain].Data["verificationStatus"]))
}

func TestAZoneWithNoDomainHasNoneToRelease(t *testing.T) {
	f := newFixture(t)
	out, err := f.Remove(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.False(t, out.DomainReleased)
	assert.Equal(t, []string{"transition waf.zones"}, f.records.Log())
}

func TestARemovedZoneIsNotChanged(t *testing.T) {
	f := newFixture(t)
	f.removed(time.Now())

	_, err := f.Remove(t.Context(), f.who, f.id)
	wantStatus(t, 409, err)
	f.guards.EXPECT().CheckChange(any1, any1, any1, any1).Return(nil)
	_, err = f.Update(t.Context(), f.who, f.id, 1, fields(map[string]any{"note": "x"}), nil)
	wantStatus(t, 409, err)
	_, err = f.Transition(t.Context(), f.who, f.id, model.ZoneActivate, 1, nil, nil)
	wantStatus(t, 409, err)
	// Nor do the actions that write to it.
	_, err = f.NewOriginKey(t.Context(), f.who, f.id)
	wantStatus(t, 409, err)
	_, err = f.TestOrigin(t.Context(), f.who, f.id)
	wantStatus(t, 409, err)
	wantStatus(t, 409, f.disable(t))
	assert.Empty(t, f.records.Log())
}

func TestRemoveAndRestoreAreNotPlainTransitions(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{model.ZoneRemove, model.ZoneRestore} {
		_, err := f.Transition(t.Context(), f.who, f.id, name, 1, nil, nil)
		wantStatus(t, 400, err)
	}
	assert.Empty(t, f.records.Log())
}

func TestRestoreBringsTheZoneBackAsPending(t *testing.T) {
	f := newFixture(t)
	f.removed(time.Now().Add(-29 * 24 * time.Hour))
	f.quotaAllows()

	out, err := f.Restore(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, zone.RemovedView{
		Status:   model.ZoneStatusPending,
		Hostname: "shop.example.com",
	}, out)
	assert.Equal(t, "restore", f.records.Writes[0].Action)
	stored := f.records.Stored[f.id].Data
	assert.JSONEq(t, `"shop.example.com"`, string(stored["hostname"]))
	assert.JSONEq(t, `null`, string(stored["removedHostname"]))
	assert.JSONEq(t, `null`, string(stored["removedAt"]))
	assert.Len(t, f.sink.Entries, 1)
}

func TestRestoreRefusals(t *testing.T) {
	f := newFixture(t)
	_, err := f.Restore(t.Context(), f.who, f.id)
	wantStatus(t, 409, err) // not removed

	f.removed(time.Now().Add(-31 * 24 * time.Hour))
	_, err = f.Restore(t.Context(), f.who, f.id)
	wantStatus(t, 409, err) // too late

	f.removed(time.Now())
	f.records.Store(model.Zones, uuid.New(), map[string]any{"hostname": "shop.example.com"})
	_, err = f.Restore(t.Context(), f.who, f.id)
	wantStatus(t, 409, err) // its hostname is someone else's now
	assert.Empty(t, f.records.Log())
}

// Every read or write remove and restore make can fail: the action then fails, and nothing it did
// stays (the sink rolls the records back).
func TestRemoveAndRestoreFailures(t *testing.T) {
	for _, run := range []struct {
		name  string
		setup func(*fixture)
		do    func(*fixture) error
	}{
		{"remove", func(f *fixture) {
			f.underDomain()
			f.change(model.ChangeDraft)
		}, func(f *fixture) error {
			_, err := f.Remove(t.Context(), f.who, f.id)
			return err
		}},
		{"restore", func(f *fixture) {
			f.removed(time.Now())
			f.guards.EXPECT().WithinQuota(any1, any1, any1, any1).RunAndReturn(
				f.quotaWrite).Maybe()
		}, func(f *fixture) error {
			_, err := f.Restore(t.Context(), f.who, f.id)
			return err
		}},
	} {
		for n, reached := 1, true; reached; n++ {
			f := newFixture(t)
			run.setup(f)
			f.sink.Records = f.records
			before := len(f.records.Log())
			hit := f.records.FailNth(n)
			err := run.do(f)
			if reached = hit(); reached {
				assert.Error(t, err, "%s, failure %d", run.name, n)
				assert.Len(t, f.records.Log(), before, "%s, failure %d", run.name, n)
			}
		}
		f := newFixture(t)
		run.setup(f)
		f.who.TenantID = "not-a-tenant"
		assert.Error(t, run.do(f), run.name)
	}
}

func TestPurgeDeletesZonesPastTheirRestoreWindow(t *testing.T) {
	f := newFixture(t)
	f.removed(time.Now().Add(-31 * 24 * time.Hour))
	for _, entity := range []string{model.FirewallRules, model.DdosPolicies, model.IPAccessLists} {
		f.records.Store(entity, uuid.New(), map[string]any{"zoneId": f.id.String()})
	}
	other := uuid.New()
	f.records.Store(model.FirewallRules, other, map[string]any{"zoneId": uuid.NewString()})
	scan := uuid.New()
	f.records.Store(model.ScanJobs, scan, map[string]any{"zoneId": f.id.String()})
	recent := uuid.New()
	f.records.Store(model.Zones, recent, map[string]any{
		"status":    model.ZoneStatusRemoved,
		"removedAt": time.Now().UTC().Format(standard.TimestampMillis),
	})

	n, err := f.PurgeRemoved(t.Context(), f.who, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.NotContains(t, f.records.Stored, f.id)
	assert.Contains(t, f.records.Stored, recent, "still restorable")
	assert.Contains(t, f.records.Stored, other, "another zone's rule")
	assert.Contains(t, f.records.Stored, scan, "scans stay")
	assert.Len(t, f.records.Log(), 4)
	assert.Len(t, f.sink.Entries, 1)

	n, err = f.PurgeRemoved(t.Context(), f.who, time.Now())
	require.NoError(t, err)
	assert.Zero(t, n, "nothing left to purge")
}

func TestPurgeFailures(t *testing.T) {
	for n, reached := 1, true; reached; n++ {
		f := newFixture(t)
		f.removed(time.Now().Add(-31 * 24 * time.Hour))
		f.records.Store(model.FirewallRules, uuid.New(), map[string]any{"zoneId": f.id.String()})
		f.sink.Records = f.records
		hit := f.records.FailNth(n)
		_, err := f.PurgeRemoved(t.Context(), f.who, time.Now())
		if reached = hit(); reached {
			assert.Error(t, err, "failure %d", n)
			assert.Contains(t, f.records.Stored, f.id, "failure %d", n)
		}
	}
	f := newFixture(t)
	f.removed(time.Now().Add(-31 * 24 * time.Hour))
	f.who.TenantID = "not-a-tenant"
	_, err := f.PurgeRemoved(t.Context(), f.who, time.Now())
	assert.Error(t, err)
}
