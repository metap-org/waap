/** "N common rules also apply to this zone": what protects the zone beyond its own policy, said as a
 *  number because the zone group's people may not read those rules (ADR-0059). */
import { useTranslation } from "react-i18next";
import { useCommonRules, type CommonRules } from "../api/waf";

export function CommonRulesNote({
  zoneId,
  kind,
}: {
  zoneId: string;
  kind: keyof CommonRules;
}) {
  const { t } = useTranslation();
  const count = useCommonRules(zoneId).data?.[kind] ?? 0;
  if (count === 0) return null;
  return (
    <p className="mt-4 text-sm text-muted-foreground">
      {t(`waf.zoneGroups.common.${kind}`, { count })}
    </p>
  );
}
