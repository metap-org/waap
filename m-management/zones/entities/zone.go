// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.zones — the anchor entity every other config entity (DdosPolicy, FirewallRule) hangs off
// via a zoneId reference.
//
// hasConfig is a technical field, not a business one: PolicyCondition (the grammar
// WorkflowTransition.Guard is written in) can only compare one attribute against a literal — it
// has no count/aggregate operator over a zone's related DdosPolicy/FirewallRule records. So the
// "can't activate an empty zone" guard can't read those related records directly; instead the
// app layer (routes.SyncConfigState) flips hasConfig to true whenever a DdosPolicy or
// FirewallRule is created for this zone (and back to false if the last one is deleted), and the
// activate guard below just checks that flag.
//
// verificationStatus gates activate alongside hasConfig — proves the customer controls the
// hostname before edge-plane ever routes traffic for it. verificationStatus stays here as a
// technical mirror field, kept in sync by netcheck.VerifyDomain's cascade — see domain.go's own
// doc comment. domainId is set automatically by guardedbackend.resolveDomainID at create time
// from the hostname's apex — never chosen by hand.
package entities

import (
	"encoding/json"

	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func ZoneEntity() metadata.EntityDefinition {
	hostname := metadata.NewField(model.FieldHostname, "Hostname", metadata.KindString).
		Require().
		Index().
		Sort()
	hostname.Unique = metadata.Ptr(true)
	// A hostname is served by exactly one zone in the database.
	hostname.Searchable = metadata.Ptr(true)

	// Each check says what is missing and where to fix it; the first one that fails is reported
	// (and shown on the disabled Activate action before anyone clicks it).
	activateGuard := permission.AllCondition(
		permission.AttributeCondition(model.FieldVerificationStatus, permission.OpEq, permission.LiteralValue(json.RawMessage(`"verified"`))).
			WithMessage("The zone's domain is not verified yet. Verify it on the Domains page first.").
			WithMessageKey("waf.guards.zoneDomainNotVerified"),
		permission.AttributeCondition(model.FieldHasConfig, permission.OpEq, permission.LiteralValue(json.RawMessage("true"))).
			WithMessage("The zone has no protection config yet. Add a DDoS policy or a firewall rule first.").
			WithMessageKey("waf.guards.zoneNoProtectionConfig"),
	)

	return metadata.EntityDefinition{
		Name:      model.Zones,
		Label:     "Zone",
		TableName: reconciler.TableNameFor(model.Zones),
		Fields: []metadata.EntityField{
			hostname,
			metadata.NewField(model.FieldOriginAddress, "Origin Address", metadata.KindString).
				Require(),
			// How the edge reaches the origin (UC-24). Empty protocol means https, empty port the
			// protocol's own, empty host header the zone's hostname.
			metadata.EnumField(
				model.FieldOriginProtocol,
				"Origin Protocol",
				model.OriginHTTP,
				model.OriginHTTPS,
			),
			metadata.NewField(model.FieldOriginPort, "Origin Port", metadata.KindNumber),
			metadata.NewField(
				model.FieldOriginHostHeader,
				"Origin Host Header",
				metadata.KindString,
			),
			// The last origin connectivity check, kept so onboarding can show where a person got to.
			metadata.NewField(
				model.FieldOriginCheckedAt,
				"Origin Checked At",
				metadata.KindDatetime,
			),
			metadata.NewField(model.FieldOriginReachable, "Origin Reachable", metadata.KindBoolean),
			// Free labels for finding zones (UC-34): a JSON array of short strings.
			metadata.NewField(model.FieldTags, "Tags", metadata.KindJSON),
			metadata.EnumField(
				model.FieldStatus,
				"Status",
				model.ZoneStatusPending,
				model.ZoneStatusActive,
				model.ZoneStatusPaused,
				model.ZoneStatusSuspended,
				model.ZoneStatusRemoved,
			).
				Index(),
			// A removed zone (ADR-0055): when, and the hostname it gave up (its hostname is then
			// <id>.removed.invalid, so another zone can take the name). Written by remove/restore only.
			metadata.NewField(model.FieldRemovedAt, "Removed at", metadata.KindDatetime).Sort(),
			metadata.NewField(model.FieldRemovedHostname, "Removed hostname", metadata.KindString),
			// Onboarding reminders sent for a pending zone (UC-28). Written by the reminder pass only.
			metadata.NewField(
				model.FieldOnboardingReminders,
				"Onboarding reminders sent",
				metadata.KindNumber,
			),
			metadata.NewField(
				model.FieldOnboardingRemindedAt,
				"Last onboarding reminder",
				metadata.KindDatetime,
			),
			// A zone offered to another account (ADR-0058). Written by offerTransfer, cancelTransfer
			// and acceptTransfer only; the code itself is never stored.
			metadata.NewField(model.FieldTransferCodeHash, "Transfer code (SHA-256)", metadata.KindString).
				Index(),
			metadata.NewField(
				model.FieldTransferExpiresAt,
				"Transfer offered until",
				metadata.KindDatetime,
			),
			metadata.NewField(
				model.FieldTransferOfferedBy,
				"Transfer offered by",
				metadata.KindString,
			),
			// When the zone came from another account; a role in this account reads no older event of it.
			metadata.NewField(model.FieldTransferredAt, "Transferred at", metadata.KindDatetime),
			metadata.EnumField(
				model.FieldProtectionMode,
				"Protection Mode",
				model.ProtectionMonitor,
				model.ProtectionEnforce,
			).
				Require().
				Index().
				WithWidget(metadata.WidgetRadio),
			// When the zone went to monitor (ADR-0053); written by the server, empty while it enforces.
			metadata.NewField(model.FieldMonitorSince, "Monitor since", metadata.KindDatetime),
			// Where the client's address comes from (ADR-0054): the address that connected, or the
			// header of the customer's own CDN, believed only from its ranges (the provider's preset
			// plus trustedRanges). Traffic settings: under change control.
			metadata.EnumField(
				model.FieldClientIPSource,
				"Client IP source",
				model.ClientIPDirect,
				model.ClientIPCDN,
			),
			metadata.EnumField(
				model.FieldCDNProvider,
				"CDN",
				model.CDNCloudflare,
				model.CDNFastly,
				model.CDNCloudFront,
				model.CDNCustom,
			),
			metadata.NewField(model.FieldClientIPHeader, "Client IP header", metadata.KindString),
			metadata.NewField(model.FieldTrustedRanges, "CDN ranges", metadata.KindJSON),
			metadata.NewField(model.FieldCDNOnly, "Only through the CDN", metadata.KindBoolean),
			// TLS settings (ADR-0056): whether an https origin's certificate is checked (noVerify
			// needs a reason), HSTS (absent: none) and the redirect to https. Traffic settings: under
			// change control.
			metadata.EnumField(
				model.FieldOriginTLSMode,
				"Origin TLS",
				model.OriginTLSStrict,
				model.OriginTLSNoVerify,
			),
			metadata.NewField(
				model.FieldOriginTLSNote,
				"Why the origin is not checked",
				metadata.KindString,
			),
			metadata.NewField(model.FieldHSTSMaxAge, "HSTS max-age", metadata.KindNumber),
			metadata.NewField(
				model.FieldHSTSIncludeSubdomains,
				"HSTS includes subdomains",
				metadata.KindBoolean,
			),
			metadata.NewField(model.FieldHSTSPreload, "HSTS preload", metadata.KindBoolean),
			metadata.NewField(model.FieldHTTPSRedirect, "Always use HTTPS", metadata.KindBoolean),
			metadata.NewField(model.FieldConfigVersion, "Config Version", metadata.KindNumber).
				Sort(),
			// Under Attack mode is on until this time (UC-50). Written only by its two actions.
			metadata.NewField(
				model.FieldUnderAttackUntil,
				"Under Attack Until",
				metadata.KindDatetime,
			),
			// The origin lock (ADR-0051). The keys are read by the control plane only
			// (guard.HideOriginKeys) and written by newOriginKey only; the slot the edge sends is a
			// traffic setting, so a change to it goes through change control.
			metadata.NewField(model.FieldOriginKeyA, "Origin key A", metadata.KindString),
			metadata.NewField(model.FieldOriginKeyB, "Origin key B", metadata.KindString),
			metadata.NewField(
				model.FieldOriginKeyAHint,
				"Origin key A (last 4)",
				metadata.KindString,
			),
			metadata.NewField(
				model.FieldOriginKeyBHint,
				"Origin key B (last 4)",
				metadata.KindString,
			),
			metadata.EnumField(
				model.FieldOriginKeySlot,
				"Origin key in use",
				model.OriginKeySlotA,
				model.OriginKeySlotB,
			),
			// The last origin lock check (checkOriginLock) or a person's skip (skipOriginLock).
			metadata.EnumField(
				model.FieldOriginLock,
				"Origin lock",
				model.OriginLockExposed,
				model.OriginLockLocked,
				model.OriginLockEdgeRefused,
				model.OriginLockSkipped,
			),
			metadata.NewField(
				model.FieldOriginLockCheckedAt,
				"Origin lock checked at",
				metadata.KindDatetime,
			),
			metadata.NewField(model.FieldOriginLockNote, "Origin lock note", metadata.KindString),
			metadata.NewField(model.FieldHasConfig, "Has Config", metadata.KindBoolean),
			metadata.RefField(model.FieldDomainID, "Domain", model.Domains, "apexDomain").
				Require().
				Index(),
			// Optional: zones created before accounts existed have none. New ones are given the
			// chosen account, or the tenant's default one (guardedbackend).
			metadata.RefField(model.FieldAccountID, "Account", model.Accounts, "name").Index(),
			// The group of the account whose people look after the zone (ADR-0059). Written by
			// setZoneGroup, and when the zone is created.
			metadata.RefField(model.FieldZoneGroupID, "Zone group", model.ZoneGroups, "name").
				Index(),
			metadata.EnumField(model.FieldVerificationStatus, "Verification Status", model.VerificationUnverified, model.VerificationVerified).
				Index(),
			metadata.EnumField(
				model.FieldDNSRoutingStatus,
				"DNS Routing Status",
				model.DNSNotRouted,
				model.DNSRouted,
				"unknown",
			),
			metadata.NewField(model.FieldLastDNSCheckAt, "Last DNS Check At", metadata.KindDatetime).
				Sort(),
		},
		ListViews: []metadata.EntityListView{
			{
				Name:  "default",
				Label: "Default",
				Fields: []string{
					"hostname",
					"status",
					"protectionMode",
					"verificationStatus",
					"dnsRoutingStatus",
					"hasConfig",
					"configVersion",
				},
				// domainId and accountId are filtered by code too (the verify cascade, closing an account):
				// a filter that is not listed here is refused.
				Filters: []string{
					"hostname",
					"status",
					"protectionMode",
					model.FieldDomainID,
					model.FieldAccountID,
					model.FieldZoneGroupID,
					// acceptTransfer finds the offered zone by its code.
					model.FieldTransferCodeHash,
				},
				// hostname (which zone) and status (is it even protecting anything) are the 2
				// columns nobody should be able to hide from this list.
				RequiredFields: []string{"hostname", "status"},
				DefaultSort:    metadata.Ptr("-createdAt"),
				MaxLimit:       model.DefaultMaxListLimit,
			},
		},
		// What its lists filter on, then sort by (metap v1.3.0): one index serves the page.
		Indexes: []metadata.EntityIndex{
			{Fields: []string{model.FieldAccountID, "-createdAt"}},
		},
		Workflow: &metadata.EntityWorkflow{
			// No terminal state: a suspended zone can be activated again (the same guard applies, so
			// it still needs a verified domain and some protection config). Suspending is not a
			// dead end; an admin who suspends a zone by mistake, or a provider who lifts a
			// suspension, must be able to bring it back.
			StateField:     model.FieldStatus,
			InitialState:   model.ZoneStatusPending,
			TerminalStates: []string{},
			Transitions: []metadata.WorkflowTransition{
				{
					Action: model.ZoneActivate,
					From:   model.ZoneStatusPending,
					To:     model.ZoneStatusActive,
					Label:  "Activate",
					Guard:  &activateGuard,
				},
				{
					Action: model.ZoneActivate,
					From:   model.ZoneStatusSuspended,
					To:     model.ZoneStatusActive,
					Label:  "Activate",
					Guard:  &activateGuard,
				},
				{
					Action: model.ZonePause,
					From:   model.ZoneStatusActive,
					To:     model.ZoneStatusPaused,
					Label:  "Pause",
				},
				{
					Action: model.ZoneResume,
					From:   model.ZoneStatusPaused,
					To:     model.ZoneStatusActive,
					Label:  "Resume",
				},
				{
					Action: model.ZoneSuspend,
					From:   model.ZoneStatusActive,
					To:     model.ZoneStatusSuspended,
					Label:  "Suspend",
				},
				{
					Action: model.ZoneSuspend,
					From:   model.ZoneStatusPaused,
					To:     model.ZoneStatusSuspended,
					Label:  "Suspend",
				},
				// Run by the remove and restore actions only (the zone service refuses them as
				// plain transitions): they free and take back the hostname, cancel pending changes.
				metadata.Transition(
					model.ZoneRemove,
					model.ZoneStatusPending,
					model.ZoneStatusRemoved,
					"Remove",
				),
				metadata.Transition(
					model.ZoneRemove,
					model.ZoneStatusActive,
					model.ZoneStatusRemoved,
					"Remove",
				),
				metadata.Transition(
					model.ZoneRemove,
					model.ZoneStatusPaused,
					model.ZoneStatusRemoved,
					"Remove",
				),
				metadata.Transition(
					model.ZoneRemove,
					model.ZoneStatusSuspended,
					model.ZoneStatusRemoved,
					"Remove",
				),
				metadata.Transition(
					model.ZoneRestore,
					model.ZoneStatusRemoved,
					model.ZoneStatusPending,
					"Restore",
				),
			},
		},
		// A role held only inside an account reaches the zones of that account.
		Scopes: []permission.ScopeBinding{
			metadata.Scope(model.ScopeAccount, model.FieldAccountID),
			// What a new zone is judged by, before it has an id.
			metadata.Scope(model.ScopeZoneGroup, model.FieldZoneGroupID),
			metadata.ScopeSelf(model.ScopeZone),
		},
		// The origin keys never enter the audit trail, only their hints; nor does a transfer code's hash.
		Audit: &metadata.EntityAuditConfig{
			Enabled: true,
			RedactedFields: []string{
				model.FieldOriginKeyA,
				model.FieldOriginKeyB,
				model.FieldTransferCodeHash,
			},
		},
		Actions: []metadata.EntityAction{
			// Removing a zone (ADR-0055) needs the right to delete it; it is not under change
			// control (as deleting was not), and it is audited.
			{
				Name:        model.ActionRemoveZone,
				Label:       "Remove zone",
				Description: "Stops protecting the zone and frees its hostname; restorable for 30 days.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "delete",
			},
			{
				Name:        model.ActionRestoreZone,
				Label:       "Restore zone",
				Description: "Brings a removed zone back, pending activation, if its hostname is still free.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			// Who reaches the zone changes with its group: the handler asks for the right to edit the
			// zone groups of the zone's account.
			{
				Name:        model.ActionSetZoneGroup,
				Label:       "Change zone group",
				Description: "Puts the zone in a group of its account, or takes it out of its group.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			// Moving a zone to another account (UC-82, ADR-0058): giving it away needs the right to
			// delete it; taking it needs the right to create a zone in the account it goes to, which
			// the handler checks against that account.
			{
				Name:        model.ActionOfferTransfer,
				Label:       "Offer transfer",
				Description: "Makes a one-time code, good for 7 days, that another account uses to take the zone.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "delete",
			},
			{
				Name:        model.ActionCancelTransfer,
				Label:       "Cancel transfer",
				Description: "Withdraws the zone's transfer code.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "delete",
			},
			{
				Name:        model.ActionAcceptTransfer,
				Label:       "Accept transfer",
				Description: "Takes a zone into an account with the code its current account gave.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "create",
			},
			{
				Name:        model.ActionCDNPresets,
				Label:       "CDN presets",
				Description: "The CDN providers a zone can sit behind, with their header and ranges.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "read",
			},
			{
				Name:        model.ActionClientIPCheck,
				Label:       "Check client IP source",
				Description: "Whether the last day's events still carry the CDN's addresses.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			// Staged enforcement (ADR-0053). The report reads events as the caller; enabling writes
			// through a change request (or at once without change control), checked as the caller.
			{
				Name:        model.ActionReadiness,
				Label:       "Enforcement readiness",
				Description: "What each held-back rule would have blocked in the last 7 days.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionEnableEnforcement,
				Label:       "Enable blocking",
				Description: "Enforces the zone with the chosen rules; the others stay log only.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			// Writes a new origin key into the slot the edge does not send, and shows it once.
			// Nothing reaches the edge until the slot is switched (a traffic setting).
			// Both reach the customer's origin from here or change the zone by themselves, so they
			// need the right to change the zone.
			{
				Name:        model.ActionCheckOriginLock,
				Label:       "Check origin lock",
				Description: "Asks the origin, from outside the edge, whether it still answers.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			{
				Name:        model.ActionSkipOriginLock,
				Label:       "Skip origin lock",
				Description: "Records that the origin stays open, and why.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			{
				Name:        model.ActionOriginLockGuide,
				Label:       "Origin lock guide",
				Description: "The header name and the edge's outbound addresses, for the origin's settings.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "read",
			},
			{
				Name:        model.ActionNewOriginKey,
				Label:       "New origin key",
				Description: "Makes a new origin lock key in the unused slot and shows it once.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			// Who may draft a change is decided by the operations in it: the handler refuses a caller
			// who may not make those writes.
			{
				Name:        model.ActionCreateChange,
				Label:       "Propose a policy change",
				Description: "Drafts a change to the zone's rules, DDoS policies and IP lists.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionVerifyDNS,
				Label:       "Verify DNS routing",
				Description: "Checks whether the zone hostname points at the edge.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			{
				Name:        model.ActionTestOrigin,
				Label:       "Test origin",
				Description: "One-shot connectivity check against the customer's origin.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "update",
			},
			{
				Name:        model.ActionValidatePolicy,
				Label:       "Check policy",
				Description: "Checks the zone's rules, DDoS policies and IP lists for mistakes. Changes nothing.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionCommonRules,
				Label:       "Common rules",
				Description: "Counts the rules and IP lists for every zone that apply to this one too.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionExportData,
				Label:       "Export data",
				Description: "Everything this tenant has configured, as one document.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "read",
			},
			{
				Name:        model.ActionResolveHostname,
				Label:       "Resolve hostname",
				Description: "What a hostname resolves to now, and a suggested origin.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "create",
			},
			{
				Name:        model.ActionProbeOrigin,
				Label:       "Probe origin",
				Description: "Checks an origin can be reached, before a zone exists for it.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "create",
			},
			{
				Name:        model.ActionApplyPreset,
				Label:       "Apply preset",
				Description: "Gives the zone a starting set of protections.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionPlanUsage,
				Label:       "Plan and usage",
				Description: "The tenant's plan, its limits and how much of them is used.",
				Scope:       metadata.ActionScopeEntity,
				Requires:    "read",
			},
			// "read" because the handler asks the real question: may this person change this zone's
			// firewall rules (zones/underattack.go).
			{
				Name:        model.ActionEnableUnderAttack,
				Label:       "Switch on Under Attack mode",
				Description: "Challenges every visitor without a clearance, for a limited time. Needs no approval.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionDisableUnderAttack,
				Label:       "Switch off Under Attack mode",
				Description: "Stops challenging every visitor.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
			{
				Name:        model.ActionSyncConfigState,
				Label:       "Sync config state",
				Description: "Recomputes hasConfig from the zone's policies and rules.",
				Scope:       metadata.ActionScopeRecord,
				Requires:    "read",
			},
		},
	}
}

func ZoneRelatedViews() []metadata.RelatedView {
	limit5 := uint32(5)
	limit10 := uint32(10)
	return []metadata.RelatedView{
		{
			Name:        "ddosPolicy",
			Label:       "DDoS Policy",
			Entity:      model.DdosPolicies,
			FilterField: model.FieldZoneID,
			Fields:      []string{"sensitivity", "action", "enabled"},
			Limit:       &limit5,
		},
		{
			Name:        "firewallRules",
			Label:       "Firewall Rules",
			Entity:      model.FirewallRules,
			FilterField: model.FieldZoneID,
			Fields:      []string{"name", "ruleType", "action"},
			Limit:       &limit10,
		},
		{
			Name:        "scanJobs",
			Label:       "Recent Scan Jobs",
			Entity:      model.ScanJobs,
			FilterField: model.FieldZoneID,
			Fields:      []string{"scanType", "status"},
			Limit:       &limit5,
		},
		{
			Name:        "incidents",
			Label:       "Recent Incidents",
			Entity:      model.Incidents,
			FilterField: model.FieldZoneID,
			Fields:      []string{"title", "severity", "status"},
			Limit:       &limit5,
		},
	}
}

// ZoneFieldDisplayHints mirrors primitives.tsx's TONES zone-status mapping, so waf.zones' status
// reads the same colour on the generic escape-hatch screen as it does on the product's own
// StatusBadge.
func ZoneFieldDisplayHints() []metadata.FieldDisplayHint {
	return []metadata.FieldDisplayHint{
		{Field: "status", EnumTones: map[string]string{
			"active":    "default",
			"pending":   "secondary",
			"paused":    "outline",
			"suspended": "destructive",
		}},
		{
			Field:     "protectionMode",
			EnumTones: map[string]string{"monitor": "outline", "enforce": "default"},
		},
		{
			Field:     "verificationStatus",
			EnumTones: map[string]string{"verified": "default", "unverified": "outline"},
		},
		{
			Field:     "dnsRoutingStatus",
			EnumTones: map[string]string{"routed": "default", "notRouted": "outline"},
		},
	}
}

func init() {
	metadata.SubmitEntity(ZoneEntity)
	metadata.SubmitRelatedViews(model.Zones, ZoneRelatedViews)
	metadata.SubmitFieldDisplayHints(model.Zones, ZoneFieldDisplayHints)
}
