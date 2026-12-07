// Layer: APP · service step. Whether a change to a zone's rules may be made directly, or needs a change request.

package rule

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// A change request being published passes every check here (guard.Publishing).

// requireChangeRequestForCreate refuses a new rule while the zone's account has change control on,
// unless it is the emergency channel (BR-6): a temporary rule that only restricts and does not
// repeat one the zone had in the last 72 hours.
func (s *Service) requireChangeRequestForCreate(
	ctx context.Context,
	entity string,
	zoneID uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) error {
	if guard.IsPublishing(ctx) {
		return nil
	}
	var emergency exemption
	if isEmergencyRule(entity, data, time.Now()) {
		emergency = func() (bool, error) {
			renews, err := renewsTemporaryRule(ctx, s.records, zoneID, entity, data, who)
			return !renews, err
		}
	}
	return s.require(ctx, zoneID, who, emergency)
}

// requireChangeRequestForUpdate checks both ends of an update: the zone the rule is in, and the one
// it would move to. Extending a temporary rule is not an emergency (BR-6), so no update is. It
// returns the zone the rule is in.
func (s *Service) requireChangeRequestForUpdate(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) (uuid.UUID, error) {
	got, err := s.records.Get(ctx, entity, id, who)
	if err != nil {
		return uuid.Nil, err
	}
	from := versions.ZoneOfRule(got.Record.Data)
	if guard.IsPublishing(ctx) {
		return from, nil
	}
	if err := s.require(ctx, from, who, nil); err != nil {
		return from, err
	}
	if _, moves := data[model.FieldZoneID]; moves {
		if to := versions.ZoneOfRule(data); to != from {
			return from, s.require(ctx, to, who, nil)
		}
	}
	return from, nil
}

// requireChangeRequestForDelete refuses removing a rule, except a temporary one: that lifts a
// measure. It returns the zone the rule is in.
func (s *Service) requireChangeRequestForDelete(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	who *permission.RequestContext,
) (uuid.UUID, error) {
	got, err := s.records.Get(ctx, entity, id, who)
	if err != nil {
		return uuid.Nil, err
	}
	zoneID := versions.ZoneOfRule(got.Record.Data)
	if guard.IsPublishing(ctx) {
		return zoneID, nil
	}
	var lifting exemption
	if expires, _ := jx.AsString(got.Record.Data[model.FieldExpiresAt]); expires != "" {
		lifting = func() (bool, error) { return true, nil }
	}
	return zoneID, s.require(ctx, zoneID, who, lifting)
}

// exemption says whether a write may skip the change request; asked only when control is on.
type exemption func() (bool, error)

func (s *Service) require(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
	exempt exemption,
) error {
	mode, err := guard.ChangeControl(ctx, s.records, zoneID, who)
	if err != nil || mode == model.ChangeControlOff {
		return err
	}
	if exempt != nil {
		if ok, err := exempt(); err != nil || ok {
			return err
		}
	}
	return errChangeRequestRequired(zoneID)
}

// isEmergencyRule: a new rule that expires within maxEmergencyRuleLife and cannot let more through.
func isEmergencyRule(entity string, data action.Object, now time.Time) bool {
	raw, _ := jx.AsString(data[model.FieldExpiresAt])
	expires, err := time.Parse(time.RFC3339, raw)
	if err != nil || !expires.After(now) || expires.After(now.Add(maxEmergencyRuleLife)) {
		return false
	}
	switch entity {
	case model.FirewallRules:
		verb, _ := jx.AsString(data[model.FieldAction])
		return verb == "block" || verb == "challenge" || verb == "log"
	case model.IPAccessLists:
		typ, _ := jx.AsString(data[model.FieldType])
		return typ == "blacklist"
	}
	return false
}
