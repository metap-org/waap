/**
 * Module 2 — the zone list. A thin configuration of the generated list: columns, tones, search,
 * pagination, filters and permission-aware buttons all come from `waf.zones`' metadata and
 * `GeneratedList`; this file only says where a row leads, that zones are created through the
 * onboarding wizard rather than the plain form, and how the 2 cells that carry more than one
 * field's value render (the origin under the hostname, a warning when a zone has no protection).
 */
import { Link } from "react-router-dom";
import { Badge, Button } from "@metap/ui";
import { GeneratedList } from "@metap/platform-ui";
import { useTranslation } from "react-i18next";
import {
  ENTITIES,
  onboardingDone,
  restoreDaysLeft,
  zoneHostname,
  type ZoneData,
} from "../api/waf";
import { AcceptTransferButton } from "../components/ZoneTransfer";

export function ZonesPage() {
  const { t } = useTranslation();
  return (
    <GeneratedList
      entityName={ENTITIES.zones}
      title={t("waf.zones.title")}
      rowHref={(zone) => `/zones/${zone.id}`}
      newHref={null}
      actions={
        <div className="flex gap-2">
          <AcceptTransferButton />
          <Button asChild>
            <Link to="/onboarding">{t("waf.common.addZone")}</Link>
          </Button>
        </div>
      }
      cellRenderers={{
        hostname: (zone) => (
          <span>
            {zoneHostname(zone.data as ZoneData)}
            {zone.data.status === "removed" ? (
              <Badge variant="outline" className="ml-2">
                {t("waf.zoneDetail.removal.daysLeft", {
                  count: restoreDaysLeft(zone.data.removedAt as string | null),
                })}
              </Badge>
            ) : null}
            {Array.isArray(zone.data.tags)
              ? (zone.data.tags as string[]).map((tag) => (
                  <Badge key={tag} variant="secondary" className="ml-2">
                    {tag}
                  </Badge>
                ))
              : null}
            {zone.data.status === "pending" ? (
              <Link
                className="ml-2 text-xs font-normal text-primary hover:underline"
                to={`/onboarding?zone=${zone.id}`}
                onClick={(e) => e.stopPropagation()}
              >
                {t("waf.onboarding.resume")}
              </Link>
            ) : zone.data.status === "active" && !onboardingDone(zone) ? (
              <Link
                className="ml-2 text-xs font-normal text-primary hover:underline"
                to={`/zones/${zone.id}`}
                onClick={(e) => e.stopPropagation()}
              >
                {t("waf.onboarding.finishSetup")}
              </Link>
            ) : null}
            {zone.data.originAddress ? (
              <span className="block text-xs font-normal text-muted-foreground">
                {String(zone.data.originAddress)}
              </span>
            ) : null}
          </span>
        ),
        hasConfig: (zone) =>
          zone.data.hasConfig ? (
            <span className="text-sm text-muted-foreground">
              {t("waf.common.configured")}
            </span>
          ) : (
            <span className="text-sm text-amber-600 dark:text-amber-500">
              {t("waf.common.none")}
            </span>
          ),
      }}
    />
  );
}
