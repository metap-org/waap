// Layer: APP · service. Alert policies of kind enforcementPending (ADR-0053, D10): a weekly
// reminder for a zone that still only logs what its rules would block.

package alerting

import (
	"context"
	"fmt"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

const (
	// pendingAfter is how long a zone or a rule may hold back before it is reminded about (OG3).
	pendingAfter = 7 * 24 * time.Hour
	// remindEvery is how often a zone is reminded about while it stays pending.
	remindEvery = 7 * 24 * time.Hour
)

// pendingZone is an active zone that holds back: it monitors, or some of its rules are log only,
// for longer than pendingAfter.
type pendingZone struct {
	id       string
	hostname string
	monitor  bool
	since    time.Time
	logOnly  int
}

// evaluateEnforcement reminds, once a week per zone and policy, about each active zone that has
// held back for more than a week: in monitor since then, or with rules in log only since then.
func (s Service) evaluateEnforcement(
	ctx context.Context,
	rc *permission.RequestContext,
	policies []action.Record,
	now time.Time,
) ([]map[string]any, int, error) {
	pending, err := s.pendingEnforcement(ctx, rc, now)
	if err != nil {
		return nil, 0, err
	}
	fired := make([]map[string]any, 0)
	suppressed := 0
	for _, policy := range policies {
		for _, zone := range pending {
			alerted, err := s.alertedSince(ctx, rc, policy.ID, zone.id, now.Add(-remindEvery))
			if err != nil {
				return nil, 0, err
			}
			if alerted {
				suppressed++
				continue
			}
			payload := map[string]any{
				"policy":             strField(policy, model.FieldName),
				model.FieldAlertKind: model.AlertKindEnforcementPending,
				model.FieldZoneID:    zone.id,
				"zone":               zone.hostname,
				"monitoring":         zone.monitor,
				"logOnlyRules":       zone.logOnly,
				"since":              zone.since.Format(time.RFC3339),
				"days":               int64(now.Sub(zone.since).Hours() / 24),
			}
			sent, err := s.send(ctx, rc, policy, zone.id, payload)
			if err != nil {
				return nil, 0, err
			}
			fired = append(fired, map[string]any{
				"notificationId":  sent.id,
				"policyId":        policy.ID,
				model.FieldZoneID: zone.id,
				"delivered":       sent.delivered,
				"detail":          sent.detail,
			})
		}
	}
	return fired, suppressed, nil
}

// pendingEnforcement lists the active zones that have held back for more than pendingAfter. A
// zone in monitor from before its date was kept counts from its creation.
func (s Service) pendingEnforcement(
	ctx context.Context,
	rc *permission.RequestContext,
	now time.Time,
) ([]pendingZone, error) {
	cutoff := now.Add(-pendingAfter)
	zones, err := s.every(ctx, rc, model.Zones,
		[][2]string{{model.FieldStatus, model.ZoneStatusActive}}, model.DefaultMaxListLimit)
	if err != nil {
		return nil, err
	}
	rules, err := s.every(ctx, rc, model.FirewallRules,
		[][2]string{{model.FieldRuleMode, model.RuleModeLogOnly}}, model.LargeMaxListLimit)
	if err != nil {
		return nil, err
	}
	// The oldest log-only rule of each zone, and how many it has, counting rules held back long
	// enough only.
	oldest := map[string]time.Time{}
	count := map[string]int{}
	for _, rule := range rules {
		at, ok := timeField(rule, model.FieldLogOnlySince)
		if !ok || at.After(cutoff) {
			continue
		}
		zone := strField(rule, model.FieldZoneID)
		count[zone]++
		if o, seen := oldest[zone]; !seen || at.Before(o) {
			oldest[zone] = at
		}
	}
	var out []pendingZone
	for _, zone := range zones {
		id := zone.ID.String()
		p := pendingZone{
			id:       id,
			hostname: strField(zone, model.FieldHostname),
			logOnly:  count[id],
		}
		if strField(zone, model.FieldProtectionMode) != model.ProtectionEnforce {
			since, ok := timeField(zone, model.FieldMonitorSince)
			if !ok {
				since = zone.CreatedAt
			}
			if !since.After(cutoff) {
				p.monitor, p.since = true, since
			}
		}
		if at, ok := oldest[id]; ok && (p.since.IsZero() || at.Before(p.since)) {
			p.since = at
		}
		if p.monitor || p.logOnly > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// maxPages bounds one pass over an entity: maxPages pages of its list view's largest page.
const maxPages = 100

// every reads every record of entity matching filters, page by page.
func (s Service) every(
	ctx context.Context,
	rc *permission.RequestContext,
	entity string,
	filters [][2]string,
	page int64,
) ([]action.Record, error) {
	var out []action.Record
	var cursor *string
	for range maxPages {
		res, err := s.Records.List(ctx, entity, query.ListInput{
			Limit:   page,
			Filters: filters,
			Cursor:  cursor,
		}, rc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entity, err)
		}
		out = append(out, res.Data...)
		if res.Page.NextCursor == nil {
			break
		}
		cursor = res.Page.NextCursor
	}
	return out, nil
}

// timeField reads a datetime field, written by metap in RFC 3339.
func timeField(record action.Record, field string) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, strField(record, field))
	return at, err == nil
}
