// Layer: APP · service. Does the edge read the zone's CDN header (ADR-0054, D9)?

package cdn

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

const (
	// checkWindow is how far back the check reads events.
	checkWindow = 24 * time.Hour
	// checkAddresses is how many of the busiest addresses it reads.
	checkAddresses = 500
	// notReadShare: when at least this share of events still carries a CDN address, the header is
	// not being read (wrong header, or ranges missing).
	notReadShare = 0.5
)

// Verdicts of the check.
const (
	VerdictDirect        = "direct"        // the zone is reached directly: nothing to check
	VerdictNoEvents      = "noEvents"      // no event in the window to judge by
	VerdictOK            = "ok"            // events carry visitors' addresses
	VerdictHeaderNotRead = "headerNotRead" // events still carry the CDN's addresses
	VerdictUnknown       = "unknown"       // the caller may not see addresses
)

// Checker answers clientIpCheck: Records is the record backend REST serves (it holds the events,
// with request data hidden from a caller who may not see it).
type Checker struct {
	Records action.Backend
	Presets Presets
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// CheckResult is what the action answers.
type CheckResult struct {
	Verdict string `json:"verdict"`
	// Events and FromCDN count the events of the busiest addresses in the last 24 hours, and those
	// of them whose address is one of the zone's CDN ranges.
	Events  int     `json:"events"`
	FromCDN int     `json:"fromCdn"`
	Share   float64 `json:"share"`
	Ranges  int     `json:"ranges"`
}

// Check is the action clientIpCheck.
func (c Checker) Check(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (CheckResult, error) {
	got, err := c.Records.Get(ctx, model.Zones, id, who)
	if err != nil {
		return CheckResult{}, err
	}
	zone := got.Record.Data
	if source, _ := jx.AsString(zone[model.FieldClientIPSource]); source != model.ClientIPCDN {
		return CheckResult{Verdict: VerdictDirect}, nil
	}
	ranges := c.ranges(zone)
	out := CheckResult{Ranges: len(ranges)}
	rows, err := c.busiest(ctx, who, id)
	if e, ok := action.AsError(err); ok && e.Status == http.StatusForbidden {
		out.Verdict = VerdictUnknown
		return out, nil
	}
	if err != nil {
		return CheckResult{}, err
	}
	for _, row := range rows {
		out.Events += row.Count
		if addr, err := netip.ParseAddr(row.Group); err == nil && within(ranges, addr) {
			out.FromCDN += row.Count
		}
	}
	switch {
	case out.Events == 0:
		out.Verdict = VerdictNoEvents
	default:
		out.Share = float64(out.FromCDN) / float64(out.Events)
		out.Verdict = VerdictOK
		if out.Share >= notReadShare {
			out.Verdict = VerdictHeaderNotRead
		}
	}
	return out, nil
}

// ranges are the zone's CDN ranges as the control plane compiles them: the provider's, then its own.
func (c Checker) ranges(zone action.Object) []netip.Prefix {
	provider, _ := jx.AsString(zone[model.FieldCDNProvider])
	preset, _ := c.Presets.CDNPreset(provider)
	var own []string
	if raw, ok := zone[model.FieldTrustedRanges]; ok {
		_ = json.Unmarshal(raw, &own) // checked on write: a list of strings
	}
	var out []netip.Prefix
	for _, raw := range append(append([]string(nil), preset.Ranges...), own...) {
		if p, ok := prefixOf(raw); ok {
			out = append(out, p)
		}
	}
	return out
}

type addressCount struct {
	Group string `json:"group"`
	Count int    `json:"count"`
}

// busiest counts the zone's events per address over the window, most first.
func (c Checker) busiest(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
) ([]addressCount, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	since := now().Add(-checkWindow).UTC().Format(time.RFC3339)
	field, timeField, limit := model.FieldSourceIP, model.FieldOccurredAt, int64(checkAddresses)
	raw, err := c.Records.Aggregate(ctx, model.SecurityEvents, query.AggregateSpec{
		GroupBy:   &field,
		TimeField: &timeField,
		Since:     &since,
		Filters:   map[string]string{model.FieldZoneID: zoneID.String()},
		Limit:     &limit,
	}, who)
	if err != nil {
		return nil, err
	}
	rows := make([]addressCount, 0, len(raw))
	for _, r := range raw {
		var row addressCount
		if err := json.Unmarshal(r, &row); err != nil {
			return nil, fmt.Errorf("cdn: an aggregate row: %w", err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func prefixOf(raw string) (netip.Prefix, bool) {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "/") {
		p, err := netip.ParsePrefix(raw)
		return p.Masked(), err == nil
	}
	a, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), true
}

func within(ranges []netip.Prefix, addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range ranges {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
