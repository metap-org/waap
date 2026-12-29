/**
 * The group a zone is in (UC-34, ADR-0059) and the people with a role on this zone alone. The
 * group decides who reaches the zone, so only the account's admins change it; only a workspace
 * admin gives roles. Others see the group's name when they may read it, or nothing.
 */
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, SectionCard, Select, toast } from "@metap/ui";
import {
  administersScope,
  useAsyncAction,
  useCurrentUser,
  useHasRole,
} from "@metap/platform-ui";
import {
  setZoneGroup,
  useInvalidateWaf,
  useZoneGroups,
  zoneHostname,
  type Zone,
} from "../api/waf";
import { ACCOUNT_SCOPE, ZONE_SCOPE } from "../accountScope";
import { ScopeMembersDialog } from "./ScopeMembersDialog";

export function ZoneGroupCard({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const { data: me } = useCurrentUser();
  const operator = useHasRole("admin");
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [showMembers, setShowMembers] = useState(false);
  const accountId = zone.data.accountId ?? "";
  const current = zone.data.zoneGroupId ?? "";
  const groups = useZoneGroups(accountId, !!accountId).data ?? [];
  const mayChange =
    !!accountId && administersScope(me, ACCOUNT_SCOPE, accountId);
  // A zone outside every account has nobody but the operator to let people in.
  const mayInvite = operator || mayChange;
  const name = groups.find((g) => g.id === current)?.data.name;

  async function change(next: string) {
    if (next === current) return;
    try {
      await run(async () => {
        await setZoneGroup(zone.id, next);
        invalidate();
      });
      toast(t("waf.zoneGroups.changed"), { variant: "default" });
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  const choose = mayChange && groups.length > 0;
  if (!choose && !name && !mayInvite) return null;
  return (
    <SectionCard
      title={t("waf.zoneGroups.one")}
      description={t("waf.zoneGroups.cardDescription")}
    >
      <div className="flex flex-wrap items-center gap-3 text-sm">
        {choose ? (
          <Select
            aria-label={t("waf.zoneGroups.one")}
            disabled={busy}
            value={current}
            onValueChange={(value) => void change(String(value ?? ""))}
            options={[
              { value: "", label: t("waf.zoneGroups.none") },
              ...groups.map((g) => ({
                value: g.id,
                label: g.data.name ?? g.id,
              })),
            ]}
          />
        ) : (
          <span>{name ?? t("waf.zoneGroups.none")}</span>
        )}
        {mayInvite ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => setShowMembers(true)}
          >
            {t("waf.zoneGroups.zoneMembers")}
          </Button>
        ) : null}
      </div>
      {showMembers ? (
        <ScopeMembersDialog
          scope={{ type: ZONE_SCOPE, id: zone.id }}
          name={zoneHostname(zone.data)}
          hint={t("waf.zoneGroups.zoneMembersHint")}
          onClose={() => setShowMembers(false)}
        />
      ) : null}
    </SectionCard>
  );
}
