// Layer: APP · service. How a person's change to a zone's firewall rules, DDoS policies and IP lists is written, in order.

// Package rule is the three entities a zone's protection is made of (waf.firewall_rules,
// waf.ddos_policies, waf.ip_access_lists) written out: routes.go (endpoints and permission checks) →
// handler.go (HTTP) → service.go (the rules, in order). metap's record service underneath checks
// what a caller may read or write, and writes the audit trail and the outbox.
//
// This is how a person's change is written; the same steps run for a change request being published
// and for a preset (they write through Backend). Rollback restores a zone's rules itself.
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

// Entities are the ones this package serves.
var Entities = []string{model.FirewallRules, model.DdosPolicies, model.IPAccessLists}

// maxEmergencyRuleLife is how long a rule created without a change request may live (BR-6).
const maxEmergencyRuleLife = 72 * time.Hour

// Deps is what the service is built from.
type Deps struct {
	// Records is metap's record service.
	Records action.Backend
	Guards  Guards
	History History
}

// Service writes the rules of every entity in Entities.
type Service struct {
	records action.Backend
	guards  Guards
	history History
}

func NewService(d Deps) *Service {
	return &Service{
		records: d.Records,
		guards:  d.Guards,
		history: d.History,
	}
}

// Create adds a rule, a policy or an IP entry to a zone (or, with no zone, to every zone).
func (s *Service) Create(
	ctx context.Context,
	entity string,
	who *permission.RequestContext,
	data action.Object,
	reason *string,
) (action.Record, error) {
	var created action.Record
	// 1. The zone's plan allows one more rule; the count holds until the rule is written.
	err := s.guards.WithinQuota(ctx, entity, data, who, func(ctx context.Context) error {
		// 2. What the client typed is checked.
		if err := validate(entity, data); err != nil {
			return err
		}
		// 3. The rule's account is its zone's, never the client's.
		zoneID := versions.ZoneOfRule(data)
		data := s.withZoneAccount(ctx, zoneID, data, who)
		if entity == model.FirewallRules {
			data = guard.StampLogOnlySince(nil, data, time.Now())
		}
		// 4. Under change control only a temporary rule that cannot let more through is added directly.
		if err := s.requireChangeRequestForCreate(ctx, entity, zoneID, data, who); err != nil {
			return err
		}
		// 5. Written. The control plane records the config version it publishes from it.
		var err error
		created, err = s.records.Create(ctx, entity, data, who, reason)
		return err
	})
	return created, err
}

// Update changes a rule. Moving it to another zone adds a rule to that zone, so it counts there.
func (s *Service) Update(
	ctx context.Context,
	entity string,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	data action.Object,
	reason *string,
) (action.Record, error) {
	var updated action.Record
	write := func(ctx context.Context) error {
		// 2. What the client typed is checked.
		if err := validate(entity, data); err != nil {
			return err
		}
		// 3. When it went to log only is the server's to say.
		data, err := s.stampLogOnlySince(ctx, entity, id, data, who)
		if err != nil {
			return err
		}
		// 4. Under change control, a direct change is refused, in the zone the rule is in and in the one it moves to.
		if err := s.requireChangeRequestForUpdate(ctx, entity, id, data, who); err != nil {
			return err
		}
		// 5. Written.
		updated, err = s.records.Update(ctx, entity, id, version, data, who, reason)
		return err
	}
	// 1. A move to another zone counts against that zone's plan.
	moves, err := s.movesToAnotherZone(ctx, entity, id, data, who)
	if err != nil {
		return action.Record{}, err
	}
	if moves {
		err = s.guards.WithinQuota(ctx, entity, data, who, write)
	} else {
		err = write(ctx)
	}
	return updated, err
}

// Delete removes a rule. Removing a temporary one is always allowed: it lifts a measure.
func (s *Service) Delete(
	ctx context.Context,
	entity string,
	who *permission.RequestContext,
	id uuid.UUID,
	version int32,
	reason *string,
) (action.Record, error) {
	// 1. Under change control, only a temporary rule may be removed directly.
	if err := s.requireChangeRequestForDelete(ctx, entity, id, who); err != nil {
		return action.Record{}, err
	}
	// 2. Written.
	return s.records.Delete(ctx, entity, id, version, who, reason)
}

// stampLogOnlySince returns data with the rule's logOnlySince set by the server (ADR-0053). The
// stored rule is read only when data sets the mode.
func (s *Service) stampLogOnlySince(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) (action.Object, error) {
	if entity != model.FirewallRules {
		return data, nil
	}
	var before action.Object
	if guard.NamesMode(entity, data) {
		current, err := s.records.Get(ctx, entity, id, who)
		if err != nil {
			return nil, err
		}
		before = current.Record.Data
	}
	return guard.StampLogOnlySince(before, data, time.Now()), nil
}

// movesToAnotherZone says whether data would put the rule in a zone other than its own: only a
// firewall rule is counted per zone.
func (s *Service) movesToAnotherZone(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) (bool, error) {
	to := versions.ZoneOfRule(data)
	if entity != model.FirewallRules || to == uuid.Nil {
		return false, nil
	}
	current, err := s.records.Get(ctx, entity, id, who)
	if err != nil {
		return false, err
	}
	return versions.ZoneOfRule(current.Record.Data) != to, nil
}

// withZoneAccount returns data with the zone's account copied in. The account is never the caller's
// to say: any accountId in data is dropped first, so a global record, or a zone that cannot be read
// or has no account, ends up with none (reachable by system-wide roles only) rather than with
// whatever the client sent.
func (s *Service) withZoneAccount(
	ctx context.Context,
	zoneID uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) action.Object {
	out := jx.Clone(data)
	delete(out, model.FieldAccountID)
	if zoneID == uuid.Nil {
		return out
	}
	zone, err := s.records.Get(ctx, model.Zones, zoneID, who)
	if err != nil {
		return out
	}
	if raw, ok := zone.Record.Data[model.FieldAccountID]; ok {
		out[model.FieldAccountID] = raw
	}
	return out
}

func errChangeRequestRequired(zoneID uuid.UUID) error {
	why := "This zone's account requires a change request for this change."
	if zoneID == uuid.Nil {
		why = "An account has change control on, so a global rule needs a change request."
	}
	return action.Conflict(
		model.ErrChangeRequestRequired,
		why+" Only a temporary rule that blocks, challenges or logs (at most 72 hours, and not one the zone had in the last 72) can be added directly.",
	)
}
