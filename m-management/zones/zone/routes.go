// Layer: APP · routes. Every endpoint of waf.zones, and what a caller needs to reach it.

// Package zone is waf.zones written out: routes.go (endpoints and permission checks) → handler.go
// (HTTP) → service.go (the rules, in order) → store.go (data). metap is the library underneath:
// it signs callers in, answers permission questions, and its record service checks what a caller
// may read or write, writes the audit trail and the outbox.
package zone

import (
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/billing"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints of waf.zones. They replace metap's generic /api/{entity} ones for
// this entity (a literal path wins). Not listed, and still metap's: a record's audit events, workflow
// events and attachments.
func Routes(
	cfg netcheck.Config,
	plans func(*web.State) billing.PlanLookup,
	guarded func(*web.State) *guard.Backend,
) web.Mount {
	return func(r *web.Router, state *web.State) {
		h := &handler{zones: NewService(Deps{
			Records: state.Crud,
			Plans:   plans(state),
			Locks:   state.Router,
			Editors: RuleEditors{Permissions: state.Permissions},
			Sink:    action.NewSink(state.Router),
			Net:     cfg,
			Guarded: func() *guard.Backend { return guarded(state) },
		})}

		authed := web.Authenticated(r, state) // everything below needs a signed-in caller
		read := authed.Group(web.CanRead(state, model.Zones))
		create := authed.Group(web.CanCreate(state, model.Zones))
		update := authed.Group(web.CanUpdate(state, model.Zones))
		remove := authed.Group(web.CanDelete(state, model.Zones))
		transition := authed.Group(web.CanTransition(state, model.Zones))
		may := func(name string) *web.Router { return authed.Group(web.CanRunAction(state, model.Zones, name)) }

		// Records.
		read.Get("/api/waf.zones", web.ListRecords(state, model.Zones))
		read.Get("/api/waf.zones/{id}", web.GetRecord(state, model.Zones))
		read.Post("/api/waf.zones/aggregate", web.AggregateRecords(state, model.Zones))
		create.Post("/api/waf.zones", h.create)
		update.Patch("/api/waf.zones/{id}", h.update)
		remove.Delete("/api/waf.zones/{id}", h.delete)
		transition.Post("/api/waf.zones/{id}/transitions/{action}", h.transition)

		// Actions on one zone.
		may(model.ActionVerifyDNS).Post("/api/waf.zones/{id}/actions/verifyDns", h.verifyDNS)
		may(model.ActionTestOrigin).Post("/api/waf.zones/{id}/actions/testOrigin", h.testOrigin)
		may(
			model.ActionValidatePolicy,
		).Post("/api/waf.zones/{id}/actions/validatePolicy", h.validatePolicy)
		may(
			model.ActionSyncConfigState,
		).Post("/api/waf.zones/{id}/actions/syncConfigState", h.syncConfigState)
		may(model.ActionApplyPreset).Post("/api/waf.zones/{id}/actions/applyPreset", h.applyPreset)
		may(
			model.ActionEnableUnderAttack,
		).Post("/api/waf.zones/{id}/actions/enableUnderAttack", h.enableUnderAttack)
		may(
			model.ActionDisableUnderAttack,
		).Post("/api/waf.zones/{id}/actions/disableUnderAttack", h.disableUnderAttack)

		// Actions on no zone in particular.
		may(model.ActionExportData).Post("/api/waf.zones/actions/exportData", h.exportData)
		may(
			model.ActionResolveHostname,
		).Post("/api/waf.zones/actions/resolveHostname", h.resolveHostname)
		may(model.ActionProbeOrigin).Post("/api/waf.zones/actions/probeOrigin", h.probeOrigin)
		may(model.ActionPlanUsage).Post("/api/waf.zones/actions/planUsage", h.planUsage)
	}
}
