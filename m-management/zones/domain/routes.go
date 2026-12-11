// The HTTP side of waf.domains: its records and its one action.

package domain

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// Routes serves domains. Record writes go to the record backend REST serves, which main guards with
// this package's Service (zones.GuardedWith).
func Routes(cfg netcheck.Config) web.Mount {
	return func(r *web.Router, state *web.State) {
		records := state.BaseRecords()
		Mount(r, state, NewService(Deps{
			Records: records,
			Guards:  guard.DomainChecks{Records: records},
			Net:     cfg,
			Sink:    state.Sink(),
		}))
	}
}

// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, domains API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	web.RecordRoutes(authed, state, model.Domains)
	authed.Group(web.CanRunAction(state, model.Domains, model.ActionVerifyDNS)).
		Post("/api/waf.domains/{id}/actions/verifyDns", web.RecordActionWith(domains.Verify))
}
