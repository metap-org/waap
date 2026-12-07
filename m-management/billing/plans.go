// Layer: APP · declared-action logic. metap serves POST /api/{entity}[/{id}]/actions/{action} and calls the handler registered in actions.go.

// Package billing is the WAAP service's plans and subscriptions (UC-70, UC-74): the
// operator defines plans, gives each account a subscription, and every other domain asks
// "what may this account use?" here, in-process (PlanLookup), instead of reading plan rows itself.
//
// waap has no tenants: a customer is an account (waf.accounts), and the operator is whoever holds
// the system-wide admin role (a role held only inside an account does not make an operator). An
// account's plan is its subscription's plan; else the plan marked default; else FallbackPlan. Plan
// limits apply only when PLANS_ENFORCED is set.
package billing

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/model"
)

const existenceCheckLimit = 1

// Unlimited is the limit value that means "no limit".
const Unlimited = 0

// Plan is one plan's allowance.
type Plan struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	MaxZones        int    `json:"maxZones"`
	MaxRulesPerZone int    `json:"maxRulesPerZone"`
}

// FallbackPlan applies to an account with no subscription when the operator has defined no default
// plan: small, so that forgetting to configure plans never means unlimited.
var FallbackPlan = Plan{
	Name:            "free",
	MaxZones:        1,
	MaxRulesPerZone: 5,
}

// PlanSource resolves plans and subscriptions.
type PlanSource struct {
	// Enforce is false when no plan limits apply at all.
	Enforce bool
	Backend action.Backend
}

// operatorRC reads and writes plan rows as the operator: an account's own admin may not edit them.
func (p *PlanSource) operatorRC() *permission.RequestContext {
	return &permission.RequestContext{
		TenantID: model.SingleTenantID,
		Roles:    []string{permission.RoleAdmin},
		HasRoles: true,
	}
}

func (p *PlanSource) enforced() bool { return p != nil && p.Enforce }

func planFromRecord(r action.Record) Plan {
	name, _ := jsonAsString(r.Data[model.FieldName])
	zones, _ := jsonAsFloat(r.Data[model.FieldMaxZones])
	rules, _ := jsonAsFloat(r.Data[model.FieldMaxRulesPerZone])
	return Plan{
		ID:              r.ID.String(),
		Name:            name,
		MaxZones:        int(zones),
		MaxRulesPerZone: int(rules),
	}
}

// Enabled lists the plans an account can compare, cheapest first by zone allowance (unlimited last).
func (p *PlanSource) Enabled(ctx context.Context) ([]Plan, error) {
	records, err := p.enabledRecords(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Plan, 0, len(records))
	for _, r := range records {
		out = append(out, planFromRecord(r))
	}
	return sortPlans(out), nil
}

// For resolves the plan of one account (uuid.Nil: an account that does not exist yet, which gets the
// default). The bool is false when nothing is enforced.
func (p *PlanSource) For(ctx context.Context, account uuid.UUID) (Plan, bool, error) {
	if !p.enforced() {
		return Plan{}, false, nil
	}
	rc := p.operatorRC()
	if account != uuid.Nil {
		subs, err := p.Backend.List(ctx, model.Subscriptions, query.ListInput{
			Limit:   existenceCheckLimit,
			Filters: [][2]string{{model.FieldAccountID, account.String()}},
		}, rc)
		if err != nil {
			return Plan{}, false, err
		}
		if len(subs.Data) > 0 {
			if raw, ok := jsonAsString(effectivePlanID(subs.Data[0].Data, time.Now())); ok {
				if id, err := uuid.Parse(raw); err == nil {
					if got, err := p.Backend.Get(ctx, model.Plans, id, rc); err == nil {
						return planFromRecord(got.Record), true, nil
					}
					// A subscription to a plan that is gone falls through to the default.
				}
			}
		}
	}
	records, err := p.enabledRecords(ctx)
	if err != nil {
		return Plan{}, false, err
	}
	for _, r := range records {
		if def, _ := jsonAsBool(r.Data[model.FieldIsDefault]); def {
			return planFromRecord(r), true, nil
		}
	}
	return FallbackPlan, true, nil
}

// enabledRecords reads the plans and keeps the enabled ones. Filtered here, not in the
// query: there are a handful of plans, and the choice is a business rule worth reading in one place.
func (p *PlanSource) enabledRecords(ctx context.Context) ([]action.Record, error) {
	res, err := p.Backend.List(ctx, model.Plans, query.ListInput{Limit: 50}, p.operatorRC())
	if err != nil {
		return nil, err
	}
	out := res.Data[:0:0]
	for _, r := range res.Data {
		if on, _ := jsonAsBool(r.Data[model.FieldEnabled]); on {
			out = append(out, r)
		}
	}
	return out, nil
}

func sortPlans(plans []Plan) []Plan {
	rank := func(p Plan) int {
		if p.MaxZones == Unlimited {
			return int(^uint(0) >> 1)
		}
		return p.MaxZones
	}
	for i := 1; i < len(plans); i++ {
		for j := i; j > 0 && rank(plans[j]) < rank(plans[j-1]); j-- {
			plans[j], plans[j-1] = plans[j-1], plans[j]
		}
	}
	return plans
}

// Resolution is what a service learns about one account's plan.
type Resolution struct {
	// Enforced is false when no limit applies (plans are not turned on).
	Enforced bool `json:"enforced"`
	Plan     Plan `json:"plan"`
	// Plans are the enabled plans, smallest first, for a comparison table.
	Plans []Plan `json:"plans"`
}

// Resolve answers for one account (uuid.Nil: one that does not exist yet).
func (p *PlanSource) Resolve(ctx context.Context, account uuid.UUID) (Resolution, error) {
	out := Resolution{Plans: []Plan{}}
	if !p.enforced() {
		return out, nil
	}
	plan, enforced, err := p.For(ctx, account)
	if err != nil {
		return Resolution{}, err
	}
	out.Plan, out.Enforced = plan, enforced
	if out.Plans, err = p.Enabled(ctx); err != nil {
		return Resolution{}, err
	}
	return out, nil
}

func jsonAsString(raw []byte) (string, bool) {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func jsonAsFloat(raw []byte) (float64, bool) {
	var f float64
	if len(raw) == 0 || json.Unmarshal(raw, &f) != nil {
		return 0, false
	}
	return f, true
}

func jsonAsBool(raw []byte) (bool, bool) {
	var b bool
	if len(raw) == 0 || json.Unmarshal(raw, &b) != nil {
		return false, false
	}
	return b, true
}

// PlanLookup says what an account's plan allows. PlanSource implements it; the zones domain asks
// through this interface, in this process, instead of reading plans and subscriptions itself.
type PlanLookup interface {
	Resolve(ctx context.Context, account uuid.UUID) (Resolution, error)
}
