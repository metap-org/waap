// Layer: APP · routes. Every endpoint of waf.policy_versions and waf.config_versions.

package rollback

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes serves policy versions. A person does not write them: the services of package rule
// record them, and rollback restores one (routed below). Change
// requests are routed by package changes.
func Routes(r *web.Router, state *web.State) {
	Mount(r, state, Service{
		Records: state.BaseRecords(),
		Sink:    state.Sink(),
	})
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, restore API) {
	authed := web.Authenticated(r, state)
	web.RecordRoutes(authed, state, model.PolicyVersions)
	// What the control plane published to the edge (zones/configversion numbers and keeps them).
	web.RecordRoutes(authed, state, model.ConfigVersions)
	// Restore the zone's policy to this version.
	authed.Group(web.CanRunAction(state, model.PolicyVersions, model.ActionRollback)).
		Post("/api/waf.policy_versions/{id}/actions/rollback", web.RecordAction(restore.Rollback))
}
