package alerting_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) enforcementPolicy() uuid.UUID {
	id := uuid.New()
	f.records.Store(model.AlertPolicies, id, map[string]any{
		"name":           "still logging",
		"enabled":        true,
		"kind":           model.AlertKindEnforcementPending,
		"thresholdCount": 1,
		"windowMinutes":  1,
		"channels":       map[string]string{"email": "ops@b.test"},
	})
	return id
}

func daysAgo(n int) string {
	return time.Now().UTC().Add(-time.Duration(n) * 24 * time.Hour).Format(time.RFC3339)
}

// createdAt dates a stored record (the test double stamps the real clock).
func (f *fixture) createdAt(id uuid.UUID, at time.Time) {
	rec := f.records.Stored[id]
	rec.CreatedAt = at
	f.records.Stored[id] = rec
}

func TestAZoneStillLoggingAfterAWeekIsRemindedWeekly(t *testing.T) {
	f := newFixture(t)
	f.enforcementPolicy()
	monitoring, legacy, young, enforcing, paused := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.records.Store(model.Zones, monitoring, map[string]any{
		"status":         "active",
		"protectionMode": "monitor",
		"monitorSince":   daysAgo(10),
	})
	// In monitor from before the date was kept: counted from its creation.
	f.records.Store(
		model.Zones,
		legacy,
		map[string]any{"status": "active", "protectionMode": "monitor"},
	)
	f.createdAt(legacy, time.Now().Add(-30*24*time.Hour))
	f.records.Store(model.Zones, young, map[string]any{
		"status":         "active",
		"protectionMode": "monitor",
		"monitorSince":   daysAgo(2),
	})
	f.records.Store(
		model.Zones,
		enforcing,
		map[string]any{"status": "active", "protectionMode": "enforce"},
	)
	f.records.Store(
		model.Zones,
		paused,
		map[string]any{"status": "paused", "protectionMode": "monitor"},
	)
	// The enforcing zone has an old log-only rule and a young one; the young zone an old one too.
	for _, r := range []struct {
		zone uuid.UUID
		days int
	}{{enforcing, 9}, {enforcing, 1}, {young, 8}} {
		f.records.Store(model.FirewallRules, uuid.New(), map[string]any{
			"zoneId":       r.zone.String(),
			"mode":         "logOnly",
			"logOnlySince": daysAgo(r.days),
		})
	}
	f.records.Store(
		model.FirewallRules,
		uuid.New(),
		map[string]any{"zoneId": enforcing.String(), "mode": "logOnly"},
	)
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Times(4)

	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	fired := out["fired"].([]map[string]any)
	zones := map[string]bool{}
	for _, n := range fired {
		zones[n["zoneId"].(string)] = true
	}
	assert.Equal(t, map[string]bool{
		monitoring.String(): true,
		legacy.String():     true,
		enforcing.String():  true,
		young.String():      true, // its zone monitors 2 days, but a rule has logged 8
	}, zones)

	again, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Empty(t, again["fired"], "once a week")
	assert.Equal(t, 4, again["suppressed"])
}

// paged serves every list in pages of one, as a real list view caps its page.
type paged struct{ *actiontest.Records }

func (p paged) List(
	ctx context.Context,
	entity string,
	in query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	in.Limit = 0
	res, err := p.Records.List(ctx, entity, in, rc)
	if err != nil || entity == model.AlertNotifications || entity == model.AlertPolicies {
		return res, err
	}
	skip := 0
	if in.Cursor != nil {
		skip = int((*in.Cursor)[0] - '0')
	}
	res.Data = res.Data[skip:]
	if len(res.Data) > 1 {
		next := string(rune('0' + skip + 1))
		res.Page.NextCursor = &next
		res.Data = res.Data[:1]
	}
	return res, nil
}

func TestEveryPageIsRead(t *testing.T) {
	f := newFixture(t)
	f.Records = paged{f.records}
	f.enforcementPolicy()
	for range 3 {
		f.records.Store(model.Zones, uuid.New(), map[string]any{
			"status":         "active",
			"protectionMode": "monitor",
			"monitorSince":   daysAgo(10),
		})
	}
	f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Times(3)
	out, err := f.Evaluate(t.Context(), f.who)
	require.NoError(t, err)
	assert.Len(t, out["fired"], 3)
}

func TestEnforcementReminderFailures(t *testing.T) {
	for name, breakIt := range map[string]func(*fixture){
		"zones":         func(f *fixture) { f.records.FailReads("list", model.Zones) },
		"rules":         func(f *fixture) { f.records.FailReads("list", model.FirewallRules) },
		"notifications": func(f *fixture) { f.records.FailReads("list", model.AlertNotifications) },
		"send":          func(f *fixture) { f.records.FailWrites(model.AlertNotifications) },
	} {
		f := newFixture(t)
		f.enforcementPolicy()
		f.records.Store(model.Zones, uuid.New(), map[string]any{
			"status":         "active",
			"protectionMode": "monitor",
			"monitorSince":   daysAgo(10),
		})
		f.sender.EXPECT().Deliver(any1, any1, any1).Return(true, "").Maybe()
		breakIt(f)
		_, err := f.Evaluate(t.Context(), f.who)
		assert.Error(t, err, name)
	}
}
