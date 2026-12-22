// Layer: APP · service. Alert policies over the event stream (actions evaluate, test).

package alerting

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

// Evaluate is the action waf.alert_policies.evaluate — every enabled AlertPolicy, evaluated against
// the recent event stream, counted PER ZONE (never summed across zones).
func (s Service) Evaluate(
	ctx context.Context,
	rc *permission.RequestContext,
) (map[string]any, error) {
	policies, err := listRecords(
		ctx,
		s.Records,
		model.AlertPolicies,
		[][2]string{{model.FieldEnabled, "true"}},
		recordScanLimit,
		rc,
	)
	if err != nil {
		return nil, err
	}
	var eventPolicies, rolloutPolicies, enforcementPolicies []action.Record
	for _, policy := range policies {
		switch strField(policy, model.FieldAlertKind) {
		case model.AlertKindRolloutStalled:
			rolloutPolicies = append(rolloutPolicies, policy)
		case model.AlertKindEnforcementPending:
			enforcementPolicies = append(enforcementPolicies, policy)
		default:
			eventPolicies = append(eventPolicies, policy)
		}
	}
	fired := make([]map[string]any, 0)
	suppressed := 0
	if len(rolloutPolicies) > 0 {
		f, n, err := s.evaluateRollouts(ctx, rc, rolloutPolicies, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		fired, suppressed = append(fired, f...), suppressed+n
	}
	if len(enforcementPolicies) > 0 {
		f, n, err := s.evaluateEnforcement(ctx, rc, enforcementPolicies, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		fired, suppressed = append(fired, f...), suppressed+n
	}
	if len(eventPolicies) == 0 {
		return map[string]any{
			"policiesEvaluated": len(policies),
			"fired":             fired,
			"suppressed":        suppressed,
		}, nil
	}

	// One read covering the widest policy window; each policy then counts only its own window.
	widest := int64(defaultWindowMinutes)
	for _, policy := range eventPolicies {
		if m, ok := jsonAsInt(policy.Data[model.FieldWindowMinutes]); ok && m > widest {
			widest = m
		}
	}
	events, err := s.Events.Recent(
		ctx,
		rc,
		nil,
		time.Now().UTC().Add(-time.Duration(widest)*time.Minute),
	)
	if err != nil {
		return nil, err
	}

	for _, policy := range eventPolicies {
		threshold, _ := jsonAsInt(policy.Data[model.FieldThresholdCount])
		windowMinutes, ok := jsonAsInt(policy.Data[model.FieldWindowMinutes])
		if !ok {
			windowMinutes = defaultWindowMinutes
		}
		cutoff := time.Now().UTC().Add(-time.Duration(windowMinutes) * time.Minute)

		perZone := map[string]int{}
		for _, event := range events {
			if occurredAtOrFallback(event).Before(cutoff) {
				continue
			}
			perZone[strField(event, model.FieldZoneID)]++
		}

		for zoneID, count := range perZone {
			if threshold == 0 || int64(count) < threshold {
				continue
			}
			// A zone stays over the threshold for as long as the attack lasts; it is alerted once per
			// window, not on every sweep.
			alerted, err := s.alertedSince(ctx, rc, policy.ID, zoneID, cutoff)
			if err != nil {
				return nil, err
			}
			if alerted {
				suppressed++
				continue
			}
			payload := map[string]any{
				"policy":          strField(policy, model.FieldName),
				model.FieldZoneID: zoneID,
				"eventCount":      count,
				"windowMinutes":   windowMinutes,
			}
			if hostname := s.hostname(ctx, rc, zoneID); hostname != "" {
				payload["zone"] = hostname
			}
			sent, err := s.send(ctx, rc, policy, zoneID, payload)
			if err != nil {
				return nil, err
			}
			fired = append(fired, map[string]any{
				"notificationId":  sent.id,
				"policyId":        policy.ID,
				model.FieldZoneID: zoneID,
				"eventCount":      count,
				"delivered":       sent.delivered,
				"detail":          sent.detail,
			})
		}
	}

	return map[string]any{
		"policiesEvaluated": len(policies),
		"fired":             fired,
		"suppressed":        suppressed,
	}, nil
}

// Test is the action waf.alert_policies.test — the "Send test alert" button. Runs
// the real delivery path and writes a real AlertNotification, because a test that takes a
// different path than production proves nothing about production.
func (s Service) Test(
	ctx context.Context,
	rc *permission.RequestContext,
	id uuid.UUID,
) (map[string]any, error) {
	// The policy is read as the caller: one they may not read is not theirs to test.
	getResult, err := s.Records.Get(ctx, model.AlertPolicies, id, rc)
	if err != nil {
		return nil, err
	}
	policy := getResult.Record
	if err := s.checkTestRate(ctx, rc, policy.ID); err != nil {
		return nil, err
	}

	sent, err := s.send(ctx, rc, policy, "", map[string]any{
		"test":    true,
		"policy":  strField(policy, model.FieldName),
		"message": "Test alert from the WAF portal",
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"notificationId": sent.id,
		"delivered":      sent.delivered,
		"detail":         sent.detail,
	}, nil
}

// checkTestRate refuses a test alert once the policy has sent testAlertsPerHour in the last hour
// (a test is a notification with no zone).
func (s Service) checkTestRate(
	ctx context.Context,
	rc *permission.RequestContext,
	policy uuid.UUID,
) error {
	newest := "-" + model.FieldTriggeredAt
	result, err := s.Records.List(ctx, model.AlertNotifications, query.ListInput{
		Limit:   recordScanLimit,
		Sort:    &newest,
		Filters: [][2]string{{model.FieldAlertPolicyID, policy.String()}},
	}, rc)
	if err != nil {
		return fmt.Errorf("%s: %w", model.AlertNotifications, err)
	}
	since := time.Now().UTC().Add(-time.Hour)
	tests := 0
	for _, n := range result.Data {
		at, err := time.Parse(time.RFC3339, strField(n, model.FieldTriggeredAt))
		if strField(n, model.FieldZoneID) == "" && err == nil && !at.Before(since) {
			tests++
		}
	}
	if tests >= testAlertsPerHour {
		return action.NewError(
			http.StatusTooManyRequests,
			"rate_limited",
			fmt.Sprintf("A policy may send %d test alerts an hour.", testAlertsPerHour),
		)
	}
	return nil
}

// hostname names a zone in an alert; empty when the zone cannot be read, which must not stop it.
func (s Service) hostname(
	ctx context.Context,
	rc *permission.RequestContext,
	zoneID string,
) string {
	id, err := uuid.Parse(zoneID)
	if err != nil {
		return ""
	}
	zone, err := s.Records.Get(ctx, model.Zones, id, rc)
	if err != nil {
		return ""
	}
	return strField(zone.Record, model.FieldHostname)
}

type delivery struct {
	id        uuid.UUID
	delivered bool
	detail    string
}

// send delivers one policy's alert and logs it. It refuses before anything goes out when the caller
// could not record the delivery: a notification is written after every attempt, so a caller who
// cannot write it must not be able to make the attempt either.
func (s Service) send(
	ctx context.Context,
	rc *permission.RequestContext,
	policy action.Record,
	zoneID string,
	payload any,
) (delivery, error) {
	allowed, err := s.Permissions.CanCreateEntity(ctx, rc, model.AlertNotifications)
	if err != nil {
		return delivery{}, err
	}
	if !allowed.Allowed {
		return delivery{}, action.Forbidden("You may not send alerts for this policy.")
	}
	channels := policy.Data[model.FieldChannels]
	var out delivery
	out.delivered, out.detail = s.Sender.Deliver(ctx, channels, payload)
	out.id, err = recordNotification(
		ctx,
		s.Records,
		rc,
		policy,
		channelName(channels),
		zoneID,
		out.delivered,
		out.detail,
	)
	return out, err
}

// alertedSince is whether policy already alerted for zoneID at or after since (its latest
// notification for that zone, delivered or not: a failing channel is retried next window, not every
// sweep).
func (s Service) alertedSince(
	ctx context.Context,
	rc *permission.RequestContext,
	policy uuid.UUID,
	zoneID string,
	since time.Time,
) (bool, error) {
	newest := "-" + model.FieldTriggeredAt
	result, err := s.Records.List(ctx, model.AlertNotifications, query.ListInput{
		Limit: 1,
		Sort:  &newest,
		Filters: [][2]string{
			{model.FieldAlertPolicyID, policy.String()},
			{model.FieldZoneID, zoneID},
		},
	}, rc)
	if err != nil {
		return false, fmt.Errorf("%s: %w", model.AlertNotifications, err)
	}
	if len(result.Data) == 0 {
		return false, nil
	}
	at, err := time.Parse(time.RFC3339, strField(result.Data[0], model.FieldTriggeredAt))
	if err != nil {
		return false, nil
	}
	return !at.Before(since), nil
}
