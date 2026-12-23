/**
 * TLS of a zone (UC-25, ADR-0056): whether the edge checks an https origin's certificate, the HSTS
 * policy it sends on https responses and the redirect of plain http to https. Certificates, the
 * minimum TLS version and ciphers toward visitors are out of v1: TLS ends in front of the edge.
 *
 * These are traffic settings, so an account under change control turns a save into a change
 * request. Leaving the origin unchecked needs a reason, which the server keeps.
 */
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Checkbox,
  Label,
  SectionCard,
  Select,
  Textarea,
  toast,
} from "@metap/ui";
import { useAsyncAction } from "@metap/platform-ui";
import {
  ENTITIES,
  updateRecord,
  useInvalidateWaf,
  type OriginTLSMode,
  type Zone,
} from "../api/waf";
import { useChangeProposal } from "./useChangeProposal";

const KEY = "waf.zoneTabs.overview.tls";

const YEAR = 31536000;
/** The max-age choices, in seconds; "off" sends no header, 0 takes a policy back. */
const MAX_AGES = [
  "off",
  "0",
  "300",
  "86400",
  "15552000",
  String(YEAR),
  "63072000",
];

type Draft = {
  mode: OriginTLSMode;
  note: string;
  maxAge: string;
  subdomains: boolean;
  preload: boolean;
  redirect: boolean;
};

function draftOf(zone: Zone): Draft {
  const maxAge = zone.data.hstsMaxAge;
  return {
    mode: zone.data.originTlsMode ?? "strict",
    note: zone.data.originTlsNote ?? "",
    maxAge: maxAge === null || maxAge === undefined ? "off" : String(maxAge),
    subdomains: zone.data.hstsIncludeSubdomains ?? false,
    preload: zone.data.hstsPreload ?? false,
    redirect: zone.data.httpsRedirect ?? false,
  };
}

export function ZoneTLS({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const proposal = useChangeProposal(zone.id);
  const [draft, setDraft] = useState<Draft>(() => draftOf(zone));

  // The zone changed under us (saved, published): start again from what it holds.
  useEffect(() => setDraft(draftOf(zone)), [zone]);

  const https = zone.data.originProtocol === "https";
  const hsts = draft.maxAge !== "off";
  // max-age=0 takes a policy back: no option goes with it.
  const sends = hsts && draft.maxAge !== "0";
  const preloadReady = draft.subdomains && hsts && Number(draft.maxAge) >= YEAR;

  async function save() {
    try {
      await run(async () => {
        const data = {
          originTlsMode: draft.mode,
          originTlsNote: draft.note.trim() || null,
          hstsMaxAge: hsts ? Number(draft.maxAge) : null,
          hstsIncludeSubdomains: sends && draft.subdomains,
          hstsPreload: sends && draft.preload,
          httpsRedirect: draft.redirect,
        };
        const written = await proposal.write(
          () => updateRecord(ENTITIES.zones, zone.id, zone.version, data),
          [{ op: "update", entity: ENTITIES.zones, id: zone.id, data }],
        );
        if (!written) return;
        invalidate();
        toast(t(`${KEY}.toastSaved`), { variant: "default" });
      });
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  return (
    <SectionCard
      title={t(`${KEY}.title`)}
      description={t(`${KEY}.description`)}
    >
      <div className="grid gap-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={https ? "default" : "secondary"}>
            {t(`${KEY}.origin.${https ? "https" : "http"}`)}
          </Badge>
          {zone.data.hstsMaxAge ? (
            <Badge variant="outline">{t(`${KEY}.hstsOn`)}</Badge>
          ) : null}
          {zone.data.httpsRedirect ? (
            <Badge variant="outline">{t(`${KEY}.redirectOn`)}</Badge>
          ) : null}
        </div>

        {https ? (
          <>
            <label className="grid gap-1">
              {t(`${KEY}.modeLabel`)}
              <Select
                value={draft.mode}
                onValueChange={(value) =>
                  setDraft({ ...draft, mode: value as OriginTLSMode })
                }
                options={[
                  { value: "strict", label: t(`${KEY}.mode.strict`) },
                  { value: "noVerify", label: t(`${KEY}.mode.noVerify`) },
                ]}
              />
            </label>
            {draft.mode === "noVerify" ? (
              <>
                <Alert variant="destructive">
                  <AlertDescription>
                    {t(`${KEY}.noVerifyWarning`)}
                  </AlertDescription>
                </Alert>
                <div className="grid gap-1">
                  <Label htmlFor="origin-tls-note">{t(`${KEY}.note`)}</Label>
                  <Textarea
                    id="origin-tls-note"
                    rows={2}
                    value={draft.note}
                    placeholder={t(`${KEY}.notePlaceholder`)}
                    onChange={(e) =>
                      setDraft({ ...draft, note: e.target.value })
                    }
                  />
                </div>
              </>
            ) : null}
          </>
        ) : (
          <p className="text-xs text-muted-foreground">
            {t(`${KEY}.httpOrigin`)}
          </p>
        )}

        <label className="grid gap-1">
          {t(`${KEY}.hsts`)}
          <Select
            value={draft.maxAge}
            onValueChange={(value) =>
              setDraft({ ...draft, maxAge: String(value) })
            }
            options={MAX_AGES.map((value) => ({
              value,
              label: t(`${KEY}.maxAge.${value}`),
            }))}
          />
          <span className="text-xs text-muted-foreground">
            {t(`${KEY}.hstsHint`)}
          </span>
        </label>
        {sends ? (
          <>
            <Checkbox
              checked={draft.subdomains}
              onCheckedChange={(on) => setDraft({ ...draft, subdomains: on })}
              label={t(`${KEY}.subdomains`)}
            />
            <Checkbox
              checked={draft.preload}
              disabled={!preloadReady && !draft.preload}
              onCheckedChange={(on) => setDraft({ ...draft, preload: on })}
              label={t(`${KEY}.preload`)}
            />
            {!preloadReady ? (
              <span className="text-xs text-muted-foreground">
                {t(`${KEY}.preloadNeeds`)}
              </span>
            ) : null}
          </>
        ) : null}

        <Checkbox
          checked={draft.redirect}
          onCheckedChange={(on) => setDraft({ ...draft, redirect: on })}
          label={t(`${KEY}.redirect`)}
        />

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" onClick={save} disabled={busy}>
            {t(`${KEY}.save`)}
          </Button>
        </div>

        <p className="text-xs text-muted-foreground">{t(`${KEY}.scopeNote`)}</p>
      </div>
      {proposal.dialog}
    </SectionCard>
  );
}
