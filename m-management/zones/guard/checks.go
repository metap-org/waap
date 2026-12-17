// Layer: APP · guard. What each module's writes are checked against, one value per module (its
// "Guards" port).

package guard

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// ZoneChecks is the plan limit, ownership and change control of zones.
type ZoneChecks struct {
	Records action.Backend
	Plans   model.PlanLookup
	Locks   Locker
}

// WithinQuota runs write if the account may have one more zone, holding the count while it does.
func (c ZoneChecks) WithinQuota(
	ctx context.Context,
	data action.Object,
	who *permission.RequestContext,
	write func(context.Context) error,
) error {
	return Quota{
		Records: c.Records,
		Plans:   c.Plans,
		Locks:   c.Locks,
	}.Within(ctx, model.Zones, data, who, write)
}

// CheckChange refuses what a client may not write on an existing zone.
func (c ZoneChecks) CheckChange(
	ctx context.Context,
	id uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) error {
	if err := RefuseOriginKeys(data, false); err != nil {
		return err
	}
	if err := CheckOwnership(ctx, c.Records, model.Zones, id, data, who); err != nil {
		return err
	}
	if err := CheckOriginKeySlot(ctx, c.Records, id, data, who); err != nil {
		return err
	}
	return CheckTrafficSettings(ctx, c.Records, id, data, who)
}

// RuleChecks is the plan limit and change control of rules.
type RuleChecks struct {
	Records action.Backend
	Plans   model.PlanLookup
	Locks   Locker
}

// WithinQuota runs write if the zone may have one more rule, holding the count while it does.
func (c RuleChecks) WithinQuota(
	ctx context.Context,
	entity string,
	data action.Object,
	who *permission.RequestContext,
	write func(context.Context) error,
) error {
	return Quota{
		Records: c.Records,
		Plans:   c.Plans,
		Locks:   c.Locks,
	}.Within(ctx, entity, data, who, write)
}

// ChangeControl is the mode the zone's account is in (the strictest account's for a global rule).
func (c RuleChecks) ChangeControl(
	ctx context.Context,
	zoneID uuid.UUID,
	who *permission.RequestContext,
) (string, error) {
	return ChangeControl(ctx, c.Records, zoneID, who)
}

// DomainChecks is ownership of domains.
type DomainChecks struct{ Records action.Backend }

// CheckChange refuses a client's change to what proves a domain.
func (c DomainChecks) CheckChange(
	ctx context.Context,
	id uuid.UUID,
	data action.Object,
	who *permission.RequestContext,
) error {
	return CheckOwnership(ctx, c.Records, model.Domains, id, data, who)
}
