// Layer: APP · routes. Every endpoint of the alerting domain: alert policies, notifications, incidents, false-positive reports.

package alerting

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints. The records need nothing beyond the record service's own rules
// (web.RecordRoutes); four actions are written here. Not listed, and still metap's: a record's
// audit events (requestdata serves incidents and false positives), workflow events and attachments.
func Routes(cfg Config) web.Mount {
	return func(r *web.Router, state *web.State) { Mount(r, state, NewService(state, cfg)) }
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, alerting API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	may := func(entity, name string) *web.Router { return authed.Group(web.CanRunAction(state, entity, name)) }

	for _, entity := range []string{model.AlertPolicies, model.AlertNotifications, model.Incidents, model.FalsePositives} {
		web.RecordRoutes(authed, state, entity)
	}

	// Recent events into incidents, for every zone or one.
	may(
		model.Incidents,
		model.ActionCorrelate,
	).Post("/api/waf.incidents/actions/correlate", web.CollectionActionWith(alerting.Correlate))
	// Every enabled policy against the recent events; one policy's test alert.
	may(
		model.AlertPolicies,
		model.ActionEvaluate,
	).Post("/api/waf.alert_policies/actions/evaluate", web.CollectionAction(alerting.Evaluate))
	may(
		model.AlertPolicies,
		model.ActionTest,
	).Post("/api/waf.alert_policies/{id}/actions/test", web.RecordAction(alerting.Test))
	// "Take it": the incident assigned to the caller, acknowledged if still open.
	may(
		model.Incidents,
		model.ActionClaim,
	).Post("/api/waf.incidents/{id}/actions/claim", web.RecordAction(alerting.Claim))
}
