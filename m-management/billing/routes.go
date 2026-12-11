// Layer: APP · routes. Every endpoint of waf.plans, waf.subscriptions and waf.plan_change_requests.

package billing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// The inputs of the plan change actions.
type (
	requestInput struct {
		AccountID string `json:"accountId"`
		PlanID    string `json:"planId"`
		Note      string `json:"note"`
	}
	mineInput struct {
		AccountID string `json:"accountId"`
	}
	decideInput struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
)

// Routes mounts billing's endpoints: plans and subscriptions are plain records (admin work, decided
// by policy); a customer's move between plans goes through the three actions below.
func Routes(cfg Config) web.Mount {
	return func(r *web.Router, state *web.State) { Mount(r, state, cfg.PlanSource(state.BaseRecords())) }
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, plans API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	may := func(name string) *web.Router { return authed.Group(web.CanRunAction(state, model.PlanChanges, name)) }

	for _, entity := range []string{model.Plans, model.Subscriptions, model.PlanChanges} {
		web.RecordRoutes(authed, state, entity)
	}

	may(
		model.ActionRequestPlan,
	).Post("/api/waf.plan_change_requests/actions/requestPlanChange", web.CollectionActionWith(
		func(ctx context.Context, who *permission.RequestContext, in requestInput) (action.Object, error) {
			return plans.RequestPlanChange(ctx, who, in.AccountID, in.PlanID, in.Note)
		},
	),
	)
	may(
		model.ActionMyPlanRequests,
	).Post("/api/waf.plan_change_requests/actions/myPlanRequests", web.CollectionActionWith(
		func(ctx context.Context, who *permission.RequestContext, in mineInput) (map[string]any, error) {
			list, err := plans.MyPlanRequests(ctx, who, in.AccountID)
			return map[string]any{"requests": list}, err
		},
	),
	)
	may(
		model.ActionDecidePlan,
	).Post("/api/waf.plan_change_requests/{id}/actions/decide", web.RecordActionWith(
		func(ctx context.Context, who *permission.RequestContext, id uuid.UUID, in decideInput) (map[string]any, error) {
			return plans.DecidePlanChange(ctx, who, id, in.Approve, in.Note, time.Now())
		},
	),
	)
}
