package cdn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/cdn"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// events answers the per-address aggregate from counts, and remembers what it was asked.
type events struct {
	*actiontest.Records
	counts map[string]int
	raw    []json.RawMessage
	err    error
	asked  query.AggregateSpec
}

var _ action.Backend = (*events)(nil)

func (e *events) Aggregate(
	_ context.Context,
	_ string,
	spec query.AggregateSpec,
	_ *permission.RequestContext,
) ([]json.RawMessage, error) {
	e.asked = spec
	if e.err != nil {
		return nil, e.err
	}
	out := append([]json.RawMessage(nil), e.raw...)
	for addr, n := range e.counts {
		out = append(out, json.RawMessage(fmt.Sprintf(`{"group":%q,"count":%d}`, addr, n)))
	}
	return out, nil
}

func checker(t *testing.T, zone map[string]any) (cdn.Checker, *events, uuid.UUID) {
	t.Helper()
	presets, err := cdn.Parse([]byte(good))
	require.NoError(t, err)
	e := &events{Records: &actiontest.Records{}}
	id := uuid.New()
	e.Store(model.Zones, id, zone)
	return cdn.Checker{
		Records: e,
		Presets: presets,
		Now:     func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) },
	}, e, id
}

func behindCloudflare() map[string]any {
	return map[string]any{
		"clientIpSource": "cdn",
		"cdnProvider":    "cloudflare",
		"trustedRanges":  []string{"198.51.100.0/24"},
	}
}

func TestTheCheckSaysWhetherTheHeaderIsRead(t *testing.T) {
	who := actiontest.Caller("admin")
	c, e, id := checker(t, behindCloudflare())

	// Visitors' addresses: the header is read.
	e.counts = map[string]int{"203.0.113.5": 80, "173.245.48.9": 20}
	got, err := c.Check(t.Context(), who, id)
	require.NoError(t, err)
	assert.Equal(t, cdn.VerdictOK, got.Verdict)
	assert.Equal(t, 100, got.Events)
	assert.Equal(t, 20, got.FromCDN)
	assert.InDelta(t, 0.2, got.Share, 1e-9)
	assert.Equal(t, 3, got.Ranges, "the provider's two ranges and the zone's own")
	assert.Equal(t, map[string]string{"zoneId": id.String()}, e.asked.Filters)
	assert.Equal(t, "2026-12-22T12:00:00Z", *e.asked.Since)

	// The CDN's own addresses, in the provider's and in the zone's ranges: not read.
	e.counts = map[string]int{"173.245.48.9": 50, "198.51.100.7": 40, "203.0.113.5": 10, "junk": 5}
	got, err = c.Check(t.Context(), who, id)
	require.NoError(t, err)
	assert.Equal(t, cdn.VerdictHeaderNotRead, got.Verdict)

	e.counts = nil
	got, err = c.Check(t.Context(), who, id)
	require.NoError(t, err)
	assert.Equal(t, cdn.VerdictNoEvents, got.Verdict)

	e.err = action.Forbidden("request data")
	got, err = c.Check(t.Context(), who, id)
	require.NoError(t, err)
	assert.Equal(t, cdn.VerdictUnknown, got.Verdict, "the caller may not see addresses")
}

func TestAZoneReachedDirectlyHasNothingToCheck(t *testing.T) {
	c, _, id := checker(t, map[string]any{"clientIpSource": "direct"})
	got, err := c.Check(t.Context(), actiontest.Caller("admin"), id)
	require.NoError(t, err)
	assert.Equal(t, cdn.VerdictDirect, got.Verdict)
}

func TestCheckFailures(t *testing.T) {
	who := actiontest.Caller("admin")
	c, e, id := checker(t, behindCloudflare())
	e.err = errors.New("analytics is down")
	_, err := c.Check(t.Context(), who, id)
	assert.Error(t, err)

	e.err, e.raw = nil, []json.RawMessage{json.RawMessage(`[]`)}
	_, err = c.Check(t.Context(), who, id)
	assert.Error(t, err)

	_, err = c.Check(t.Context(), who, uuid.New())
	assert.Equal(t, 404, actiontest.Status(err))

	c.Now = nil
	e.raw = nil
	_, err = c.Check(t.Context(), who, id)
	require.NoError(t, err, "the clock defaults to now")
}

func TestOddRangesAreSkipped(t *testing.T) {
	zone := behindCloudflare()
	zone["trustedRanges"] = []string{"198.51.100.7", "nope", "nope/24"}
	c, e, id := checker(t, zone)
	e.counts = map[string]int{"198.51.100.7": 9, "203.0.113.5": 1}
	got, err := c.Check(t.Context(), actiontest.Caller("admin"), id)
	require.NoError(t, err)
	assert.Equal(t, 3, got.Ranges, "two of the provider's and one address of the zone's")
	assert.Equal(t, 9, got.FromCDN)
}
