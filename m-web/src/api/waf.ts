/**
 * One typed seam between the portal's screens and the three pillar services.
 *
 * Everything here is either (a) the generic `metap` record API with WAF's entity names filled in,
 * or (b) one of the custom actions the services added for the work `docs/13-screen-api-map.md`
 * flagged as "phải tự code" (DNS verification, origin probe, scan dispatch, correlation, alert
 * delivery). Screens import from here rather than calling the transport directly so an entity name
 * or a field name is written once, in one file, instead of spread across a dozen components.
 *
 * Transport is REST (roadmap 116): generic record CRUD comes from `@metap/platform-ui`'s
 * `records.ts` (`/api/{entity}*`), the custom actions are each entity's declared actions
 * (`POST /api/{entity}[/{id}]/actions/{action}`). Both go through the API gateway
 * (`../../m-gateway`), which routes every entity to the service that serves it.
 */
import {
  createRecord,
  deleteRecord,
  fetchAllRecords,
  invokeAction,
  transitionRecord,
  updateRecord,
  useAggregate,
  useInvalidateRecords,
  useRecord,
  useRecords,
  type AggregateRow,
  type AggregateSpec,
  type ApiRecord,
  type SingleResponse,
  useAuth,
} from "@metap/platform-ui";
import { useQuery } from "@tanstack/react-query";

export const ENTITIES = {
  zones: "waf.zones",
  domains: "waf.domains",
  accounts: "waf.accounts",
  zoneGroups: "waf.zone_groups",
  plans: "waf.plans",
  subscriptions: "waf.subscriptions",
  planChanges: "waf.plan_change_requests",
  ddosPolicies: "waf.ddos_policies",
  firewallRules: "waf.firewall_rules",
  ipAccessLists: "waf.ip_access_lists",
  policyVersions: "waf.policy_versions",
  configVersions: "waf.config_versions",
  changeRequests: "waf.change_requests",
  scanJobs: "waf.scan_jobs",
  scanFindings: "waf.scan_findings",
  securityEvents: "waf.security_events",
  incidents: "waf.incidents",
  falsePositives: "waf.false_positive_reports",
  alertPolicies: "waf.alert_policies",
  alertNotifications: "waf.alert_notifications",
} as const;

/** A WAF record: metap's generic record with the entity's own `data` shape. */
export type WafRecord<TData = Record<string, unknown>> = ApiRecord<TData>;
export type ListResponse<T> = { data: ApiRecord<T>[] };
export type { AggregateSpec, AggregateRow, SingleResponse };

export type ZoneData = {
  hostname?: string;
  originAddress?: string;
  status?: string;
  protectionMode?: string;
  /** When the zone went to monitor (ADR-0053); written by the server, empty while it enforces. */
  monitorSince?: string | null;
  configVersion?: number;
  hasConfig?: boolean;
  /** Set automatically by `routes::zone_domain_guard` from the hostname's apex — never chosen by
   *  hand. Ownership verification itself lives on the `Domain` this points at (`DomainData`
   *  below); `verificationStatus` here is a technical mirror kept in sync by `verifyDomainDns`'s
   *  cascade, not something this app writes directly. */
  domainId?: string;
  verificationStatus?: string;
  dnsRoutingStatus?: string;
  lastDnsCheckAt?: string;
  originProtocol?: "http" | "https";
  originPort?: number;
  originHostHeader?: string;
  originCheckedAt?: string;
  originReachable?: boolean;
  tags?: string[];
  accountId?: string;
  /** The group of the account the zone is in (ADR-0059); written by setZoneGroup only. */
  zoneGroupId?: string | null;
  /** Under Attack mode is on until this time; written only by its two actions. */
  underAttackUntil?: string | null;
  /** Origin lock (ADR-0051). The keys themselves never reach the portal, only their last 4
   *  characters; the slot is which key the edge sends (a traffic setting, under change control). */
  originKeySlot?: OriginKeySlot | null;
  originKeyAHint?: string | null;
  originKeyBHint?: string | null;
  originLock?: OriginLockState | null;
  originLockCheckedAt?: string | null;
  originLockNote?: string | null;
  /** Where the client's address comes from (ADR-0054); traffic settings, under change control. */
  clientIpSource?: ClientIPSource | null;
  cdnProvider?: CDNProvider | null;
  clientIpHeader?: string | null;
  trustedRanges?: string[] | null;
  cdnOnly?: boolean | null;
  /** TLS settings (ADR-0056); traffic settings, under change control except the note. */
  originTlsMode?: OriginTLSMode | null;
  originTlsNote?: string | null;
  /** Absent: no HSTS; 0 sends max-age=0 to take a policy back. */
  hstsMaxAge?: number | null;
  hstsIncludeSubdomains?: boolean | null;
  hstsPreload?: boolean | null;
  httpsRedirect?: boolean | null;
  /** A removed zone (ADR-0055): when, and the hostname it gave up (its own is then a placeholder). */
  removedAt?: string | null;
  removedHostname?: string | null;
  /** A pending transfer offer (ADR-0058): until when, and by whom. The code is never readable. */
  transferExpiresAt?: string | null;
  transferOfferedBy?: string | null;
};

export type ClientIPSource = "direct" | "cdn";
export type OriginTLSMode = "strict" | "noVerify";
export type CDNProvider = "cloudflare" | "fastly" | "cloudfront" | "custom";

/** A CDN provider as the operator configured it: its header and ranges (may be empty). */
export type CDNPreset = {
  name: Exclude<CDNProvider, "custom">;
  header: string;
  ranges: string[];
  source?: string;
  updatedAt?: string;
};

export type ClientIPCheck = {
  verdict: "direct" | "noEvents" | "ok" | "headerNotRead" | "unknown";
  events: number;
  fromCdn: number;
  share: number;
  ranges: number;
};

export type OriginKeySlot = "a" | "b";
export type OriginLockState = "exposed" | "locked" | "edgeRefused" | "skipped";

/** A new origin key, shown this once. */
export type OriginKeyView = {
  key: string;
  hint: string;
  slot: OriginKeySlot;
  active: OriginKeySlot | "";
};

export type OriginLockView = {
  state: OriginLockState;
  withoutKey?: Record<string, unknown>;
  withKey?: Record<string, unknown>;
};

export type OriginLockGuide = {
  header: string;
  egressAddresses: string[];
  egressChangedAt?: string;
};

/** Onboarding is done (UC-31) when the hostname routes through the edge and the origin is locked,
 *  or a person recorded why it stays open. It never blocks protection. */
export function onboardingDone(zone: Zone): boolean {
  const lock = zone.data.originLock;
  return (
    zone.data.dnsRoutingStatus === "routed" &&
    (lock === "locked" || lock === "skipped")
  );
}

export type Zone = WafRecord<ZoneData>;

export type DomainData = {
  apexDomain?: string;
  verificationToken?: string;
  verificationMethod?: string;
  verificationStatus?: string;
};

export type Domain = WafRecord<DomainData>;

/* ------------------------------------------------------------------ generic record CRUD */

export {
  createRecord,
  deleteRecord,
  transitionRecord,
  updateRecord,
  useAggregate,
  useRecord,
  useRecords,
};

/** ISO timestamp `days` ago — the `since` every dashboard window is built from. */
export function daysAgo(days: number): string {
  return new Date(Date.now() - days * 24 * 60 * 60 * 1000).toISOString();
}

/* ------------------------------------------------------------------ custom actions */

/** Runs a declared action and hands back `{ data: <its result> }`, the shape these screens read. */
async function act<T>(
  entity: string,
  action: string,
  options: { id?: string; input?: Record<string, unknown> } = {},
): Promise<{ data: T }> {
  return { data: await invokeAction<T>(entity, action, options) };
}

/** UC-50. `hours` 1 to 72; the server's default is 2. Switching it on again moves the end. */
export function enableUnderAttack(zoneId: string, hours: number) {
  return act<{ underAttackUntil: string | null }>(
    ENTITIES.zones,
    "enableUnderAttack",
    { id: zoneId, input: { hours } },
  );
}

export function disableUnderAttack(zoneId: string) {
  return act<{ underAttackUntil: string | null }>(
    ENTITIES.zones,
    "disableUnderAttack",
    { id: zoneId },
  );
}

/** What remove and restore answer (UC-33). */
export type RemovedView = {
  status: string;
  hostname: string;
  removedAt?: string;
  restoreUntil?: string;
  cancelledChanges?: number;
  domainReleased?: boolean;
};

/** How long a removed zone can be restored (ADR-0055). */
export const RESTORE_WINDOW_DAYS = 30;

/** Days left to restore a zone removed at `removedAt`; 0 once the window has passed. */
export function restoreDaysLeft(removedAt: string | null | undefined): number {
  if (!removedAt) return 0;
  const end =
    new Date(removedAt).getTime() + RESTORE_WINDOW_DAYS * 24 * 60 * 60 * 1000;
  return Math.max(0, Math.ceil((end - Date.now()) / (24 * 60 * 60 * 1000)));
}

/** The hostname a person knows the zone by: a removed zone's own is a placeholder. */
export function zoneHostname(data: ZoneData): string {
  return (
    (data.status === "removed" ? data.removedHostname : data.hostname) ?? ""
  );
}

/** UC-33: the zone stops being protected and gives up its hostname; restorable for 30 days. */
export function removeZone(zoneId: string) {
  return act<RemovedView>(ENTITIES.zones, "remove", { id: zoneId });
}

/** Brings a removed zone back as pending, if its hostname is still free. */
export function restoreZone(zoneId: string) {
  return act<RemovedView>(ENTITIES.zones, "restore", { id: zoneId });
}

/** UC-82 (ADR-0058): a one-time code, good for 7 days, that hands the zone to another account. */
export type TransferOffer = {
  hostname: string;
  code?: string;
  expiresAt?: string;
};

export type TransferResult = {
  zoneId: string;
  hostname: string;
  accountId: string;
  /** False: the new account must verify the domain again (the zone stays protected meanwhile). */
  verified: boolean;
  movedPolicy: number;
  originKeysCleared: boolean;
  cancelledChanges: number;
  stoppedSchedules: number;
  domainReleased: boolean;
};

/** Whether the zone has an offer that has not expired. */
export function transferPending(data: ZoneData): boolean {
  return (
    !!data.transferExpiresAt &&
    new Date(data.transferExpiresAt).getTime() > Date.now()
  );
}

export function offerTransfer(zoneId: string) {
  return act<TransferOffer>(ENTITIES.zones, "offerTransfer", { id: zoneId });
}

export function cancelTransfer(zoneId: string) {
  return act<TransferOffer>(ENTITIES.zones, "cancelTransfer", { id: zoneId });
}

/** Takes the zone the code was made for into `accountId`. */
export function acceptTransfer(code: string, accountId: string) {
  return act<TransferResult>(ENTITIES.zones, "acceptTransfer", {
    input: { code, accountId },
  });
}

/** The zones of an account one team looks after (UC-34, ADR-0059). */
export type ZoneGroupData = {
  name?: string;
  accountId?: string;
  description?: string | null;
};
export type ZoneGroup = WafRecord<ZoneGroupData>;

/** Every zone group the caller may read, by name; of one account when `accountId` is given. All
 *  pages, since a workspace with several accounts can hold more groups than one page. */
export function useZoneGroups(accountId?: string, enabled = true) {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", ENTITIES.zoneGroups, "all", accountId],
    queryFn: () =>
      fetchAllRecords<ZoneGroupData>(
        ENTITIES.zoneGroups,
        { accountId },
        "name",
        () => {},
      ),
    enabled: enabled && status === "authenticated",
  });
}

/** Puts the zone in a group of its account, or in none (""). */
export function setZoneGroup(zoneId: string, zoneGroupId: string) {
  return act<{ zoneGroupId: string; version: number }>(
    ENTITIES.zones,
    "setZoneGroup",
    { id: zoneId, input: { zoneGroupId } },
  );
}

/** How many rules and IP lists for every zone apply to this one: the count only, since whoever
 *  reaches the zone through its group may not see what they say. */
export type CommonRules = { firewallRules: number; ipAccessLists: number };

export function useCommonRules(zoneId: string) {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", ENTITIES.zones, zoneId, "common-rules"],
    queryFn: () =>
      invokeAction<CommonRules>(ENTITIES.zones, "commonRules", { id: zoneId }),
    enabled: status === "authenticated",
  });
}

/** Routing-only now — see `DomainVerifyResult`/`verifyDomainDns` for ownership, moved to `Domain`
 *  (Increment 3). */
export type DnsVerifyResult = {
  data: {
    zone: Zone;
    dnsRouted: boolean;
    checked: { cname: string[]; expectedTarget: string };
  };
};

export function verifyDns(zoneId: string) {
  return act<DnsVerifyResult["data"]>(ENTITIES.zones, "verifyDns", {
    id: zoneId,
  });
}

export type DomainVerifyResult = {
  data: {
    domain: Domain;
    ownershipVerified: boolean;
    checked: {
      method?: string;
      txt?: string[];
      file?: string;
      expectedToken: string;
    };
  };
};

/** Domain-ownership check (Increment 3) — verified once per apex domain, cascades onto every
 *  `Zone` under it (each zone's own `verificationStatus` mirror gets updated server-side). */
export function verifyDomainDns(
  domainId: string,
  how: { method?: "dnsTxt" | "httpFile" } = {},
) {
  return act<DomainVerifyResult["data"]>(ENTITIES.domains, "verifyDns", {
    id: domainId,
    input: { ...how },
  });
}

/** What a hostname resolves to now, normalised, with a suggested origin (before the zone exists). */
export type HostnameView = {
  hostname: string;
  a: string[];
  aaaa: string[];
  cname: string[];
  pointsToEdge: boolean;
  suggestedOrigin?: string;
  edgeTarget: string;
  warnings: ("unresolved" | "pointsToEdge")[];
};

export function resolveHostname(hostname: string) {
  return act<HostnameView>(ENTITIES.zones, "resolveHostname", {
    input: { hostname },
  });
}

export type OriginSpec = {
  originAddress: string;
  originProtocol?: string;
  originPort?: number;
  originHostHeader?: string;
  originTlsMode?: OriginTLSMode;
  hostname?: string;
};

/** Checks an origin can be reached with its own protocol, port and host header, before a zone exists. */
export function probeOrigin(spec: OriginSpec) {
  return act<OriginTestResult["data"]>(ENTITIES.zones, "probeOrigin", {
    input: { ...spec },
  });
}

export const PRESETS = ["essential", "api", "strict"] as const;
export type PresetKey = (typeof PRESETS)[number];

/** Gives a zone a starting set of protections; adds nothing a second time. */
export function applyPreset(zoneId: string, preset: PresetKey) {
  return act<{ preset: string; added: string[] }>(
    ENTITIES.zones,
    "applyPreset",
    { id: zoneId, input: { preset } },
  );
}

export type OriginTestResult = {
  data: {
    reachable: boolean;
    status?: number;
    latencyMs: number;
    url: string;
    error?: string;
  };
};

/** A new origin key in the slot the edge does not send; the answer is the only time it is shown. */
export function newOriginKey(zoneId: string) {
  return act<OriginKeyView>(ENTITIES.zones, "newOriginKey", { id: zoneId });
}

/** Asks the origin, from outside the edge, whether it still answers (UC-30). */
export function checkOriginLock(zoneId: string) {
  return act<OriginLockView>(ENTITIES.zones, "checkOriginLock", {
    id: zoneId,
  });
}

/** Records that the origin stays open, and why. */
export function skipOriginLock(zoneId: string, note: string) {
  return act<OriginLockView>(ENTITIES.zones, "skipOriginLock", {
    id: zoneId,
    input: { note },
  });
}

/** The CDN providers a zone can sit behind (the operator's presets). */
export function useCDNPresets() {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", "cdn-presets"],
    queryFn: () =>
      invokeAction<{ presets: CDNPreset[] }>(ENTITIES.zones, "cdnPresets"),
    enabled: status === "authenticated",
    staleTime: 5 * 60 * 1000,
  });
}

/** Whether the last day's events still carry the CDN's addresses (the header is not read). */
export function checkClientIP(zoneId: string) {
  return act<ClientIPCheck>(ENTITIES.zones, "clientIpCheck", { id: zoneId });
}

/** The header the edge sends and the addresses it comes from, for the origin's settings. */
export function useOriginLockGuide() {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", "origin-lock-guide"],
    queryFn: () =>
      invokeAction<OriginLockGuide>(ENTITIES.zones, "originLockGuide"),
    enabled: status === "authenticated",
    staleTime: 5 * 60 * 1000,
  });
}

export function testOrigin(zoneId: string) {
  return act<OriginTestResult["data"]>(ENTITIES.zones, "testOrigin", {
    id: zoneId,
  });
}

/** Recomputes `Zone.hasConfig` from the zone's real policies/rules. Called after any policy/rule
 *  create or delete — the `activate` workflow guard reads that flag, and `PolicyCondition` has no
 *  way to count related records itself. Idempotent, so firing it optimistically is safe. */
export function syncConfigState(zoneId: string) {
  return act<{ hasConfig: boolean; changed: boolean }>(
    ENTITIES.zones,
    "syncConfigState",
    { id: zoneId },
  );
}

export type PolicyVersionData = {
  zoneId: string;
  number: number;
  source: "baseline" | "change" | "rollback";
  summary?: string;
  restoredFrom?: number;
  snapshot?: PolicySnapshot;
};
export type PolicyVersion = WafRecord<PolicyVersionData>;
/** One zone's rules as a version holds them: entity name -> its records (id + field values). */
export type PolicySnapshot = Record<
  string,
  { id: string; data: Record<string, unknown> }[]
>;

/** One record a config version was compiled from (c-config-distributor's sync.SourceRecord). */
export type ConfigSource = {
  id: string;
  version: number;
  data: Record<string, unknown>;
};

/** Everything a zone's published rule-set was compiled from. */
export type ConfigSources = {
  zone?: ConfigSource;
  ddosPolicies?: ConfigSource[];
  firewallRules?: ConfigSource[];
  ipAccessLists?: ConfigSource[];
  globalFirewallRules?: ConfigSource[];
  globalIpAccessLists?: ConfigSource[];
};

/** What the control plane published to the edge for a zone, once per content change
 *  (docs/delivery/management/07-phien-ban-cau-hinh.md). */
export type ConfigVersionData = {
  zoneId: string;
  number: number;
  contentVersion: number;
  publishedAt?: string;
  restoredFrom?: number;
  rolledOutAt?: string;
  nodes?: number;
  sources?: ConfigSources;
};
export type ConfigVersion = WafRecord<ConfigVersionData>;

export type ConfigRollbackResult = {
  restoredVersion: number;
  /** True when the change was published at once (change control off, or nothing to change). */
  applied: boolean;
  /** Set when the account's change control turned the rollback into a change request. */
  changeRequestId?: string;
  operations: number;
  /** What the rollback leaves as it is: rules for every zone, temporary rules that expired. */
  skipped: { entity: string; id: string; why: "global" | "expired" }[];
};

/** Brings the zone's rules, DDoS policies, IP lists and traffic settings back to what a config
 *  version published (UC-49). Under change control it becomes a change request to submit. */
export function rollbackConfigVersion(versionId: string) {
  return act<ConfigRollbackResult>(ENTITIES.configVersions, "rollback", {
    id: versionId,
  });
}

export type PolicyFinding = {
  severity: "error" | "warning" | "info";
  code: string;
  entity?: string;
  id?: string;
  subject?: string;
};
export type PolicyReport = {
  findings: PolicyFinding[];
  errors: number;
  rules: number;
  entries: number;
};

/** One firewall rule in the staged enforcement report (ADR-0053). The numbers are filled in for
 *  held-back rules only: the zone monitors, or the rule is log only. */
export type RuleReadiness = {
  id: string;
  name: string;
  action: string;
  mode: RuleMode;
  enabled: boolean;
  logOnlySince?: string;
  heldBack: boolean;
  heldBackDays?: number;
  enoughData: boolean;
  /** Requests it would have blocked or challenged in the window. */
  wouldAct: number;
  addresses?: number;
  addressesCapped?: boolean;
  topPath?: string;
  topPathShare?: number;
  openReports: number;
  suspect: boolean;
  reasons: ("openReports" | "onePath")[];
};

export type Readiness = {
  protectionMode: string;
  monitorSince?: string;
  windowDays: number;
  /** Every held-back rule has been held back for the window. A warning, never a gate. */
  enoughData: boolean;
  /** Requests the zone served in the window, counted by the edge; absent when unknown. */
  requests?: number;
  minRequests: number;
  rules: RuleReadiness[];
  requestDataHidden?: boolean;
  reportsHidden?: boolean;
};

export type EnableEnforcementResult = {
  applied: boolean;
  changeRequestId?: string;
  operations: number;
};

export type RuleMode = "enforce" | "logOnly";

/** The filter for events whose action the edge did not apply (monitor mode or a log-only rule).
 *  "Blocked" counts subtract these; an event from an edge older than this field counts as applied. */
export const HELD_BACK_FILTER = { enforced: "false" } as const;

/** A group's count in an aggregate, 0 when absent. */
export function groupCount(
  rows: AggregateRow[] | undefined,
  group: string,
): number {
  return rows?.find((row) => row.group === group)?.count ?? 0;
}

/** What each held-back rule of the zone would have done in the last 7 days. Changes nothing. */
export function useEnforcementReadiness(zoneId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["records", "enforcement-readiness", zoneId],
    queryFn: () =>
      invokeAction<Readiness>(ENTITIES.zones, "enforcementReadiness", {
        id: zoneId,
      }),
    enabled,
  });
}

/** One change: the zone enforces, the rules in `enforce` block, every other rule of the zone is
 *  log only. Under change control it becomes a change request to submit. */
export function enableEnforcement(zoneId: string, enforce: string[]) {
  return act<EnableEnforcementResult>(ENTITIES.zones, "enableEnforcement", {
    id: zoneId,
    input: { enforce },
  });
}

/** Checks a zone's rules, DDoS policies and IP lists for mistakes. Changes nothing. */
export function validatePolicy(zoneId: string) {
  return act<PolicyReport>(ENTITIES.zones, "validatePolicy", { id: zoneId });
}

/** The tenant's configuration (accounts, zones, rules, DDoS policies, IP lists) as one document. */
export function exportTenantData() {
  return act<Record<string, unknown>>(ENTITIES.zones, "exportData");
}

export function runScanJob(jobId: string) {
  return act<{ dispatched: boolean; detail: string }>(
    ENTITIES.scanJobs,
    "run",
    { id: jobId },
  );
}

/** "Take it": the incident is assigned to me, and acknowledged if it was still open. */
export function claimIncident(incidentId: string) {
  return act<unknown>(ENTITIES.incidents, "claim", { id: incidentId });
}

/** "Assign to me" on a finding: what "My findings" lists. */
export function claimFinding(findingId: string) {
  return act<unknown>(ENTITIES.scanFindings, "claim", { id: findingId });
}

export function testAlertPolicy(policyId: string) {
  return act<{ notificationId: string; delivered: boolean; detail: string }>(
    ENTITIES.alertPolicies,
    "test",
    { id: policyId },
  );
}

export function correlateIncidents(zoneId?: string) {
  return act<{
    scannedEvents: number;
    createdIncidents: string[];
    skippedExisting: number;
  }>(ENTITIES.incidents, "correlate", { input: zoneId ? { zoneId } : {} });
}

export function evaluateAlerts() {
  return act<{ policiesEvaluated: number; fired: unknown[] }>(
    ENTITIES.alertPolicies,
    "evaluate",
  );
}

/** Invalidates every WAF query at once. Coarse on purpose: these screens are small and a stale
 *  count on a dashboard is worse than one extra refetch after a mutation. */
export function useInvalidateWaf() {
  return useInvalidateRecords();
}

/* ------------------------------------------------------------------ plan and usage */

export type PlanLimits = {
  id?: string;
  name: string;
  maxZones: number;
  maxRulesPerZone: number;
};
export type PlanUsage = {
  /** False when no limit applies (plans are not turned on). */
  enforced: boolean;
  /** True for the service provider's admin (system-wide admin), who manages plans and subscriptions. */
  operator: boolean;
  plan: PlanLimits;
  zones: number;
  plans: PlanLimits[];
};

export type PlanRequest = {
  id: string;
  status: "pending" | "approved" | "rejected";
  planId: string;
  planName: string;
  reply: string;
  createdAt: string;
};

/** Asks the service provider for another plan for an account (its admin only; no accountId = the only account the caller administers). */
export function requestPlanChange(
  planId: string,
  note: string,
  accountId?: string,
) {
  return act<{ id: string; status: string }>(
    ENTITIES.planChanges,
    "requestPlanChange",
    { input: { planId, note, accountId: accountId ?? "" } },
  );
}

/** An account's plan change requests, newest first. */
export function myPlanRequests(accountId?: string) {
  return act<{ requests: PlanRequest[] }>(
    ENTITIES.planChanges,
    "myPlanRequests",
    { input: { accountId: accountId ?? "" } },
  );
}

/** The service provider's admin approves or rejects a request. */
export function decidePlanChange(id: string, approve: boolean, note: string) {
  return act<{ status: string; applied: string }>(
    ENTITIES.planChanges,
    "decide",
    { id, input: { approve, note } },
  );
}

/** An account's plan, what it allows and what is used (0 in a limit means no limit). */
export function usePlanUsage() {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", "plan-usage"],
    queryFn: () => invokeAction<PlanUsage>(ENTITIES.zones, "planUsage"),
    enabled: status === "authenticated",
  });
}

/** Whether an account's two-person approval still has two people who may approve. */
export type ApproverStatus = {
  changeControl: string;
  approvers: number;
  needed: number;
  short: boolean;
  shortSince?: string;
};

export function useApproverStatus(accountId: string | undefined) {
  const { status } = useAuth();
  return useQuery({
    queryKey: ["records", ENTITIES.accounts, accountId, "approver-status"],
    queryFn: () =>
      invokeAction<ApproverStatus>(ENTITIES.accounts, "approverStatus", {
        id: accountId,
      }),
    enabled: status === "authenticated" && !!accountId,
  });
}
