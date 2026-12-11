// Layer: APP · routes. Every endpoint of waf.change_requests, and the action that starts one on a zone.

package changes

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints of change requests. guarded is the backend a change's operations go
// through, as a person's own edits do (zones.Guarded).
//
// A client reads change requests but never writes them (the guarded backend refuses it, 403): a
// change request is written only by the actions below. Not listed, and still metap's: a record's
// audit events, workflow events and attachments.
func Routes(guarded func(*web.State) action.Backend) web.Mount {
	return func(r *web.Router, state *web.State) {
		Mount(r, state, Service{
			Records:     state.BaseRecords(),
			Policy:      guarded(state),
			Permissions: state.Permissions,
			Locks:       state.Locks(),
			Sink:        state.Sink(),
		})
	}
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, changes API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	may := func(entity, name string) *web.Router { return authed.Group(web.CanRunAction(state, entity, name)) }

	// Records.
	web.RecordRoutes(authed, state, model.ChangeRequests)

	// A change starts as a draft, on one zone or on the global records.
	may(
		model.Zones,
		model.ActionCreateChange,
	).Post("/api/waf.zones/{id}/actions/createChangeRequest", web.RecordActionWith(changes.Propose))
	may(
		model.ChangeRequests,
		model.ActionCreateGlobalChange,
	).Post("/api/waf.change_requests/actions/createGlobalChangeRequest", web.CollectionActionWith(changes.ProposeGlobal))

	// Then its life: revise and submit by the author, approve or reject by someone who may, cancel
	// by the author or an admin.
	may(
		model.ChangeRequests,
		model.ActionReviseChange,
	).Post("/api/waf.change_requests/{id}/actions/revise", web.RecordActionWith(changes.Revise))
	may(
		model.ChangeRequests,
		model.ActionSubmitChange,
	).Post("/api/waf.change_requests/{id}/actions/submit", web.RecordAction(changes.Submit))
	may(
		model.ChangeRequests,
		model.ActionApproveChange,
	).Post("/api/waf.change_requests/{id}/actions/approve", web.RecordActionWith(changes.Approve))
	may(
		model.ChangeRequests,
		model.ActionRejectChange,
	).Post("/api/waf.change_requests/{id}/actions/reject", web.RecordActionWith(changes.Reject))
	may(
		model.ChangeRequests,
		model.ActionCancelChange,
	).Post("/api/waf.change_requests/{id}/actions/cancel", web.RecordAction(changes.Cancel))
}
