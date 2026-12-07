// Layer: APP · declared-action logic. What an account has used of its plan.

package policy

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// UsageView is what the Plan page shows.
type UsageView struct {
	Enforced bool `json:"enforced"`
	// Operator is true for the service provider's admin (the system-wide admin role), who manages
	// plans and subscriptions and is not on a plan page of its own.
	Operator  bool           `json:"operator"`
	AccountID string         `json:"accountId,omitempty"`
	Plan      billing.Plan   `json:"plan"`
	Zones     int64          `json:"zones"`
	Plans     []billing.Plan `json:"plans"`
}

// UsageIn names the account asked about; empty means the only account the caller administers, else
// the default one.
type UsageIn struct {
	AccountID string `json:"accountId"`
}

// Usage is the plan the billing domain resolves for the account plus its zone count. With no plan
// lookup, or when it fails, the plan part is empty (nothing enforced) and the page says so.
func Usage(
	ctx context.Context,
	backend action.Backend,
	plans billing.PlanLookup,
	rc *permission.RequestContext,
	in UsageIn,
) (UsageView, error) {
	account, err := accountFor(ctx, backend, rc, in.AccountID)
	if err != nil {
		return UsageView{}, err
	}
	var filters [][2]string
	view := UsageView{
		Operator: rc.IsAdmin(),
		Plans:    []billing.Plan{},
	}
	if account != uuid.Nil {
		filters = [][2]string{{model.FieldAccountID, account.String()}}
		view.AccountID = account.String()
	}
	zones, err := jx.Count(ctx, backend, model.Zones, filters, rc)
	if err != nil {
		return UsageView{}, err
	}
	view.Zones = zones
	if plans == nil {
		return view, nil
	}
	res, err := plans.Resolve(ctx, account)
	if err != nil {
		slog.Warn(
			"plan usage without a plan: plans could not be resolved",
			"account",
			account,
			"error",
			err,
		)
		return view, nil
	}
	view.Enforced, view.Plan = res.Enforced, res.Plan
	if res.Plans != nil {
		view.Plans = res.Plans
	}
	return view, nil
}

// accountFor is the account a plan page is about: the one named; else the only account the caller
// holds an admin role in; else the default account (uuid.Nil when it does not exist yet).
func accountFor(
	ctx context.Context,
	backend action.Backend,
	rc *permission.RequestContext,
	named string,
) (uuid.UUID, error) {
	if named != "" {
		return uuid.Parse(named)
	}
	var mine []string
	for _, r := range rc.ScopedRoles {
		if r.ScopeType == model.ScopeAccount {
			mine = append(mine, r.ScopeID)
		}
	}
	if len(mine) == 1 {
		return uuid.Parse(mine[0])
	}
	res, err := backend.List(ctx, model.Accounts, query.ListInput{
		Limit:   jx.ExistenceLimit,
		Filters: [][2]string{{model.FieldSlug, model.DefaultAccountSlug}},
	}, rc)
	if err != nil || len(res.Data) == 0 {
		return uuid.Nil, nil
	}
	return res.Data[0].ID, nil
}
