/**
 * Moving a zone to another account (UC-82, ADR-0058). The zone's account makes a one-time code and
 * hands it over however it likes; an admin of the other account enters it to take the zone. The
 * server decides who may do either (offering needs the right to delete the zone, taking it the
 * right to create zones in the account it goes to) and what moves: the policy goes with the zone,
 * the origin keys are deleted, events, scans and the audit trail stay behind.
 */
import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Button,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  toast,
} from "@metap/ui";
import { useAsyncAction } from "@metap/platform-ui";
import {
  ENTITIES,
  acceptTransfer,
  cancelTransfer,
  offerTransfer,
  transferPending,
  useInvalidateWaf,
  useRecords,
  type TransferOffer,
  type Zone,
} from "../api/waf";
import { ConfirmAction } from "./ConfirmAction";
import { copy } from "../pages/onboarding/shared";

const KEY = "waf.zoneDetail.transfer";

function message(e: unknown) {
  return e instanceof Error ? e.message : String(e);
}

/** On a zone: "Transfer to another account", or the pending offer with Cancel. */
export function TransferZoneButton({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [offer, setOffer] = useState<TransferOffer | null>(null);
  const hostname = zone.data.hostname ?? "";

  async function make() {
    try {
      await run(async () => {
        const res = await offerTransfer(zone.id);
        setOffer(res.data);
        invalidate();
      });
    } catch (e) {
      toast(message(e), { variant: "destructive" });
    }
  }

  async function withdraw() {
    try {
      await run(async () => {
        await cancelTransfer(zone.id);
        invalidate();
      });
      toast(t(`${KEY}.cancelled`), { variant: "default" });
    } catch (e) {
      toast(message(e), { variant: "destructive" });
    }
  }

  const pending = transferPending(zone.data);
  return (
    <>
      {pending ? (
        <span className="flex items-center gap-2 text-sm text-muted-foreground">
          {t(`${KEY}.pending`, {
            until: new Date(zone.data.transferExpiresAt ?? "").toLocaleString(),
          })}
          <Button
            size="sm"
            variant="outline"
            disabled={busy}
            onClick={() => void withdraw()}
          >
            {t(`${KEY}.cancel`)}
          </Button>
        </span>
      ) : null}
      <ConfirmAction
        title={t(`${KEY}.confirmTitle`, { hostname })}
        description={t(
          pending ? `${KEY}.confirmBodyReplace` : `${KEY}.confirmBody`,
        )}
        confirmLabel={t(`${KEY}.makeCode`)}
        onConfirm={() => void make()}
      >
        <Button size="sm" variant="outline" disabled={busy}>
          {t(pending ? `${KEY}.newCode` : `${KEY}.offer`)}
        </Button>
      </ConfirmAction>
      {offer?.code ? (
        <Dialog open onOpenChange={(open) => !open && setOffer(null)}>
          <DialogContent className="max-w-lg">
            <DialogHeader>
              <DialogTitle>{t(`${KEY}.codeTitle`, { hostname })}</DialogTitle>
            </DialogHeader>
            <p className="text-sm">{t(`${KEY}.codeBody`)}</p>
            <code className="block break-all rounded bg-muted p-3 text-sm">
              {offer.code}
            </code>
            <p className="text-xs text-muted-foreground">
              {t(`${KEY}.codeExpires`, {
                until: new Date(offer.expiresAt ?? "").toLocaleString(),
              })}
            </p>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => copy(offer.code ?? "", t(`${KEY}.copied`))}
              >
                {t(`${KEY}.copy`)}
              </Button>
              <Button onClick={() => setOffer(null)}>{t(`${KEY}.done`)}</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}

/** On the zone list: take a zone another account offered, with its code. */
export function AcceptTransferButton() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [open, setOpen] = useState(false);
  const [code, setCode] = useState("");
  const [accountId, setAccountId] = useState("");
  const [error, setError] = useState<string | null>(null);
  const accounts = useRecords<{ name?: string }>(
    ENTITIES.accounts,
    { status: "active" },
    100,
  );
  const options = (accounts.data ?? []).map((a) => ({
    value: a.id,
    label: a.data.name ?? a.id,
  }));
  // With one account to choose from, it is the one.
  const target =
    accountId || (options.length === 1 ? (options[0]?.value ?? "") : "");

  async function submit() {
    setError(null);
    try {
      await run(async () => {
        const res = await acceptTransfer(code.trim(), target);
        invalidate();
        setOpen(false);
        setCode("");
        toast(
          res.data.verified
            ? t(`${KEY}.taken`, { hostname: res.data.hostname })
            : t(`${KEY}.takenVerify`, { hostname: res.data.hostname }),
          { variant: "default" },
        );
        navigate(`/zones/${res.data.zoneId}`);
      });
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}>
        {t(`${KEY}.accept`)}
      </Button>
      {open ? (
        <Dialog open onOpenChange={(next) => !next && setOpen(false)}>
          <DialogContent className="max-w-lg">
            <DialogHeader>
              <DialogTitle>{t(`${KEY}.acceptTitle`)}</DialogTitle>
            </DialogHeader>
            <p className="text-sm">{t(`${KEY}.acceptBody`)}</p>
            <div className="space-y-3">
              <div>
                <Label htmlFor="transfer-code">{t(`${KEY}.code`)}</Label>
                <Input
                  id="transfer-code"
                  value={code}
                  placeholder="zt_…"
                  autoComplete="off"
                  onChange={(e) => setCode(e.target.value)}
                />
              </div>
              {options.length > 1 ? (
                <div>
                  <Label htmlFor="transfer-account">{t(`${KEY}.into`)}</Label>
                  <Select
                    id="transfer-account"
                    value={accountId}
                    onValueChange={(value) => setAccountId(String(value))}
                    options={[
                      { value: "", label: t(`${KEY}.chooseAccount`) },
                      ...options,
                    ]}
                  />
                </div>
              ) : null}
              {error ? (
                <Alert variant="destructive">
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              ) : null}
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setOpen(false)}>
                {t(`${KEY}.close`)}
              </Button>
              <Button
                disabled={busy || !code.trim() || !target}
                onClick={() => void submit()}
              >
                {t(`${KEY}.take`)}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
