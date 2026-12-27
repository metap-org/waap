// Layer: APP · guard. Plan limits: refuses a create past the account's plan.

package guard

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// ---- plan limits -------------------------------------------------------------------------------

// Quota refuses a create that would take the account past its plan. With no plan lookup nothing is
// enforced.
type Quota struct {
	Records action.Backend
	Plans   model.PlanLookup
	// Locks serialises count-then-create; nil means in this process only.
	Locks Locker
}

// Within runs write if the plan allows what data adds to entity, holding the lock of the count it
// was judged by until write returns.
func (q Quota) Within(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	write func(ctx context.Context) error,
) error {
	return q.locked(ctx, quotaScope(entity, data, rc), rc, func(ctx context.Context) error {
		if err := q.checkQuota(ctx, entity, data, rc); err != nil {
			return err
		}
		return write(ctx)
	})
}

// Locker runs fn while holding a lock named key for tenant, so two callers with the same key run one
// after the other. metap's *tenancy.Router is the production Locker: a database advisory lock on
// the transaction fn's reads and writes join, so it holds across replicas and takes no second
// connection while it waits.
type Locker interface {
	WithKeyLock(
		ctx context.Context,
		tenantID uuid.UUID,
		key string,
		fn func(ctx context.Context) error,
	) error
}

// processLocks is the Locker a guard has until it is given a database one (tests, and anything that
// runs with no router): a mutex per key, in this process only. It does not serialise across
// replicas, and a caller that waits on it while holding a connection can starve a pool, which is
// why the service passes the router instead.
type processLocks struct{ m sync.Map }

func (p *processLocks) WithKeyLock(
	ctx context.Context,
	_ uuid.UUID,
	key string,
	fn func(ctx context.Context) error,
) error {
	v, _ := p.m.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	return fn(ctx)
}

// quotaLocks is what a guard locks with unless it is given another Locker.
var quotaLocks Locker = &processLocks{}

// locked runs fn holding the lock of the quota scope the create counts against: without it N
// concurrent creates all read the same count and overshoot the limit by N-1. It is a plain call
// when nothing is enforced or the entity has no quota.
func (q Quota) locked(
	ctx context.Context,
	scope string,
	rc *permission.RequestContext,
	fn func(ctx context.Context) error,
) error {
	if q.Plans == nil || scope == "" {
		return fn(ctx)
	}
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return err
	}
	locks := q.Locks
	if locks == nil {
		locks = quotaLocks
	}
	return locks.WithKeyLock(ctx, tenant, scope, fn)
}

// quotaScope names what a create counts against, or "" when the entity has no quota.
func quotaScope(entity string, data action.Object, rc *permission.RequestContext) string {
	switch entity {
	case model.Zones:
		return rc.TenantID + "|" + entity
	case model.FirewallRules:
		if zone := versions.ZoneOfRule(data); zone != uuid.Nil {
			return rc.TenantID + "|" + entity + "|" + zone.String()
		}
	}
	return ""
}

// accountOf is the account a create counts against: for a zone the account named in data, else the
// default account (uuid.Nil while it does not exist yet, which resolves to the default plan); for a
// rule the account of the zone it is created for.
func (q Quota) accountOf(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
) uuid.UUID {
	if entity == model.FirewallRules {
		zone := versions.ZoneOfRule(data)
		if zone == uuid.Nil {
			return uuid.Nil
		}
		got, err := q.Records.Get(ctx, model.Zones, zone, rc)
		if err != nil {
			return uuid.Nil
		}
		raw, _ := jx.AsString(got.Record.Data[model.FieldAccountID])
		id, _ := uuid.Parse(raw)
		return id
	}
	if raw, ok := jx.AsString(data[model.FieldAccountID]); ok && raw != "" {
		id, _ := uuid.Parse(raw)
		return id
	}
	existing, err := q.Records.List(ctx, model.Accounts, query.ListInput{
		Limit:   jx.ExistenceLimit,
		Filters: [][2]string{{model.FieldSlug, model.DefaultAccountSlug}},
	}, rc)
	if err != nil || len(existing.Data) == 0 {
		return uuid.Nil
	}
	return existing.Data[0].ID
}

// checkQuota refuses a create that would take the account past its plan. Zones are counted within
// the account, firewall rules within the zone they are created for.
func (q Quota) checkQuota(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
) error {
	if q.Plans == nil || (entity != model.Zones && entity != model.FirewallRules) {
		return nil
	}
	// Counted as the system: somebody with a role on one zone group sees only part of the account.
	rc = versions.AsAdmin(rc)
	account := q.accountOf(ctx, entity, data, rc)
	res, err := q.Plans.Resolve(ctx, account)
	if err != nil {
		// Fail open on purpose (pinned by TestPlanQuotasFollowWhatTheBillingDomainSays): a billing
		// hiccup must not block onboarding. Logged at error level so it is seen and alerted on.
		slog.Error(
			"plan limit not checked: plans could not be resolved",
			"account",
			account,
			"error",
			err,
		)
		return nil
	}
	if !res.Enforced {
		return nil
	}
	plan := res.Plan
	var limit int
	var filters [][2]string
	var what string
	switch entity {
	case model.Zones:
		limit, what = plan.MaxZones, "zones"
		if account != uuid.Nil {
			filters = [][2]string{{model.FieldAccountID, account.String()}}
		}
	case model.FirewallRules:
		zone := versions.ZoneOfRule(data)
		if zone == uuid.Nil {
			return nil // a global rule belongs to no zone's quota
		}
		limit, what = plan.MaxRulesPerZone, "firewall rules per zone"
		filters = [][2]string{{model.FieldZoneID, zone.String()}}
	}
	if limit == model.Unlimited {
		return nil
	}
	used, err := jx.Count(ctx, q.Records, entity, filters, rc)
	if err != nil {
		return err
	}
	if entity == model.Zones {
		// A removed zone holds no place in the plan (ADR-0055); restoring it takes one again.
		removed, err := jx.Count(ctx, q.Records, entity,
			append(filters, [2]string{model.FieldStatus, model.ZoneStatusRemoved}), rc)
		if err != nil {
			return err
		}
		used -= removed
	}
	if used >= int64(limit) {
		return action.Conflict(
			model.ErrPlanLimitReached,
			fmt.Sprintf(
				"The %s plan allows %d %s and this account already has %d. Ask your service provider to upgrade the plan.",
				plan.Name,
				limit,
				what,
				used,
			),
		)
	}
	return nil
}
