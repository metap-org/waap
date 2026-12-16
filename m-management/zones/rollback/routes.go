// Layer: APP · routes. Every endpoint of waf.config_versions and waf.policy_versions.

package rollback

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/changes"
	"github.com/metap-org/waap/model"
)

// Routes serves the versions of a zone's configuration. A person does not write them: the control
// plane records a config version each time it publishes (zones/configversion), and the policy
// versions are the read-only history from before. Rolling back to a config version is routed below;
// its writes go through the change request service, over the guarded backend.
func Routes(guarded func(*web.State) action.Backend) web.Mount {
	return func(r *web.Router, state *web.State) {
		Mount(r, state, Service{
			Records: state.BaseRecords(),
			Changes: changes.Service{
				Records:     state.BaseRecords(),
				Policy:      guarded(state),
				Permissions: state.Permissions,
				Locks:       state.Locks(),
				Sink:        state.Sink(),
			},
		})
	}
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, restore API) {
	authed := web.Authenticated(r, state)
	web.RecordRoutes(authed, state, model.PolicyVersions)
	// What the control plane published to the edge (zones/configversion numbers and keeps them).
	web.RecordRoutes(authed, state, model.ConfigVersions)
	// Restore the zone's records and traffic settings to this version.
	authed.Group(web.CanRunAction(state, model.ConfigVersions, model.ActionRollback)).
		Post("/api/waf.config_versions/{id}/actions/rollback", web.RecordAction(restore.Rollback))
}
