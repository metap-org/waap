/**
 * One zone's *combined* audit trail — its own create/update/transition history merged with every
 * DdosPolicy/FirewallRule/IpAccessList record that belongs to it, newest first, deleted ones
 * included. Those 3 entities declare `audit.parent: zoneId`, so the server returns the whole
 * feed one page at a time (`includeChildren`) instead of this tab fetching every child list and
 * then one audit request per child. Built entirely on `@metap/platform-ui`'s generic `AuditLog`;
 * this file only names each entity in the object column and what a transition or action did.
 */
import { useTranslation } from "react-i18next";
import { AuditLog, type AuditTrailEntryDto } from "@metap/platform-ui";
import { ENTITIES } from "../../api/waf";

/** Maps each entity in this feed to an existing `waf.zoneDetail.*` label — reused rather than
 *  duplicated, so the object name matches the tab the record lives under. */
const ENTITY_LABEL_KEY: Record<string, string> = {
  [ENTITIES.zones]: "waf.zoneDetail.defaultTitle",
  [ENTITIES.ddosPolicies]: "waf.zoneDetail.tabDdos",
  [ENTITIES.firewallRules]: "waf.zoneDetail.tabRules",
  [ENTITIES.ipAccessLists]: "waf.zoneDetail.tabAccessLists",
  [ENTITIES.policyVersions]: "waf.zoneDetail.tabVersions",
  [ENTITIES.changeRequests]: "waf.zoneDetail.tabChanges",
};

export function ZoneAuditTab({ zoneId }: { zoneId: string }) {
  const { t, i18n } = useTranslation();
  return (
    <AuditLog
      entityName={ENTITIES.zones}
      recordId={zoneId}
      includeChildren
      actionLabel={(entry: AuditTrailEntryDto) => {
        const name = entry.transitionAction;
        if (!name) return undefined;
        // Transitions share the buttons' labels; server events are `waf.auditEvents.*`, with the
        // dot of the event name written as `_` (a dot would nest the key).
        const key =
          entry.action === "transition"
            ? `waf.actions.${name}`
            : `waf.auditEvents.${name.replace(".", "_")}`;
        return i18n.exists(key) ? t(key) : undefined;
      }}
      objectLabel={(entry: AuditTrailEntryDto) => {
        const key = ENTITY_LABEL_KEY[entry.entity];
        return key ? t(key) : entry.entity;
      }}
    />
  );
}
