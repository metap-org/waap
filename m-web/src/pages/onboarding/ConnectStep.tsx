import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, SectionCard } from "@metap/ui";
import { ApiErrorMessage } from "@metap/platform-ui";
import {
  testOrigin,
  verifyDns,
  verifyDomainDns,
  type Domain,
  type OriginTestResult,
  type Zone,
} from "../../api/waf";
import { StatusBadge } from "../../components/primitives";
import { copy } from "./shared";

/* ------------------------------------------------------------------ step 1: verify and connect */

export function ConnectStep({
  zone,
  domain,
  domainError,
  busy,
  guard,
  onChanged,
  onContinue,
}: {
  zone: Zone;
  domain: Domain | undefined;
  domainError: unknown;
  busy: boolean;
  guard: (action: () => Promise<void>) => Promise<void>;
  onChanged: () => void;
  onContinue: () => void;
}) {
  const { t } = useTranslation();
  const [method, setMethod] = useState<"dnsTxt" | "httpFile">("dnsTxt");
  const [detail, setDetail] = useState<string | null>(null);
  const [routing, setRouting] = useState<{
    dnsRouted: boolean;
    target: string;
  } | null>(null);
  const [origin, setOrigin] = useState<OriginTestResult["data"] | null>(null);
  const verified = zone.data.verificationStatus === "verified";
  const apex = domain?.data.apexDomain ?? "";
  const token = domain?.data.verificationToken ?? "";
  const host = zone.data.hostname ?? "";
  const plainHost = host.replace(/^\*\./, "");

  const checkOwnership = () =>
    guard(async () => {
      if (!domain) return;
      const res = await verifyDomainDns(domain.id, { method });
      const checked = res.data.checked;
      setDetail(
        res.data.ownershipVerified
          ? null
          : method === "httpFile"
            ? (checked.file ?? null)
            : (checked.txt ?? []).length > 0
              ? t("waf.onboarding.txtOther", {
                  found: (checked.txt ?? []).join(", "),
                })
              : t("waf.onboarding.txtNone"),
      );
      onChanged();
    });

  const checkRouting = () =>
    guard(async () => {
      const res = await verifyDns(zone.id);
      setRouting({
        dnsRouted: res.data.dnsRouted,
        target: res.data.checked.expectedTarget,
      });
      onChanged();
    });

  const checkOrigin = () =>
    guard(async () => {
      setOrigin((await testOrigin(zone.id)).data);
      onChanged();
    });

  const edgeTarget = routing?.target ?? "";

  return (
    <div className="grid gap-4">
      <SectionCard
        title={t("waf.onboarding.verifyTitle")}
        description={t("waf.onboarding.verifyDescription2", { apex })}
      >
        {domainError ? (
          <ApiErrorMessage error={domainError} />
        ) : domain ? (
          <>
            <div className="mb-3 flex gap-2">
              {(["dnsTxt", "httpFile"] as const).map((m) => (
                <Button
                  key={m}
                  size="sm"
                  variant={method === m ? "default" : "outline"}
                  onClick={() => {
                    setMethod(m);
                    setDetail(null);
                  }}
                >
                  {t(`waf.onboarding.method.${m}`)}
                </Button>
              ))}
            </div>
            {method === "dnsTxt" ? (
              <Record
                rows={[
                  [t("waf.onboarding.recordName"), `_waf-verify.${apex}`],
                  [t("waf.onboarding.recordType"), "TXT"],
                  [t("waf.onboarding.recordValue"), token],
                ]}
                copyValue={token}
              />
            ) : (
              <Record
                rows={[
                  [
                    t("waf.onboarding.filePath"),
                    `http://${apex}/.well-known/waf-verify/${token}`,
                  ],
                  [t("waf.onboarding.fileContent"), token],
                ]}
                copyValue={token}
              />
            )}
            <div className="mt-3 flex items-center gap-3">
              <Button onClick={checkOwnership} disabled={busy}>
                {t("waf.onboarding.checkOwnership")}
              </Button>
              <StatusBadge
                value={
                  verified
                    ? "verified"
                    : (domain.data.verificationStatus ?? "unverified")
                }
              />
            </div>
            {detail && !verified ? (
              <p className="mt-2 text-xs text-amber-600">{detail}</p>
            ) : null}
          </>
        ) : null}
      </SectionCard>

      <SectionCard
        title={t("waf.onboarding.routeTitle")}
        description={t("waf.onboarding.routeDescription")}
      >
        <Record
          rows={[
            [t("waf.onboarding.recordName"), plainHost],
            [t("waf.onboarding.recordType"), "CNAME"],
            [
              t("waf.onboarding.recordValue"),
              edgeTarget || t("waf.onboarding.edgeTargetShown"),
            ],
          ]}
          copyValue={edgeTarget || undefined}
        />
        <div className="mt-3 flex items-center gap-3">
          <Button variant="outline" onClick={checkRouting} disabled={busy}>
            {t("waf.onboarding.checkRouting")}
          </Button>
          {routing ? (
            <StatusBadge value={routing.dnsRouted ? "routed" : "notRouted"} />
          ) : (
            <StatusBadge value={zone.data.dnsRoutingStatus} />
          )}
        </div>
        <p className="mt-2 text-xs text-muted-foreground">
          {t("waf.onboarding.routingInfo", {
            hostname: host,
            target: edgeTarget || "…",
          })}
        </p>
      </SectionCard>

      <SectionCard
        title={t("waf.onboarding.originTitle")}
        description={t("waf.onboarding.originDescription")}
      >
        <div className="flex flex-wrap items-center gap-3">
          <code className="text-xs">{zone.data.originAddress}</code>
          <Button variant="outline" onClick={checkOrigin} disabled={busy}>
            {t("waf.onboarding.testOrigin")}
          </Button>
          {origin ? (
            <span className="text-sm">
              {origin.reachable
                ? t("waf.onboarding.originReachable", {
                    status: origin.status,
                    latency: origin.latencyMs,
                  })
                : t("waf.onboarding.originUnreachableSoft", {
                    error: origin.error ?? t("waf.onboarding.originNoResponse"),
                  })}
            </span>
          ) : zone.data.originCheckedAt ? (
            <span className="text-xs text-muted-foreground">
              {zone.data.originReachable
                ? t("waf.onboarding.originLastOk")
                : t("waf.onboarding.originLastFailed")}
            </span>
          ) : null}
        </div>
      </SectionCard>

      <div className="flex items-center gap-3">
        <Button onClick={onContinue}>{t("waf.onboarding.continue")}</Button>
        <span className="text-xs text-muted-foreground">
          {verified
            ? t("waf.onboarding.verifiedHint")
            : t("waf.onboarding.notVerifiedHint2")}
        </span>
      </div>
    </div>
  );
}

/** A DNS record or file as a small copyable block. */
export function Record({
  rows,
  copyValue,
}: {
  rows: [string, string][];
  copyValue?: string;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex items-start gap-2 rounded-md bg-muted/50 p-3 font-mono text-xs">
      <div className="min-w-0 flex-1">
        {rows.map(([label, value]) => (
          <div key={label} className="break-all">
            <span className="text-muted-foreground">{label}</span>
            {value}
          </div>
        ))}
      </div>
      {copyValue ? (
        <Button
          size="sm"
          variant="ghost"
          onClick={() => copy(copyValue, t("waf.onboarding.copied"))}
        >
          {t("waf.onboarding.copy")}
        </Button>
      ) : null}
    </div>
  );
}
