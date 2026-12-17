/**
 * Origin lock of one zone (UC-30, ADR-0051): a request that does not come through the edge must
 * not reach the origin. The edge sends the zone's key in a header the origin checks; the key is
 * shown once, when it is made, and the zone keeps only its last 4 characters for the portal.
 *
 * Switching keys is two steps so the site never goes down: make a key (it waits in the slot the
 * edge does not send), add it to the origin's settings, then switch the edge to it. Switching is a
 * traffic setting, so an account under change control turns it into a change request.
 */
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Label,
  SectionCard,
  Textarea,
  toast,
} from "@metap/ui";
import { formatDateTime, useAsyncAction } from "@metap/platform-ui";
import {
  ENTITIES,
  checkOriginLock,
  newOriginKey,
  skipOriginLock,
  updateRecord,
  useInvalidateWaf,
  useOriginLockGuide,
  type OriginKeySlot,
  type OriginKeyView,
  type Zone,
} from "../api/waf";
import { ConfirmAction } from "./ConfirmAction";
import { useChangeProposal } from "./useChangeProposal";

const KEY = "waf.zoneTabs.overview.originLock";

const STATE_VARIANT = {
  locked: "default",
  skipped: "secondary",
  exposed: "destructive",
  edgeRefused: "destructive",
} as const;

export function ZoneOriginLock({ zone }: { zone: Zone }) {
  const { t, i18n } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const proposal = useChangeProposal(zone.id);
  const guide = useOriginLockGuide();
  const [made, setMade] = useState<OriginKeyView | null>(null);
  const [skipping, setSkipping] = useState(false);
  const [note, setNote] = useState("");

  const state = zone.data.originLock ?? null;
  const active = zone.data.originKeySlot ?? null;
  const header = guide.data?.header ?? "X-Waf-Origin-Auth";
  const slots: { slot: OriginKeySlot; hint?: string | null }[] = [
    { slot: "a", hint: zone.data.originKeyAHint },
    { slot: "b", hint: zone.data.originKeyBHint },
  ];

  async function attempt(call: () => Promise<void>) {
    try {
      await run(call);
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  async function makeKey() {
    await attempt(async () => {
      const { data } = await newOriginKey(zone.id);
      setMade(data);
      invalidate();
    });
  }

  /** Switches the key the edge sends; null takes the lock off. */
  async function switchSlot(slot: OriginKeySlot | null) {
    await attempt(async () => {
      const data = { originKeySlot: slot };
      const written = await proposal.write(
        () => updateRecord(ENTITIES.zones, zone.id, zone.version, data),
        [
          {
            op: "update",
            entity: ENTITIES.zones,
            id: zone.id,
            data,
          },
        ],
      );
      if (!written) return;
      invalidate();
      toast(t(slot ? `${KEY}.toastSwitched` : `${KEY}.toastRemoved`), {
        variant: "default",
      });
    });
  }

  async function check() {
    await attempt(async () => {
      const { data } = await checkOriginLock(zone.id);
      invalidate();
      toast(t(`${KEY}.toastChecked.${data.state}`), {
        variant:
          data.state === "locked" || data.state === "skipped"
            ? "default"
            : "destructive",
      });
    });
  }

  async function skip() {
    await attempt(async () => {
      await skipOriginLock(zone.id, note);
      invalidate();
      setSkipping(false);
      toast(t(`${KEY}.toastSkipped`), { variant: "default" });
    });
  }

  return (
    <SectionCard
      title={t(`${KEY}.title`)}
      description={t(`${KEY}.description`)}
    >
      <div className="grid gap-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={state ? STATE_VARIANT[state] : "secondary"}>
            {t(`${KEY}.state.${state ?? "unchecked"}`)}
          </Badge>
          {zone.data.originLockCheckedAt ? (
            <span className="text-muted-foreground">
              {formatDateTime(zone.data.originLockCheckedAt, i18n.language)}
            </span>
          ) : null}
          {state === "skipped" && zone.data.originLockNote ? (
            <span className="text-muted-foreground">
              — {zone.data.originLockNote}
            </span>
          ) : null}
        </div>
        {state === "edgeRefused" ? (
          <Alert variant="destructive">
            <AlertDescription>{t(`${KEY}.edgeRefusedHelp`)}</AlertDescription>
          </Alert>
        ) : null}

        <div>
          <p className="mb-2 font-medium">
            {t(`${KEY}.keysTitle`, { header })}
          </p>
          <ul className="space-y-2">
            {slots.map(({ slot, hint }) => (
              <li key={slot} className="flex flex-wrap items-center gap-2">
                <span className="w-16 text-muted-foreground">
                  {t(`${KEY}.slot`, { slot: slot.toUpperCase() })}
                </span>
                <code>{hint ? `…${hint}` : "—"}</code>
                {active === slot ? (
                  <>
                    <Badge>{t(`${KEY}.inUse`)}</Badge>
                    <ConfirmAction
                      title={t(`${KEY}.removeTitle`)}
                      description={t(`${KEY}.removeConfirm`)}
                      confirmLabel={t(`${KEY}.remove`)}
                      destructive
                      onConfirm={() => switchSlot(null)}
                    >
                      <Button size="sm" variant="ghost" disabled={busy}>
                        {t(`${KEY}.remove`)}
                      </Button>
                    </ConfirmAction>
                  </>
                ) : hint ? (
                  <ConfirmAction
                    title={t(`${KEY}.switchTitle`, { hint })}
                    description={t(`${KEY}.switchConfirm`, { header })}
                    confirmLabel={t(`${KEY}.switch`)}
                    onConfirm={() => switchSlot(slot)}
                  >
                    <Button size="sm" variant="outline" disabled={busy}>
                      {t(`${KEY}.switch`)}
                    </Button>
                  </ConfirmAction>
                ) : null}
              </li>
            ))}
          </ul>
        </div>

        <div className="flex flex-wrap gap-2">
          <ConfirmAction
            title={t(`${KEY}.newKey`)}
            description={t(`${KEY}.newKeyConfirm`)}
            confirmLabel={t(`${KEY}.newKey`)}
            onConfirm={makeKey}
          >
            <Button size="sm" variant="outline" disabled={busy}>
              {t(`${KEY}.newKey`)}
            </Button>
          </ConfirmAction>
          <Button size="sm" variant="outline" disabled={busy} onClick={check}>
            {t(`${KEY}.check`)}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={() => {
              setNote(zone.data.originLockNote ?? "");
              setSkipping(true);
            }}
          >
            {t(`${KEY}.skip`)}
          </Button>
        </div>

        <div className="space-y-1 text-muted-foreground">
          <p>{t(`${KEY}.adviceWhen`)}</p>
          <p>{t(`${KEY}.adviceOldAddress`)}</p>
          {guide.data && guide.data.egressAddresses.length > 0 ? (
            <p>
              {t(`${KEY}.addresses`, {
                date: guide.data.egressChangedAt ?? "—",
              })}{" "}
              <code>{guide.data.egressAddresses.join(", ")}</code>
            </p>
          ) : null}
        </div>
      </div>

      <Dialog
        open={made !== null}
        onOpenChange={(open) => !open && setMade(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t(`${KEY}.madeTitle`)}</DialogTitle>
          </DialogHeader>
          {made ? (
            <div className="grid gap-3 text-sm">
              <Alert>
                <AlertDescription>{t(`${KEY}.madeOnce`)}</AlertDescription>
              </Alert>
              <div className="flex items-center gap-2">
                <code className="flex-1 break-all rounded bg-muted p-2">
                  {made.key}
                </code>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    void navigator.clipboard
                      ?.writeText(made.key)
                      .then(() =>
                        toast(t(`${KEY}.copied`), { variant: "default" }),
                      )
                      .catch(() => undefined)
                  }
                >
                  {t(`${KEY}.copy`)}
                </Button>
              </div>
              <p>{t(`${KEY}.madeNext`, { slot: made.slot.toUpperCase() })}</p>
              <OriginConfigSamples header={header} />
            </div>
          ) : null}
          <DialogFooter>
            <Button onClick={() => setMade(null)}>{t(`${KEY}.done`)}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={skipping} onOpenChange={setSkipping}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t(`${KEY}.skipTitle`)}</DialogTitle>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="origin-lock-note">{t(`${KEY}.skipReason`)}</Label>
            <Textarea
              id="origin-lock-note"
              rows={3}
              maxLength={500}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setSkipping(false)}>
              {t("shell.cancel")}
            </Button>
            <Button onClick={skip} disabled={busy || note.trim() === ""}>
              {t(`${KEY}.skip`)}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {proposal.dialog}
    </SectionCard>
  );
}

/** How an origin checks the key: an nginx and an Apache example, the key left as a placeholder. */
function OriginConfigSamples({ header }: { header: string }) {
  const { t } = useTranslation();
  const variable = `$http_${header.toLowerCase().replaceAll("-", "_")}`;
  const samples = [
    {
      name: "nginx",
      text: `if (${variable} != "<key>") {\n    return 403;\n}`,
    },
    {
      name: "Apache",
      text: `<If "req('${header}') != '<key>'">\n    Require all denied\n</If>`,
    },
  ];
  return (
    <div className="grid gap-2">
      <p className="text-muted-foreground">{t(`${KEY}.samples`)}</p>
      {samples.map((sample) => (
        <div key={sample.name}>
          <p className="text-xs font-medium">{sample.name}</p>
          <pre className="overflow-x-auto rounded bg-muted p-2 text-xs">
            {sample.text}
          </pre>
        </div>
      ))}
    </div>
  );
}
