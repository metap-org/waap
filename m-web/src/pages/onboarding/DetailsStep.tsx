import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, Input, Label, SectionCard, Select } from "@metap/ui";
import {
  ENTITIES,
  createRecord,
  probeOrigin,
  resolveHostname,
  useRecords,
  useZoneGroups,
  type HostnameView,
  type OriginTestResult,
  type Zone,
} from "../../api/waf";

export function DetailsStep({
  busy,
  guard,
  onCreated,
}: {
  busy: boolean;
  guard: (action: () => Promise<void>) => Promise<void>;
  onCreated: (zoneId: string) => void;
}) {
  const { t } = useTranslation();
  const [hostname, setHostname] = useState("");
  const [originAddress, setOriginAddress] = useState("");
  const [originProtocol, setOriginProtocol] = useState("");
  const [originPort, setOriginPort] = useState("");
  const [originHostHeader, setOriginHostHeader] = useState("");
  const [protectionMode, setProtectionMode] = useState("monitor");
  const [accountId, setAccountId] = useState("");
  const [zoneGroupId, setZoneGroupId] = useState("");
  const [resolved, setResolved] = useState<HostnameView | null>(null);
  const [hostError, setHostError] = useState<string | null>(null);
  const [probe, setProbe] = useState<OriginTestResult["data"] | null>(null);
  const [probing, setProbing] = useState(false);

  // Only asked when the workspace has more than one open account; otherwise the server files the
  // zone under the default one.
  const accounts = useRecords<{ name?: string; slug?: string }>(
    ENTITIES.accounts,
    { status: "active" },
    100,
  );

  // The groups of the account the zone goes into. Someone who only works in groups reads no account
  // and has to choose one of theirs: the server refuses a zone they could not see.
  const readable = accounts.data ?? [];
  const target =
    accountId || readable.find((a) => a.data.slug === "default")?.id;
  const groupsOnly = !accounts.isLoading && readable.length === 0;
  const groups = (useZoneGroups().data ?? []).filter(
    (g) => groupsOnly || g.data.accountId === target,
  );
  const mustChooseGroup = groupsOnly && groups.length > 0;

  // What the name resolves to now, a moment after typing stops (UC-20, docs/11).
  useEffect(() => {
    if (!hostname.trim()) {
      setResolved(null);
      setHostError(null);
      return;
    }
    const handle = setTimeout(() => {
      resolveHostname(hostname)
        .then((res) => {
          setResolved(res.data);
          setHostError(null);
        })
        .catch((e: unknown) => {
          setResolved(null);
          setHostError(e instanceof Error ? e.message : String(e));
        });
    }, 500);
    return () => clearTimeout(handle);
  }, [hostname]);

  const originSpec = {
    originAddress: originAddress.trim(),
    ...(originProtocol ? { originProtocol } : {}),
    ...(originPort ? { originPort: Number(originPort) } : {}),
    ...(originHostHeader.trim()
      ? { originHostHeader: originHostHeader.trim() }
      : {}),
    hostname: resolved?.hostname ?? hostname.trim(),
  };

  async function runProbe() {
    setProbing(true);
    setProbe(null);
    try {
      setProbe((await probeOrigin(originSpec)).data);
    } catch (e) {
      setProbe({
        reachable: false,
        latencyMs: 0,
        url: "",
        error: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setProbing(false);
    }
  }

  const create = () =>
    guard(async () => {
      // `domainId` is assigned server-side (the hostname's apex), and the hostname is stored in its
      // canonical form: neither is chosen here.
      const response = await createRecord<Zone["data"]>(ENTITIES.zones, {
        hostname: hostname.trim(),
        originAddress: originSpec.originAddress,
        ...(originSpec.originProtocol
          ? { originProtocol: originSpec.originProtocol }
          : {}),
        ...(originSpec.originPort ? { originPort: originSpec.originPort } : {}),
        ...(originSpec.originHostHeader
          ? { originHostHeader: originSpec.originHostHeader }
          : {}),
        protectionMode,
        ...(accountId ? { accountId } : {}),
        ...(zoneGroupId ? { zoneGroupId } : {}),
        dnsRoutingStatus: "unknown",
        hasConfig: false,
        configVersion: 1,
      });
      onCreated(response.data.id);
    });

  return (
    <SectionCard
      title={t("waf.onboarding.detailsTitle")}
      description={t("waf.onboarding.detailsDescription")}
    >
      <div className="grid gap-4">
        <div>
          <Label htmlFor="hostname">{t("waf.onboarding.hostname")}</Label>
          <Input
            id="hostname"
            placeholder="shop.example.com"
            value={hostname}
            onChange={(e) => setHostname(e.target.value)}
          />
          {hostError ? (
            <p className="mt-1 text-xs text-destructive">{hostError}</p>
          ) : null}
          {resolved ? <ResolvedHint view={resolved} typed={hostname} /> : null}
          {resolved?.suggestedOrigin && !originAddress ? (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="mt-2"
              onClick={() => setOriginAddress(resolved.suggestedOrigin ?? "")}
            >
              {t("waf.onboarding.useSuggested", {
                origin: resolved.suggestedOrigin,
              })}
            </Button>
          ) : null}
        </div>

        <div>
          <Label htmlFor="origin">{t("waf.onboarding.originAddress")}</Label>
          <div className="flex gap-2">
            <Input
              id="origin"
              placeholder="203.0.113.10 or origin.example.com"
              value={originAddress}
              onChange={(e) => {
                setOriginAddress(e.target.value);
                setProbe(null);
              }}
            />
            <Button
              type="button"
              variant="outline"
              onClick={() => void runProbe()}
              disabled={probing || !originAddress.trim()}
            >
              {t("waf.onboarding.testOrigin")}
            </Button>
          </div>
          {probe ? (
            <p
              className={`mt-1 text-xs ${probe.reachable ? "text-emerald-600" : "text-amber-600"}`}
            >
              {probe.reachable
                ? t("waf.onboarding.originReachable", {
                    status: probe.status,
                    latency: probe.latencyMs,
                  })
                : t("waf.onboarding.originUnreachableSoft", {
                    error: probe.error ?? t("waf.onboarding.originNoResponse"),
                  })}
            </p>
          ) : (
            <p className="mt-1 text-xs text-muted-foreground">
              {t("waf.onboarding.originHint")}
            </p>
          )}
          <details className="mt-3 rounded-md border p-3 text-sm">
            <summary className="cursor-pointer font-medium">
              {t("waf.onboarding.originAdvanced")}
            </summary>
            <div className="mt-3 grid gap-3 sm:grid-cols-3">
              <div>
                <Label htmlFor="origin-protocol">
                  {t("waf.onboarding.originProtocol")}
                </Label>
                <Select
                  id="origin-protocol"
                  value={originProtocol}
                  onValueChange={(v) => setOriginProtocol(String(v))}
                  options={[
                    { value: "", label: t("waf.onboarding.protocolDefault") },
                    { value: "https", label: "HTTPS" },
                    { value: "http", label: "HTTP" },
                  ]}
                />
              </div>
              <div>
                <Label htmlFor="origin-port">
                  {t("waf.onboarding.originPort")}
                </Label>
                <Input
                  id="origin-port"
                  inputMode="numeric"
                  placeholder={originProtocol === "https" ? "443" : "80"}
                  value={originPort}
                  onChange={(e) => setOriginPort(e.target.value)}
                />
              </div>
              <div>
                <Label htmlFor="origin-host">
                  {t("waf.onboarding.originHostHeader")}
                </Label>
                <Input
                  id="origin-host"
                  placeholder={resolved?.hostname ?? "shop.example.com"}
                  value={originHostHeader}
                  onChange={(e) => setOriginHostHeader(e.target.value)}
                />
              </div>
            </div>
            <p className="mt-2 text-xs text-muted-foreground">
              {t("waf.onboarding.originAdvancedHint")}
            </p>
          </details>
        </div>

        {(accounts.data ?? []).length > 1 ? (
          <div>
            <Label htmlFor="account">{t("waf.accounts.chooseAccount")}</Label>
            <Select
              id="account"
              value={accountId}
              onValueChange={(value) => {
                setAccountId(String(value));
                setZoneGroupId(""); // a group belongs to one account
              }}
              options={[
                { value: "", label: t("waf.accounts.defaultAccount") },
                ...(accounts.data ?? []).map((a) => ({
                  value: a.id,
                  label: a.data.name ?? a.id,
                })),
              ]}
            />
          </div>
        ) : null}

        {groups.length > 0 ? (
          <div>
            <Label htmlFor="zone-group">{t("waf.zoneGroups.one")}</Label>
            <Select
              id="zone-group"
              value={zoneGroupId}
              onValueChange={(value) => setZoneGroupId(String(value))}
              options={[
                {
                  value: "",
                  label: t(
                    mustChooseGroup
                      ? "waf.zoneGroups.choose"
                      : "waf.zoneGroups.none",
                  ),
                },
                ...groups.map((g) => ({
                  value: g.id,
                  label: g.data.name ?? g.id,
                })),
              ]}
            />
          </div>
        ) : null}

        <div>
          <Label htmlFor="mode">{t("waf.onboarding.protectionMode")}</Label>
          <Select
            id="mode"
            value={protectionMode}
            onValueChange={(value) => setProtectionMode(String(value))}
            options={[
              { value: "monitor", label: t("waf.onboarding.modeMonitor") },
              { value: "enforce", label: t("waf.onboarding.modeEnforce") },
            ]}
          />
          <p className="mt-1 text-xs text-muted-foreground">
            {t("waf.onboarding.modeHint")}
          </p>
        </div>

        <div>
          <Button
            onClick={create}
            disabled={
              busy ||
              !hostname.trim() ||
              !originAddress.trim() ||
              !!hostError ||
              (mustChooseGroup && !zoneGroupId)
            }
          >
            {t("waf.onboarding.createZone")}
          </Button>
        </div>
      </div>
    </SectionCard>
  );
}

/** What the typed hostname is today, in a line a person can act on. */
export function ResolvedHint({
  view,
  typed,
}: {
  view: HostnameView;
  typed: string;
}) {
  const { t } = useTranslation();
  const where = [...view.a, ...view.aaaa, ...view.cname].join(", ");
  return (
    <div className="mt-1 space-y-1 text-xs">
      {view.hostname !== typed.trim() ? (
        <p className="text-muted-foreground">
          {t("waf.onboarding.willBeStoredAs", { hostname: view.hostname })}
        </p>
      ) : null}
      {view.warnings.includes("unresolved") ? (
        <p className="text-amber-600">{t("waf.onboarding.unresolved")}</p>
      ) : view.pointsToEdge ? (
        <p className="text-emerald-600">{t("waf.onboarding.alreadyAtEdge")}</p>
      ) : (
        <p className="text-muted-foreground">
          {t("waf.onboarding.resolvesTo", { where })}
        </p>
      )}
    </div>
  );
}
