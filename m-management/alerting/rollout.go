// Layer: APP · service. Alert policies of kind rolloutStalled (UC-47).

package alerting

import (
	"context"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

// defaultRolloutWaitMinutes is how long a rolloutStalled policy lets a version take to reach every
// edge node when it says nothing.
const defaultRolloutWaitMinutes = 10

// rolloutScanLimit is how many of the newest config versions one evaluation reads.
const rolloutScanLimit = 500

// pendingVersion is a zone's newest config version that no edge node set has run everywhere yet.
type pendingVersion struct {
	zoneID      string
	number      int64
	publishedAt time.Time
}

// evaluateRollouts alerts, once per version, for each zone whose newest config version has waited
// longer than the policy allows to run on every live edge node (the control plane writes
// rolledOutAt when it does).
func (s Service) evaluateRollouts(
	ctx context.Context,
	rc *permission.RequestContext,
	policies []action.Record,
	now time.Time,
) ([]map[string]any, int, error) {
	pending, err := s.pendingRollouts(ctx, rc)
	if err != nil {
		return nil, 0, err
	}
	fired := make([]map[string]any, 0)
	suppressed := 0
	for _, policy := range policies {
		wait, ok := jsonAsInt(policy.Data[model.FieldWindowMinutes])
		if !ok || wait <= 0 {
			wait = defaultRolloutWaitMinutes
		}
		for _, version := range pending {
			waited := now.Sub(version.publishedAt)
			if waited < time.Duration(wait)*time.Minute {
				continue
			}
			// Once per version: a notification since it was published covers it.
			alerted, err := s.alertedSince(ctx, rc, policy.ID, version.zoneID,
				version.publishedAt)
			if err != nil {
				return nil, 0, err
			}
			if alerted {
				suppressed++
				continue
			}
			payload := map[string]any{
				"policy":               strField(policy, model.FieldName),
				model.FieldAlertKind:   model.AlertKindRolloutStalled,
				model.FieldZoneID:      version.zoneID,
				"configVersion":        version.number,
				model.FieldPublishedAt: version.publishedAt.Format(time.RFC3339),
				"waitedMinutes":        int64(waited.Minutes()),
			}
			sent, err := s.send(ctx, rc, policy, version.zoneID, payload)
			if err != nil {
				return nil, 0, err
			}
			fired = append(fired, map[string]any{
				"notificationId":  sent.id,
				"policyId":        policy.ID,
				model.FieldZoneID: version.zoneID,
				"configVersion":   version.number,
				"delivered":       sent.delivered,
				"detail":          sent.detail,
			})
		}
	}
	return fired, suppressed, nil
}

// pendingRollouts is, for each zone among the newest config versions, its newest version when that
// one has no rolledOutAt. When none of the versions read has one, no edge node is reporting (the
// fleet runs an edge without status reports, or none at all): every version would look stalled,
// so nothing is.
func (s Service) pendingRollouts(
	ctx context.Context,
	rc *permission.RequestContext,
) ([]pendingVersion, error) {
	newest := "-" + model.FieldPublishedAt
	result, err := s.Records.List(ctx, model.ConfigVersions, query.ListInput{
		Limit: rolloutScanLimit,
		Sort:  &newest,
	}, rc)
	if err != nil {
		return nil, err
	}
	reporting := false
	seen := map[string]bool{}
	var pending []pendingVersion
	for _, version := range result.Data {
		if strField(version, model.FieldRolledOutAt) != "" {
			reporting = true
		}
		zone := strField(version, model.FieldZoneID)
		if seen[zone] {
			continue
		}
		seen[zone] = true
		if strField(version, model.FieldRolledOutAt) != "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, strField(version, model.FieldPublishedAt))
		if err != nil {
			continue
		}
		number, _ := jsonAsInt(version.Data[model.FieldVersion])
		pending = append(pending, pendingVersion{
			zoneID:      zone,
			number:      number,
			publishedAt: at,
		})
	}
	if !reporting {
		return nil, nil
	}
	return pending, nil
}
