// Layer: APP · routes. Every endpoint of the billing domain: plans, subscriptions, plan change requests and their actions.

package billing

import (
	"net/http"
	"time"

	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints. The records need nothing beyond the record service's own rules
// (web.RecordRoutes); the three actions on plan change requests are written here, over PlanSource
// (plans.go, changes.go). Not listed, and still metap's: a record's audit events, workflow events
// and attachments.
func Routes(cfg Config) web.Mount {
	return func(r *web.Router, state *web.State) {
		plans := cfg.PlanSource(state.Crud)
		authed := web.Authenticated(r, state) // everything below needs a signed-in caller
		may := func(name string) *web.Router {
			return authed.Group(web.CanRunAction(state, model.PlanChanges, name))
		}

		for _, entity := range []string{model.Plans, model.Subscriptions, model.PlanChanges} {
			web.RecordRoutes(authed, state, entity)
		}

		// An account asks for another plan.
		may(model.ActionRequestPlan).Post("/api/waf.plan_change_requests/actions/requestPlanChange",
			func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					// AccountID names the account; empty means the only one the caller administers, else the default.
					AccountID string `json:"accountId"`
					PlanID    string `json:"planId"`
					Note      string `json:"note"`
				}
				if !web.DecodeActionInput(w, r, &in) {
					return
				}
				out, err := plans.RequestPlanChange(
					r.Context(),
					web.RC(r),
					in.AccountID,
					in.PlanID,
					in.Note,
				)
				web.Respond(w, http.StatusOK, out, err)
			})

		// An account's own requests.
		may(model.ActionMyPlanRequests).Post("/api/waf.plan_change_requests/actions/myPlanRequests",
			func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					AccountID string `json:"accountId"`
				}
				if !web.DecodeActionInput(w, r, &in) {
					return
				}
				list, err := plans.MyPlanRequests(r.Context(), web.RC(r), in.AccountID)
				web.Respond(w, http.StatusOK, map[string]any{"requests": list}, err)
			})

		// The operator approves or rejects. The request is read by the service itself, under its own
		// lock, so nothing is read here.
		may(model.ActionDecidePlan).Post("/api/waf.plan_change_requests/{id}/actions/decide",
			func(w http.ResponseWriter, r *http.Request) {
				id, ok := web.RecordID(w, r)
				var in struct {
					Approve bool   `json:"approve"`
					Note    string `json:"note"`
				}
				if !ok || !web.DecodeActionInput(w, r, &in) {
					return
				}
				out, err := plans.DecidePlanChange(
					r.Context(),
					web.RC(r),
					id,
					in.Approve,
					in.Note,
					time.Now(),
				)
				web.Respond(w, http.StatusOK, out, err)
			})
	}
}
