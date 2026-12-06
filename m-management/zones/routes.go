// Layer: APP · routes. The endpoints of the zones domain's records that have no service of their own.

package zones

import (
	"net/http"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes serves policy versions. A person does not write them: the services of package rule
// record them, and rollback restores one (routed below). Change
// requests are routed by package changes.
func Routes(r *router.Router, state *web.State) {
	authed := web.Authenticated(r, state)
	web.RecordRoutes(authed, state, model.PolicyVersions)

	// Restore the zone's policy to this version.
	restore := Rollbacks{Records: state.Crud, Sink: action.NewSink(state.Router)}
	authed.Group(web.CanRunAction(state, model.PolicyVersions, model.ActionRollback)).Post("/api/waf.policy_versions/{id}/actions/rollback",
		func(w http.ResponseWriter, r *http.Request) {
			id, ok := web.RecordID(w, r)
			if !ok || !web.DecodeActionInput(w, r, nil) {
				return
			}
			out, err := restore.Rollback(r.Context(), web.RC(r), id)
			web.Respond(w, http.StatusOK, out, err)
		})
}
