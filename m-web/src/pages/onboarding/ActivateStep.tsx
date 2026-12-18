import { useMemo } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Button, SectionCard } from "@metap/ui";
import { type Zone } from "../../api/waf";
import { StatusBadge } from "../../components/primitives";
import type { Step } from "./shared";

/* ------------------------------------------------------------------ step 3: activate */

export function ActivateStep({
  zone,
  verified,
  busy,
  onBack,
  onActivate,
}: {
  zone: Zone;
  verified: boolean;
  busy: boolean;
  onBack: (step: Step) => void;
  onActivate: () => void;
}) {
  const { t } = useTranslation();
  const protectedZone = Boolean(zone.data.hasConfig);
  const checks = useMemo(
    () => [
      {
        key: "verified",
        ok: verified,
        required: true,
        fix: 1 as Step,
      },
      {
        key: "protection",
        ok: protectedZone,
        required: true,
        fix: 2 as Step,
      },
      {
        key: "origin",
        ok: Boolean(zone.data.originReachable),
        required: false,
        fix: 1 as Step,
      },
      {
        key: "routing",
        ok: zone.data.dnsRoutingStatus === "routed",
        required: false,
        fix: 1 as Step,
      },
      // UC-31: done on the zone page, once traffic goes through the edge (never before
      // activating, so no step here fixes it).
      {
        key: "originLock",
        ok:
          zone.data.originLock === "locked" ||
          zone.data.originLock === "skipped",
        required: false,
        fix: null,
      },
    ],
    [
      verified,
      protectedZone,
      zone.data.originReachable,
      zone.data.dnsRoutingStatus,
      zone.data.originLock,
    ],
  );
  const ready = checks.filter((c) => c.required).every((c) => c.ok);

  return (
    <SectionCard
      title={t("waf.onboarding.activateTitle")}
      description={t("waf.onboarding.activateDescription2")}
    >
      <ul className="mb-4 space-y-1 text-sm">
        <li>
          {t("waf.onboarding.activateHostnameLabel")}{" "}
          <code>{zone.data.hostname}</code>
        </li>
        <li>
          {t("waf.onboarding.activateOriginLabel")}{" "}
          <code>{zone.data.originAddress}</code>
        </li>
        <li>
          {t("waf.onboarding.activateModeLabel")}{" "}
          <StatusBadge value={zone.data.protectionMode} />
        </li>
      </ul>
      <ul className="mb-4 space-y-2 text-sm">
        {checks.map((c) => (
          <li key={c.key} className="flex items-center gap-2">
            <span
              aria-hidden
              className={
                c.ok
                  ? "text-emerald-600"
                  : c.required
                    ? "text-destructive"
                    : "text-amber-600"
              }
            >
              {c.ok ? "✓" : c.required ? "✕" : "!"}
            </span>
            <span className="flex-1">
              {t(`waf.onboarding.check.${c.key}.${c.ok ? "ok" : "todo"}`)}
              {!c.required && !c.ok ? (
                <span className="ml-1 text-xs text-muted-foreground">
                  {t("waf.onboarding.optional")}
                </span>
              ) : null}
            </span>
            {!c.ok && c.fix !== null ? (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => c.fix !== null && onBack(c.fix)}
              >
                {t("waf.onboarding.goFix")}
              </Button>
            ) : null}
          </li>
        ))}
      </ul>
      <div className="flex items-center gap-3">
        <Button onClick={onActivate} disabled={busy || !ready}>
          {t("waf.onboarding.activateZone")}
        </Button>
        <Link
          to={`/zones/${zone.id}`}
          className="text-sm text-muted-foreground hover:underline"
        >
          {t("waf.onboarding.finishLater")}
        </Link>
      </div>
    </SectionCard>
  );
}
