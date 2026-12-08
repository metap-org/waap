package model

import (
	"context"

	"github.com/google/uuid"
)

// Unlimited is the plan limit value that means "no limit".
const Unlimited = 0

// Plan is one plan's allowance.
type Plan struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	MaxZones        int    `json:"maxZones"`
	MaxRulesPerZone int    `json:"maxRulesPerZone"`
}

// PlanResolution is what a service learns about one account's plan.
type PlanResolution struct {
	// Enforced is false when no limit applies (plans are not turned on).
	Enforced bool `json:"enforced"`
	Plan     Plan `json:"plan"`
	// Plans are the enabled plans, smallest first, for a comparison table.
	Plans []Plan `json:"plans"`
}

// PlanLookup says what an account's plan allows. The billing domain implements it; the zones
// domain asks through this interface, in this process, instead of importing billing or reading
// plans and subscriptions itself.
type PlanLookup interface {
	Resolve(ctx context.Context, account uuid.UUID) (PlanResolution, error)
}
