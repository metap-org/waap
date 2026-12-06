// Layer: APP · routes. Every endpoint of waf.domains, and what a caller needs to reach it.

package domain

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints of waf.domains. They replace metap's generic /api/{entity} ones (a
// literal path wins). Not listed, and still metap's: a record's audit events, workflow events and attachments.
func Routes(cfg netcheck.Config) web.Mount {
	return func(r *router.Router, state *web.State) {
		h := &handler{domains: NewService(Deps{Records: state.Crud, Net: cfg, Sink: action.NewSink(state.Router)})}
		authed := web.Authenticated(r, state) // everything below needs a signed-in caller
		read := authed.Group(web.CanRead(state, model.Domains))

		read.Get("/api/waf.domains", web.ListRecords(state, model.Domains))
		read.Get("/api/waf.domains/{id}", web.GetRecord(state, model.Domains))
		read.Post("/api/waf.domains/aggregate", web.AggregateRecords(state, model.Domains))
		authed.Group(web.CanCreate(state, model.Domains)).Post("/api/waf.domains", h.create)
		authed.Group(web.CanUpdate(state, model.Domains)).Patch("/api/waf.domains/{id}", h.update)
		authed.Group(web.CanDelete(state, model.Domains)).Delete("/api/waf.domains/{id}", h.delete)
		authed.Group(web.CanTransition(state, model.Domains)).Post("/api/waf.domains/{id}/transitions/{action}", h.transition)

		// Prove ownership of the domain: its TXT record, or a file served over HTTP.
		authed.Group(web.CanRunAction(state, model.Domains, model.ActionVerifyDNS)).Post("/api/waf.domains/{id}/actions/verifyDns", h.verifyDNS)
	}
}
