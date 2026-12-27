// Package model names what the services of this product share: entity names, the field names that
// tie entities together, and the actions entities declare. Each was a string literal retyped in
// every service, gateway and worker that touched it; a typo in one only showed up at run time.
// Declare a name here once and import it. Standard library only.
package model

import (
	"strconv"
	"time"
)

// Entity names (EntityDefinition.Name).
const (
	Zones              = "waf.zones"
	Domains            = "waf.domains"
	Accounts           = "waf.accounts"
	ZoneGroups         = "waf.zone_groups"
	Plans              = "waf.plans"
	Subscriptions      = "waf.subscriptions"
	PlanChanges        = "waf.plan_change_requests"
	DdosPolicies       = "waf.ddos_policies"
	FirewallRules      = "waf.firewall_rules"
	IPAccessLists      = "waf.ip_access_lists"
	PolicyVersions     = "waf.policy_versions"
	ConfigVersions     = "waf.config_versions"
	ChangeRequests     = "waf.change_requests"
	ScanJobs           = "waf.scan_jobs"
	ScanFindings       = "waf.scan_findings"
	AlertPolicies      = "waf.alert_policies"
	AlertNotifications = "waf.alert_notifications"
	Incidents          = "waf.incidents"
	FalsePositives     = "waf.false_positive_reports"
	SecurityEvents     = "waf.security_events" // a read model served from the analytics plane
)

// Scope types (metadata scopes: a role held only inside one).
const ScopeAccount = "account"

// ScopeZone is the scope of one zone.
const ScopeZone = "zone"

// ScopeZoneGroup is the scope of the zones in one zone group (ADR-0059).
const ScopeZoneGroup = "zone_group"

// ScopeZoneHistory is the scope of what happened to a zone while in one account (scans, findings,
// incidents, configuration versions, change requests): nobody is assigned a role on it, it comes with
// a role on the zone.
const ScopeZoneHistory = "zone_history"

// ZoneHistoryID is the id of a ScopeZoneHistory scope, the form m-management/zonehistory computes.
func ZoneHistoryID(account, zone string) string { return account + "/" + zone }

// How many zone groups an account has, and zones a group: a caller's zones are named in every query
// and read token of theirs.
const (
	MaxZoneGroupsPerAccount = 100
	MaxZonesPerGroup        = 200
)

// ZoneSince is how a read token for the Analytics plane names a zone whose events may be read only
// from at on: "<zone>@<unix milliseconds>". a-api/events reads it (the two modules share no
// package; a test on each side pins it). An Analytics plane that does not know the form matches no
// zone by it.
func ZoneSince(zone string, at time.Time) string {
	return zone + "@" + strconv.FormatInt(at.UnixMilli(), 10)
}

// Field names shared across entities.
const (
	FieldZoneID   = "zoneId"
	FieldDomainID = "domainId"
)

// Actions declared on entities (EntityDefinition.Actions).
const (
	ActionVerifyDNS          = "verifyDns"       // zones, domains
	ActionTestOrigin         = "testOrigin"      // zones
	ActionSyncConfigState    = "syncConfigState" // zones
	ActionEnableUnderAttack  = "enableUnderAttack"
	ActionDisableUnderAttack = "disableUnderAttack"
	ActionNewOriginKey       = "newOriginKey"
	ActionCheckOriginLock    = "checkOriginLock"
	ActionSkipOriginLock     = "skipOriginLock"
	ActionOriginLockGuide    = "originLockGuide"
	ActionRollback           = "rollback"                  // policy_versions
	ActionCreateChange       = "createChangeRequest"       // zones: draft a change to the zone's policy
	ActionCreateGlobalChange = "createGlobalChangeRequest" // change_requests (entity scope): draft a change to the global records
	ActionReviseChange       = "revise"                    // change_requests: the author replaces the draft's operations
	ActionSubmitChange       = "submit"                    // change_requests: the author asks for the diff to be approved
	ActionApproveChange      = "approve"                   // change_requests: approve and publish (or confirm one's own)
	ActionRejectChange       = "reject"                    // change_requests
	ActionCancelChange       = "cancel"                    // change_requests
	ActionExportData         = "exportData"                // zones (entity scope): the configuration as one document
	ActionResolveHostname    = "resolveHostname"           // zones (entity scope): what a hostname resolves to now
	ActionProbeOrigin        = "probeOrigin"               // zones (entity scope): can this origin be reached, before the zone exists
	ActionApplyPreset        = "applyPreset"               // zones: give the zone a starting set of protections
	ActionValidatePolicy     = "validatePolicy"            // zones: check a zone's rules before they matter
	ActionPlanUsage          = "planUsage"                 // zones (entity scope): the account's plan and what it uses
	ActionReadiness          = "enforcementReadiness"      // zones: what the held-back rules would have done (ADR-0053)
	ActionEnableEnforcement  = "enableEnforcement"         // zones: enforce the zone and choose which rules block
	ActionCDNPresets         = "cdnPresets"                // zones (entity scope): the CDN providers' headers and ranges (ADR-0054)
	ActionClientIPCheck      = "clientIpCheck"             // zones: do events still carry the CDN's addresses?
	ActionRemoveZone         = "remove"                    // zones: remove, freeing the hostname (ADR-0055)
	ActionRestoreZone        = "restore"                   // zones: bring a removed zone back within 30 days
	ActionApproverStatus     = "approverStatus"            // accounts: who could approve under its change control
	ActionOfferTransfer      = "offerTransfer"             // zones: a one-time code that hands the zone to another account (ADR-0058)
	ActionCancelTransfer     = "cancelTransfer"            // zones: withdraw the code
	ActionAcceptTransfer     = "acceptTransfer"            // zones (entity scope): take a zone into an account with its code
	ActionCommonRules        = "commonRules"               // zones: how many rules for every zone apply to it (ADR-0059)
	ActionSetZoneGroup       = "setZoneGroup"              // zones: put the zone in a group of its account, or out of one (ADR-0059)
	ActionRequestPlan        = "requestPlanChange"         // plan_change_requests (entity scope): an account asks for another plan
	ActionMyPlanRequests     = "myPlanRequests"            // plan_change_requests (entity scope): the caller's own requests
	ActionDecidePlan         = "decide"                    // plan_change_requests (record scope): approve or reject
	ActionRun                = "run"                       // scan_jobs
	ActionTest               = "test"                      // alert_policies
	ActionEvaluate           = "evaluate"                  // alert_policies
	ActionCorrelate          = "correlate"                 // incidents
	ActionClaim              = "claim"                     // incidents, scan_findings (record scope): assign to me
)

// DefaultAccountSlug names the account zones fall into when none is chosen.
const DefaultAccountSlug = "default"

// SingleTenantID is the one tenant id waap runs under. waap has no tenants: every service runs in
// single-database mode (metap TENANCY_MODE=single) and metap still wants an id to put in a token and
// a row, so this is it, defined once. Customers are accounts (waf.accounts), not tenants.
const SingleTenantID = "00000000-0000-4000-8000-000000000001"

// Error codes this product adds to metap's (errcode): returned to the portal, which switches on them.
const (
	ErrScanAlreadyInProgress     = "scan_already_in_progress"
	ErrScannerUnavailable        = "scanner_unavailable"
	ErrReferenceCheckUnavailable = "reference_check_unavailable"
	ErrPlanLimitReached          = "plan_limit_reached"
	ErrTooManyFindings           = "too_many_findings"
	ErrScanNotRunnable           = "scan_not_running"
	ErrAccountInUse              = "account_in_use"
	ErrZoneNotActive             = "zone_not_active"
	ErrZoneNotVerified           = "zone_not_verified"
	ErrAccountClosed             = "account_closed"
	ErrChangeRequestRequired     = "change_request_required"
	ErrChangeRequestStale        = "change_request_stale"
	ErrChangeRequestState        = "change_request_state"
	ErrChangeRequestNotReady     = "change_request_not_ready"
	ErrSelfApproval              = "self_approval_refused"
	ErrAlreadyClosed             = "already_closed"
	// A removed zone is not changed, and its hostname may be taken by the time it is restored.
	ErrZoneRemoved    = "zone_removed"
	ErrHostnameTaken  = "hostname_taken"
	ErrRestoreExpired = "restore_expired"
	// Moving a zone to another account (ADR-0058).
	ErrTransferCode      = "transfer_code_invalid"
	ErrTransferSame      = "transfer_same_account"
	ErrZoneGroupNotEmpty = "zone_group_not_empty"
	ErrZoneGroupFull     = "zone_group_full"
	ErrZoneGroupLimit    = "zone_group_limit"
	ErrTransferPending   = "transfer_pending"
)

// List page sizes: the MaxLimit of an entity's list views. Most entities cap at DefaultMaxListLimit;
// the ones a zone's detail page shows in full (rules, access lists, domains) allow more.
const (
	DefaultMaxListLimit = 50
	LargeMaxListLimit   = 100
)
