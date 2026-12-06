// Layer: APP · routes. Every endpoint of waf.accounts, and what a caller needs to reach it.

package account

import (
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints of waf.accounts. They replace metap's generic /api/{entity} ones (a
// literal path wins). Not listed, and still metap's: a record's audit events, workflow events and attachments.
func Routes(approvers func(*web.State) guard.ApproverCounter) web.Mount {
	return func(r *router.Router, state *web.State) {
		h := &handler{accounts: NewService(state.Crud, approvers(state))}
		authed := web.Authenticated(r, state) // everything below needs a signed-in caller
		read := authed.Group(web.CanRead(state, model.Accounts))

		read.Get("/api/waf.accounts", web.ListRecords(state, model.Accounts))
		read.Get("/api/waf.accounts/{id}", web.GetRecord(state, model.Accounts))
		read.Post("/api/waf.accounts/aggregate", web.AggregateRecords(state, model.Accounts))
		authed.Group(web.CanCreate(state, model.Accounts)).Post("/api/waf.accounts", h.create)
		authed.Group(web.CanUpdate(state, model.Accounts)).Patch("/api/waf.accounts/{id}", h.update)
		authed.Group(web.CanDelete(state, model.Accounts)).Delete("/api/waf.accounts/{id}", h.delete)
		authed.Group(web.CanTransition(state, model.Accounts)).Post("/api/waf.accounts/{id}/transitions/{action}", h.transition)
	}
}
