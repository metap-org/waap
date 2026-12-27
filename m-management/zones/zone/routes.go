// Layer: APP · routes. Every endpoint of waf.zones, and what a caller needs to reach it.

// Package zone is waf.zones written out: routes.go (endpoints and permission checks) → handler.go
// (HTTP) → service.go (the rules, in order) → store.go (data). metap is the library underneath:
// it signs callers in, answers permission questions, and its record service checks what a caller
// may read or write, writes the audit trail and the outbox.
package zone

import (
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/m-management/zones/zonegroup"
	"github.com/metap-org/waap/model"
)

// Routes mounts the endpoints of waf.zones. They replace metap's generic /api/{entity} ones for
// this entity (a literal path wins). Not listed, and still metap's: a record's audit events, workflow
// events and attachments.
func Routes(
	cfg netcheck.Config,
	cdn model.CDNPresetLookup,
	plans func(*web.State) model.PlanLookup,
	guarded func(*web.State) *guard.Backend,
) web.Mount {
	return func(r *web.Router, state *web.State) {
		records, lookup := state.BaseRecords(), plans(state)
		Mount(r, state, NewService(Deps{
			Records: records,
			Guards: guard.ZoneChecks{
				Records: records,
				Plans:   lookup,
				Locks:   state.Locks(),
			},
			Editors:  RuleEditors{Permissions: state.Permissions},
			Creators: RuleEditors{Permissions: state.Permissions},
			Sink:     state.Sink(),
			Groups: guard.Groups{
				Records:     records,
				Permissions: state.Permissions,
				Locks:       state.Locks(),
			},
			Roles: zonegroup.Roles{Router: state.Router},
			Net:   cfg,
			// The export hands records to whoever may read them: without the origin keys.
			Reports: policy.Reports{
				Records: guard.HideOriginKeys{Backend: records},
				Plans:   lookup,
			},
			Presets: presets.Applier{
				State:   state,
				Guarded: guarded,
			},
			CDN: cdn,
		}))
	}
}

// mount is the API. Record writes go to the record backend REST serves, which main guards with this
// package's Service (zones.GuardedWith).
// Mount routes the endpoints over api; Routes is Mount with the real service.
func Mount(r *web.Router, state *web.State, zones API) {
	authed := web.Authenticated(r, state) // everything below needs a signed-in caller
	may := func(name string) *web.Router { return authed.Group(web.CanRunAction(state, model.Zones, name)) }

	web.RecordRoutes(authed, state, model.Zones)

	// Actions on one zone.
	may(
		model.ActionVerifyDNS,
	).Post("/api/waf.zones/{id}/actions/verifyDns", web.RecordAction(zones.VerifyDNS))
	may(
		model.ActionTestOrigin,
	).Post("/api/waf.zones/{id}/actions/testOrigin", web.RecordAction(zones.TestOrigin))
	may(
		model.ActionValidatePolicy,
	).Post("/api/waf.zones/{id}/actions/validatePolicy", web.RecordAction(zones.ValidatePolicy))
	may(
		model.ActionSyncConfigState,
	).Post("/api/waf.zones/{id}/actions/syncConfigState", web.RecordAction(zones.SyncConfigState))
	may(
		model.ActionApplyPreset,
	).Post("/api/waf.zones/{id}/actions/applyPreset", web.RecordActionWith(zones.ApplyPreset))
	may(
		model.ActionEnableUnderAttack,
	).Post("/api/waf.zones/{id}/actions/enableUnderAttack", web.RecordActionWith(zones.EnableUnderAttack))
	may(
		model.ActionDisableUnderAttack,
	).Post("/api/waf.zones/{id}/actions/disableUnderAttack", web.RecordAction(zones.DisableUnderAttack))
	may(
		model.ActionNewOriginKey,
	).Post("/api/waf.zones/{id}/actions/newOriginKey", web.RecordAction(zones.NewOriginKey))
	may(
		model.ActionCheckOriginLock,
	).Post("/api/waf.zones/{id}/actions/checkOriginLock", web.RecordAction(zones.CheckOriginLock))
	may(
		model.ActionSkipOriginLock,
	).Post("/api/waf.zones/{id}/actions/skipOriginLock", web.RecordActionWith(zones.SkipOriginLock))
	may(
		model.ActionRemoveZone,
	).Post("/api/waf.zones/{id}/actions/remove", web.RecordAction(zones.Remove))
	may(
		model.ActionRestoreZone,
	).Post("/api/waf.zones/{id}/actions/restore", web.RecordAction(zones.Restore))
	may(
		model.ActionCommonRules,
	).Post("/api/waf.zones/{id}/actions/commonRules", web.RecordAction(zones.CommonRules))
	may(
		model.ActionSetZoneGroup,
	).Post("/api/waf.zones/{id}/actions/setZoneGroup", web.RecordActionWith(zones.SetZoneGroup))
	may(
		model.ActionOfferTransfer,
	).Post("/api/waf.zones/{id}/actions/offerTransfer", web.RecordAction(zones.OfferTransfer))
	may(
		model.ActionCancelTransfer,
	).Post("/api/waf.zones/{id}/actions/cancelTransfer", web.RecordAction(zones.CancelTransfer))

	// Actions on zones as a whole.
	may(
		model.ActionOriginLockGuide,
	).Post("/api/waf.zones/actions/originLockGuide", web.CollectionAction(zones.OriginLockGuide))
	may(
		model.ActionExportData,
	).Post("/api/waf.zones/actions/exportData", web.CollectionAction(zones.ExportData))
	may(
		model.ActionResolveHostname,
	).Post("/api/waf.zones/actions/resolveHostname", web.CollectionActionWith(zones.ResolveHostname))
	may(
		model.ActionProbeOrigin,
	).Post("/api/waf.zones/actions/probeOrigin", web.CollectionActionWith(zones.ProbeOrigin))
	may(
		model.ActionPlanUsage,
	).Post("/api/waf.zones/actions/planUsage", web.CollectionActionWith(zones.PlanUsage))
	may(
		model.ActionAcceptTransfer,
	).Post("/api/waf.zones/actions/acceptTransfer", web.CollectionActionWith(zones.AcceptTransfer))
}
