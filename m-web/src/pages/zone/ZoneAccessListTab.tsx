/**
 * One zone's own whitelist/blacklist entries — thin wrapper over the shared `IpAccessListPanel`,
 * which also backs the global `GlobalAccessListPage`. See that component's file header for
 * the shared design; this file only fixes `zoneId`.
 */
import { CommonRulesNote } from "../../components/CommonRulesNote";
import { IpAccessListPanel } from "../../components/IpAccessListPanel";

export function ZoneAccessListTab({ zoneId }: { zoneId: string }) {
  return (
    <>
      <CommonRulesNote zoneId={zoneId} kind="ipAccessLists" />
      <IpAccessListPanel zoneId={zoneId} />
    </>
  );
}
