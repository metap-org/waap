/**
 * Where a zone's client address comes from (UC-25, ADR-0054). A zone behind the customer's own CDN
 * would otherwise see every visitor as one of the CDN's addresses: rate limits, IP rules and lists
 * would act on the CDN. The edge believes the CDN's header only from the CDN's ranges (the
 * operator's preset for the provider, plus the ranges typed here). These are traffic settings, so
 * an account under change control turns a save into a change request.
 *
 * A wrong header or missing ranges fail silently (rules still run, on the wrong addresses), so the
 * card offers a check: how many of the last day's events still carry a CDN address.
 */
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Checkbox,
  Input,
  Label,
  SectionCard,
  Select,
  Textarea,
  toast,
} from "@metap/ui";
import { useAsyncAction } from "@metap/platform-ui";
import {
  ENTITIES,
  checkClientIP,
  updateRecord,
  useCDNPresets,
  useInvalidateWaf,
  type CDNProvider,
  type ClientIPCheck,
  type ClientIPSource,
  type Zone,
} from "../api/waf";
import { useChangeProposal } from "./useChangeProposal";

const KEY = "waf.zoneTabs.overview.clientIp";

const PROVIDERS: CDNProvider[] = [
  "cloudflare",
  "fastly",
  "cloudfront",
  "custom",
];

type Draft = {
  source: ClientIPSource;
  provider: CDNProvider;
  header: string;
  ranges: string;
  cdnOnly: boolean;
};

function draftOf(zone: Zone): Draft {
  return {
    source: zone.data.clientIpSource ?? "direct",
    provider: zone.data.cdnProvider ?? "cloudflare",
    header: zone.data.clientIpHeader ?? "",
    ranges: (zone.data.trustedRanges ?? []).join("\n"),
    cdnOnly: zone.data.cdnOnly ?? false,
  };
}

/** One range per line or comma; blanks dropped. */
function rangesOf(text: string): string[] {
  return text
    .split(/[\n,]/)
    .map((r) => r.trim())
    .filter((r) => r !== "");
}

export function ZoneClientIP({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const proposal = useChangeProposal(zone.id);
  const presets = useCDNPresets();
  const [draft, setDraft] = useState<Draft>(() => draftOf(zone));
  const [check, setCheck] = useState<ClientIPCheck | null>(null);

  // The zone changed under us (saved, published): start again from what it holds.
  useEffect(() => setDraft(draftOf(zone)), [zone]);

  const preset = presets.data?.presets.find((p) => p.name === draft.provider);
  const behindCDN = (zone.data.clientIpSource ?? "direct") === "cdn";

  async function attempt(call: () => Promise<void>) {
    try {
      await run(call);
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  async function save() {
    await attempt(async () => {
      const data =
        draft.source === "direct"
          ? { clientIpSource: "direct", cdnOnly: false }
          : {
              clientIpSource: "cdn",
              cdnProvider: draft.provider,
              clientIpHeader: draft.header.trim() || null,
              trustedRanges: rangesOf(draft.ranges),
              cdnOnly: draft.cdnOnly,
            };
      const written = await proposal.write(
        () => updateRecord(ENTITIES.zones, zone.id, zone.version, data),
        [{ op: "update", entity: ENTITIES.zones, id: zone.id, data }],
      );
      if (!written) return;
      invalidate();
      toast(t(`${KEY}.toastSaved`), { variant: "default" });
    });
  }

  async function runCheck() {
    await attempt(async () => {
      const { data } = await checkClientIP(zone.id);
      setCheck(data);
    });
  }

  return (
    <SectionCard
      title={t(`${KEY}.title`)}
      description={t(`${KEY}.description`)}
    >
      <div className="grid gap-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={behindCDN ? "default" : "secondary"}>
            {t(`${KEY}.source.${behindCDN ? "cdn" : "direct"}`)}
          </Badge>
          {behindCDN && zone.data.cdnOnly ? (
            <Badge variant="outline">{t(`${KEY}.cdnOnlyOn`)}</Badge>
          ) : null}
        </div>

        <label className="grid gap-1">
          {t(`${KEY}.sourceLabel`)}
          <Select
            value={draft.source}
            onValueChange={(value) =>
              setDraft({ ...draft, source: value as ClientIPSource })
            }
            options={[
              { value: "direct", label: t(`${KEY}.source.direct`) },
              { value: "cdn", label: t(`${KEY}.source.cdn`) },
            ]}
          />
        </label>

        {draft.source === "cdn" ? (
          <>
            <label className="grid gap-1">
              {t(`${KEY}.provider`)}
              <Select
                value={draft.provider}
                onValueChange={(value) =>
                  setDraft({ ...draft, provider: value as CDNProvider })
                }
                options={PROVIDERS.map((p) => ({
                  value: p,
                  label: t(`${KEY}.providers.${p}`),
                }))}
              />
            </label>
            {draft.provider !== "custom" ? (
              preset && preset.ranges.length > 0 ? (
                <p className="text-xs text-muted-foreground">
                  {t(`${KEY}.presetRanges`, {
                    count: preset.ranges.length,
                    date: preset.updatedAt || "—",
                  })}
                </p>
              ) : (
                <Alert>
                  <AlertDescription>{t(`${KEY}.presetEmpty`)}</AlertDescription>
                </Alert>
              )
            ) : null}
            <div className="grid gap-1">
              <Label htmlFor="client-ip-header">{t(`${KEY}.header`)}</Label>
              <Input
                id="client-ip-header"
                value={draft.header}
                placeholder={preset?.header ?? "X-Forwarded-For"}
                onChange={(e) => setDraft({ ...draft, header: e.target.value })}
              />
            </div>
            <div className="grid gap-1">
              <Label htmlFor="client-ip-ranges">{t(`${KEY}.ranges`)}</Label>
              <Textarea
                id="client-ip-ranges"
                rows={4}
                value={draft.ranges}
                placeholder={"198.51.100.0/24\n2001:db8::/32"}
                onChange={(e) => setDraft({ ...draft, ranges: e.target.value })}
              />
              <span className="text-xs text-muted-foreground">
                {t(`${KEY}.rangesHint`)}
              </span>
            </div>
            <Checkbox
              checked={draft.cdnOnly}
              onCheckedChange={(on) => setDraft({ ...draft, cdnOnly: on })}
              label={t(`${KEY}.cdnOnly`)}
            />
            {draft.cdnOnly ? (
              <span className="text-xs text-muted-foreground">
                {t(`${KEY}.cdnOnlyHint`)}
              </span>
            ) : null}
          </>
        ) : null}

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={save} disabled={busy}>
            {t(`${KEY}.save`)}
          </Button>
          {behindCDN ? (
            <Button
              size="sm"
              variant="outline"
              onClick={runCheck}
              disabled={busy}
            >
              {t(`${KEY}.check`)}
            </Button>
          ) : null}
        </div>

        {check ? (
          <Alert
            variant={
              check.verdict === "headerNotRead" ? "destructive" : "default"
            }
          >
            <AlertDescription>
              {t(`${KEY}.verdict.${check.verdict}`, {
                share: Math.round(check.share * 100),
                events: check.events,
              })}
            </AlertDescription>
          </Alert>
        ) : null}

        <p className="text-xs text-muted-foreground">
          {t(`${KEY}.originNote`)}
        </p>
      </div>
      {proposal.dialog}
    </SectionCard>
  );
}
