/**
 * One zone's own firewall rules — thin wrapper over the shared `FirewallRulesPanel`, which also
 * backs the global `GlobalRulesPage`. See that component's file header for the shared
 * design; this file only fixes `zoneId`.
 */
import { CommonRulesNote } from "../../components/CommonRulesNote";
import { FirewallRulesPanel } from "../../components/FirewallRulesPanel";

export function ZoneRulesTab({ zoneId }: { zoneId: string }) {
  return (
    <>
      <CommonRulesNote zoneId={zoneId} kind="firewallRules" />
      <FirewallRulesPanel zoneId={zoneId} />
    </>
  );
}
