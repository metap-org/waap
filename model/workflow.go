package model

// Workflow states and transition actions. A state is the value of the entity's StateField; an
// action is what CrudService.Transition takes. Two different things share some words ("run" is both
// the scan job's workflow transition and its declared action) — the entity-prefixed names keep them apart.

// waf.zones (StateField "status").
const (
	ZoneStatusPending   = "pending"
	ZoneStatusActive    = "active"
	ZoneStatusPaused    = "paused"
	ZoneStatusSuspended = "suspended"
	// ZoneStatusRemoved: removed by its account (ADR-0055); restorable for ZoneRestoreWindowDays.
	ZoneStatusRemoved = "removed"

	ZoneActivate = "activate"
	ZonePause    = "pause"
	ZoneResume   = "resume"
	ZoneSuspend  = "suspend"
	// ZoneRemove and ZoneRestore are run by the actions of the same name only.
	ZoneRemove  = "remove"
	ZoneRestore = "restore"
)

// ZoneRestoreWindowDays is how long a removed zone keeps its configuration and can be restored.
const ZoneRestoreWindowDays = 30

// OnboardingReminderDays are the days after a zone is created on which a zone still pending is
// reminded about (UC-28); OnboardingClaimDays is when a zone whose domain is still unverified gives
// its claim up (it is removed, so restorable for ZoneRestoreWindowDays).
var OnboardingReminderDays = []int{1, 3, 7}

const OnboardingClaimDays = 14

// FourEyesNoticeDays is how often the people left to approve in an account under four-eyes that
// lacks a second approver are told so.
const FourEyesNoticeDays = 7

// FourEyesApprovers is how many people must be able to approve under four-eyes.
const FourEyesApprovers = 2

// ZoneTransferWindowDays is how long a transfer code is good for (ADR-0058).
const ZoneTransferWindowDays = 7

// waf.scan_jobs (StateField "status"). Not terminal: a job can run again.
const (
	ScanJobIdle      = "idle"
	ScanJobQueued    = "queued"
	ScanJobRunning   = "running"
	ScanJobCompleted = "completed"
	ScanJobFailed    = "failed"

	ScanJobRun      = "run"
	ScanJobStart    = "start"
	ScanJobComplete = "complete"
	ScanJobFail     = "fail"
)

// waf.scan_findings (StateField "remediationStatus").
const (
	FindingOpen          = "open"
	FindingConfirmed     = "confirmed"
	FindingFixed         = "fixed"
	FindingFalsePositive = "falsePositive"
	FindingAccepted      = "accepted"

	FindingConfirm           = "confirm"
	FindingMarkFixed         = "markFixed"
	FindingMarkFalsePositive = "markFalsePositive"
	FindingAccept            = "accept"
	FindingReopen            = "reopen" // fixed -> open, when a scan reports the finding again
)

// waf.incidents (StateField "status").
const (
	IncidentOpen         = "open"
	IncidentAcknowledged = "acknowledged"
	IncidentMitigating   = "mitigating"
	IncidentResolved     = "resolved"

	IncidentAcknowledge     = "acknowledge"
	IncidentStartMitigating = "startMitigating"
	IncidentResolve         = "resolve"
)

// waf.false_positive_reports (StateField "status"): a report is open until someone decides.
const (
	FalsePositiveOpen      = "open"
	FalsePositiveDismissed = "dismissed"
	FalsePositiveResolved  = "resolved"

	FalsePositiveDismiss = "dismiss"
	FalsePositiveResolve = "resolve"
)

// waf.change_requests status. Only the change request's own actions move it (no workflow: every
// write to the entity from a client is refused).
const (
	ChangeDraft         = "draft"
	ChangePendingReview = "pendingReview"
	ChangePublished     = "published"
	ChangeRejected      = "rejected"
	ChangeCancelled     = "cancelled"
)

// waf.change_requests decision.
const (
	DecisionApproved      = "approved"
	DecisionSelfConfirmed = "selfConfirmed"
	DecisionRejected      = "rejected"
)

// waf.accounts changeControl: how a change that affects traffic reaches the account's zones. Empty
// means off.
const (
	ChangeControlOff      = "off"
	ChangeControlReview   = "review"   // through a change request; the author may confirm their own
	ChangeControlFourEyes = "fourEyes" // through a change request that someone else approves
)

// waf.accounts (StateField "status"): closing is final.
const (
	AccountActive = "active"
	AccountClosed = "closed"

	AccountClose = "close"
)

// waf.domains verificationStatus / verificationMethod, and waf.zones dnsRoutingStatus.
const (
	VerificationUnverified     = "unverified"
	VerificationVerified       = "verified"
	VerificationMethodDNSTxt   = "dnsTxt"
	VerificationMethodHTTPFile = "httpFile"

	DNSRouted    = "routed"
	DNSNotRouted = "notRouted"
)

// What an alert policy watches (waf.alert_policies.kind). Events is the default: thresholdCount
// events on one zone within windowMinutes. RolloutStalled: a zone's newest config version that no
// edge node set has run everywhere windowMinutes after it was published (UC-47).
const (
	AlertKindEvents         = "events"
	AlertKindRolloutStalled = "rolloutStalled"
	// AlertKindEnforcementPending reminds weekly about a zone that has only logged for over a week
	// (ADR-0053, D10).
	AlertKindEnforcementPending = "enforcementPending"
)

// The origin key slots of a zone (waf.zones.originKeySlot): the edge sends the key in the named
// slot; no slot, no lock (ADR-0051).
const (
	OriginKeySlotA = "a"
	OriginKeySlotB = "b"
)

// RoleControlPlane is the user c-config-distributor logs in as. It is the only role that reads a
// zone's origin keys (ADR-0051).
const RoleControlPlane = "control_plane"

// What checkOriginLock found (waf.zones.originLock, ADR-0051), or that a person skipped the lock.
const (
	// OriginLockExposed: the origin answered a request that did not come through the edge.
	OriginLockExposed = "exposed"
	// OriginLockLocked: it refused that request, and accepts the edge's key when the zone has one.
	OriginLockLocked = "locked"
	// OriginLockEdgeRefused: it refused the edge's key too, so the site is down behind the edge.
	OriginLockEdgeRefused = "edgeRefused"
	// OriginLockSkipped: a person chose not to lock the origin, with a reason.
	OriginLockSkipped = "skipped"
)

// HeaderOriginAuth carries a zone's origin key to its origin (the edge's e-edge/proxy has its copy).
const HeaderOriginAuth = "X-Waf-Origin-Auth"

// A firewall rule's mode (waf.firewall_rules.mode, ADR-0053): enforce (the default) acts when the
// zone enforces; logOnly only reports what it would do.
const (
	RuleModeEnforce = "enforce"
	RuleModeLogOnly = "logOnly"
)

// What triggered a security event (waf.security_events.triggeredBy), as the edge reports it.
const (
	TriggeredByDDoSPolicy   = "ddosPolicy"
	TriggeredByFirewallRule = "firewallRule"
	TriggeredByUnderAttack  = "underAttack"
	// TriggeredByCDNOnly: a request that did not come through the zone's own CDN (ADR-0054).
	TriggeredByCDNOnly = "cdnOnly"
)

// Where a zone's client address comes from (waf.zones.clientIpSource, ADR-0054): the address that
// connected, or the header of the customer's own CDN.
const (
	ClientIPDirect = "direct"
	ClientIPCDN    = "cdn"
)

// How the edge reaches an origin (waf.zones.originProtocol): http when nothing says otherwise
// (ADR-0056).
const (
	OriginHTTP  = "http"
	OriginHTTPS = "https"
)

// Whether the edge checks an https origin's certificate (waf.zones.originTlsMode, ADR-0056). Strict
// is what an empty mode means; noVerify needs a reason (waf.zones.originTlsNote).
const (
	OriginTLSStrict   = "strict"
	OriginTLSNoVerify = "noVerify"
)

// HSTS limits (RFC 6797, ADR-0056): a max-age of at most two years, and what browser preload lists
// ask for (includeSubDomains and at least a year).
const (
	HSTSMaxAgeLimit      = 2 * 365 * 24 * 60 * 60
	HSTSPreloadMinMaxAge = 365 * 24 * 60 * 60
)

// The CDN in front of a zone (waf.zones.cdnProvider). The ranges of each named one are the
// operator's (CDNPreset); custom has only the ranges the customer declares.
const (
	CDNCloudflare = "cloudflare"
	CDNFastly     = "fastly"
	CDNCloudFront = "cloudfront"
	CDNCustom     = "custom"
)

// A zone's protection mode (waf.zones.protectionMode): monitor holds back every firewall rule of the
// customer; enforce lets each rule's own mode decide. DDoS policies and IP lists act in both.
const (
	ProtectionMonitor = "monitor"
	ProtectionEnforce = "enforce"
)
