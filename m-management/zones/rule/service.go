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
	"github.com/metap-org/waap/m-management/billing"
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
	// Plans resolves what an account may use; nil means no limits.
	Plans billing.PlanLookup
	// Locks serialises count-then-create for the plan limit; nil means in this process only.
	Locks guard.Locker
}

// Service writes the rules of every entity in Entities.
type Service struct {
	records action.Backend
	quota   guard.Quota
}

func NewService(d Deps) *Service {
	return &Service{
		records: d.Records,
		quota: guard.Quota{
			Records: d.Records,
			Plans:   d.Plans,
			Locks:   d.Locks,
		},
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
	err := s.quota.Within(ctx, entity, data, who, func(ctx context.Context) error {
		// 2. What the client typed is checked.
		if err := validate(entity, data); err != nil {
			return err
		}
		// 3. The rule's account is its zone's, never the client's.
		zoneID := versions.ZoneOfRule(data)
		data := s.withZoneAccount(ctx, zoneID, data, who)
		// 4. Under change control only a temporary rule that cannot let more through is added directly.
		if err := s.requireChangeRequestForCreate(ctx, entity, zoneID, data, who); err != nil {
			return err
		}
		// 5. The zone's policy is versioned around the change: a baseline before, a version after.
		versions.EnsureBaseline(ctx, s.records, zoneID, who)
		var err error
		if created, err = s.records.Create(ctx, entity, data, who, reason); err != nil {
			return err
		}
		versions.RecordChange(ctx, s.records, zoneID, who, "Created", entity)
		return nil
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
		// 3. Under change control, a direct change is refused, in the zone the rule is in and in the one it moves to.
		from, err := s.requireChangeRequestForUpdate(ctx, entity, id, data, who)
		if err != nil {
			return err
		}
		// 4. Versioned around the change.
		versions.EnsureBaseline(ctx, s.records, from, who)
		if updated, err = s.records.Update(
			ctx,
			entity,
			id,
			version,
			data,
			who,
			reason,
		); err != nil {
			return err
		}
		versions.RecordChange(ctx, s.records, from, who, "Updated", entity)
		return nil
	}
	// 1. A move to another zone counts against that zone's plan.
	moves, err := s.movesToAnotherZone(ctx, entity, id, data, who)
	if err != nil {
		return action.Record{}, err
	}
	if moves {
		err = s.quota.Within(ctx, entity, data, who, write)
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
	zoneID, err := s.requireChangeRequestForDelete(ctx, entity, id, who)
	if err != nil {
		return action.Record{}, err
	}
	// 2. Versioned around the change.
	versions.EnsureBaseline(ctx, s.records, zoneID, who)
	deleted, err := s.records.Delete(ctx, entity, id, version, who, reason)
	if err == nil {
		versions.RecordChange(ctx, s.records, zoneID, who, "Deleted", entity)
	}
	return deleted, err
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
