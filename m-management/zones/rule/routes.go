// Layer: APP · routes. Every endpoint of waf.firewall_rules, waf.ddos_policies and waf.ip_access_lists, and what a caller needs to reach it.

package rule

import (
	"github.com/metap-org/metap/pkg/kit/httpx/router"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/billing"
)

// Routes mounts the endpoints of the three entities. They replace metap's generic /api/{entity} ones
// for these entities (a literal path wins). Not listed, and still metap's: a record's audit events,
// workflow events and attachments. None of the three has a workflow or a declared action.
func Routes(plans func(*web.State) billing.PlanLookup) web.Mount {
	return func(r *router.Router, state *web.State) {
		svc := NewService(Deps{Records: state.Crud, Plans: plans(state), Locks: state.Router})
		authed := web.Authenticated(r, state) // everything below needs a signed-in caller

		for _, entity := range Entities {
			h := &handler{entity: entity, rules: svc}
			base := "/api/" + entity
			authed.Group(web.CanRead(state, entity)).Get(base, web.ListRecords(state, entity))
			authed.Group(web.CanRead(state, entity)).Get(base+"/{id}", web.GetRecord(state, entity))
			authed.Group(web.CanRead(state, entity)).Post(base+"/aggregate", web.AggregateRecords(state, entity))
			authed.Group(web.CanCreate(state, entity)).Post(base, h.create)
			authed.Group(web.CanUpdate(state, entity)).Patch(base+"/{id}", h.update)
			authed.Group(web.CanDelete(state, entity)).Delete(base+"/{id}", h.delete)
		}
	}
}
