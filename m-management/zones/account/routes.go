// The HTTP side of waf.accounts: records, and who could approve a change.

package account

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// Routes serves accounts. Record writes go to the record backend REST serves, which main guards with
// this package's Service (zones.GuardedWith). approvers counts who could approve (approvers.From).
func Routes(approvers func(*web.State) Approvers) web.Mount {
	return func(r *web.Router, state *web.State) {
		Mount(r, state, NewService(state.BaseRecords(), approvers(state)))
	}
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, accounts API) {
	authed := web.Authenticated(r, state)
	web.RecordRoutes(authed, state, model.Accounts)
	authed.Group(web.CanRunAction(state, model.Accounts, model.ActionApproverStatus)).
		Post("/api/waf.accounts/{id}/actions/approverStatus", web.RecordAction(accounts.ApproverStatus))
}
