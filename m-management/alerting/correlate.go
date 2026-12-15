// Layer: APP · service. Turns recent events into incidents (action correlate).

package alerting

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// severityFor derives severity from volume. Deliberately a fixed ladder, not config: an
// incident's severity is only meaningful next to the same ladder every other incident was scored
// on.
func severityFor(count int) string {
	switch {
	case count < 10:
		return "low"
	case count < 50:
		return "medium"
	case count < 200:
		return "high"
	default:
		return "critical"
	}
}

// incidentTitleNames reports whether an incident title is the one correlate wrote for sourceIP
// ("N events from <ip> in Mm"). The address is matched as a whole: a plain substring test made an
// open incident for 11.2.3.45 hide a new one for 1.2.3.4.
func incidentTitleNames(title, sourceIP string) bool {
	return strings.Contains(title, " from "+sourceIP+" in ")
}

func occurredAtOrFallback(event action.Record) time.Time {
	if raw, ok := jsonAsString(event.Data[model.FieldOccurredAt]); ok {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t.UTC()
		}
	}
	// An event with no parseable timestamp falls back to when the row was written, so a
	// malformed payload can't silently drop out of correlation entirely.
	return event.CreatedAt.UTC()
}

// unresolvedIncidentStates are the states in which an incident still covers its address.
var unresolvedIncidentStates = []string{
	model.IncidentOpen,
	model.IncidentAcknowledged,
	model.IncidentMitigating,
}

// CorrelateInput is the input of waf.incidents.correlate; every field is optional.
type CorrelateInput struct {
	WindowMinutes *int64  `json:"windowMinutes"`
	Threshold     *int    `json:"threshold"`
	ZoneID        *string `json:"zoneId"`
}

// Correlation is what a correlate sweep answers.
type Correlation struct {
	ScannedEvents    int         `json:"scannedEvents"`
	CreatedIncidents []uuid.UUID `json:"createdIncidents"`
	SkippedExisting  int         `json:"skippedExisting"`
	WindowMinutes    int64       `json:"windowMinutes"`
	Threshold        int         `json:"threshold"`
}

type zoneIPKey struct {
	zoneID   string
	sourceIP string
}

// Correlate is the action waf.incidents.correlate — groups recent events by
// (zoneId, sourceIp) and opens one Incident per group above the threshold.
//
// Deduplication is by "is there already an open incident for this zone with this source IP in
// its title": the incident entity has no sourceIp field of its own (it correlates events, it
// doesn't copy them), so the title carries the key. Crude but stable, and it keeps a re-run
// idempotent — which matters because this is scheduled, so it WILL run again over the same
// events.
func (s Service) Correlate(
	ctx context.Context,
	rc *permission.RequestContext,
	body CorrelateInput,
) (Correlation, error) {
	windowMinutes := int64(defaultWindowMinutes)
	if body.WindowMinutes != nil {
		windowMinutes = *body.WindowMinutes
	}
	threshold := defaultThreshold
	if body.Threshold != nil {
		threshold = *body.Threshold
	}
	// A sweep is bounded where it is asked for: a threshold under 1 would open an incident for
	// every address that sent one event, and a window under a minute or over a day is not the
	// correlation this action is for.
	if windowMinutes < minWindowMinutes || windowMinutes > maxWindowMinutes {
		return Correlation{}, action.Invalid(
			"windowMinutes",
			fmt.Sprintf("must be between %d and %d", minWindowMinutes, maxWindowMinutes),
		)
	}
	if threshold < 1 {
		return Correlation{}, action.Invalid("threshold", "must be at least 1")
	}

	filters := map[string]string{}
	if body.ZoneID != nil {
		filters[model.FieldZoneID] = *body.ZoneID
	}
	cutoff := time.Now().UTC().Add(-time.Duration(windowMinutes) * time.Minute)
	events, err := s.Events.Recent(ctx, rc, filters, cutoff)
	if err != nil {
		return Correlation{}, err
	}

	// Grouped in memory rather than by SQL: the window is small and bounded by eventScanLimit,
	// and this keeps the correlation rule readable as one expression of the business rule
	// instead of a query that has to be re-read to know what it correlates.
	groups := map[zoneIPKey]int{}
	for _, event := range events {
		if occurredAtOrFallback(event).Before(cutoff) {
			continue
		}
		zoneID := strField(event, model.FieldZoneID)
		sourceIP := strField(event, model.FieldSourceIP)
		if zoneID == "" || sourceIP == "" {
			continue
		}
		groups[zoneIPKey{zoneID, sourceIP}]++
	}

	created := make([]uuid.UUID, 0)
	skipped := 0
	// Reading the open incidents and opening the new ones is one step: a sweep that fails part-way
	// opens none, instead of some of them (the events themselves were read above, outside it).
	unit, err := action.NewUnit(s.Sink, rc)
	if err != nil {
		return Correlation{}, err
	}
	if err := unit.Step(ctx, "open incidents", func(ctx context.Context) error {
		for key, count := range groups {
			if count < threshold {
				continue
			}
			// An incident someone is already handling (acknowledged or mitigating) still covers
			// this address: a sweep every minute must not open a new one beside it.
			alreadyOpen := false
			for _, status := range unresolvedIncidentStates {
				existing, err := listRecords(
					ctx,
					s.Records,
					model.Incidents,
					[][2]string{
						{model.FieldZoneID, key.zoneID},
						{model.FieldStatus, status},
					},
					recordScanLimit,
					rc,
				)
				if err != nil {
					return err
				}
				for _, incident := range existing {
					if incidentTitleNames(strField(incident, model.FieldTitle), key.sourceIP) {
						alreadyOpen = true
						break
					}
				}
				if alreadyOpen {
					break
				}
			}
			if alreadyOpen {
				skipped++
				continue
			}

			data := action.Object{
				model.FieldZoneID: jsonStr(key.zoneID),
				model.FieldTitle: jsonStr(
					fmt.Sprintf("%d events from %s in %dm", count, key.sourceIP, windowMinutes),
				),
				model.FieldSeverity:   jsonStr(severityFor(count)),
				model.FieldEventCount: json.RawMessage(fmt.Sprintf("%d", count)),
			}
			result, err := s.Records.Create(ctx, model.Incidents, data, rc, nil)
			if err != nil {
				return err
			}
			created = append(created, result.ID)
		}
		return nil
	}); err != nil {
		return Correlation{}, err
	}

	return Correlation{
		ScannedEvents:    len(events),
		CreatedIncidents: created,
		SkippedExisting:  skipped,
		WindowMinutes:    windowMinutes,
		Threshold:        threshold,
	}, unit.Close(ctx)
}
