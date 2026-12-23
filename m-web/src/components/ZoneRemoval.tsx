/**
 * Removing a zone and bringing it back (UC-33, ADR-0055). Removing stops protection at once and
 * frees the hostname; the zone can be restored for 30 days, then it is deleted with its rules.
 * The server decides who may do either (`remove` needs the right to delete the zone, `restore` the
 * right to change it) and refuses a restore whose hostname another zone has taken since.
 */
import { useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Alert, Button, toast } from "@metap/ui";
import { useAsyncAction } from "@metap/platform-ui";
import {
  removeZone,
  restoreDaysLeft,
  restoreZone,
  useInvalidateWaf,
  type Zone,
} from "../api/waf";
import { ConfirmAction } from "./ConfirmAction";

const KEY = "waf.zoneDetail.removal";

function useRun() {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  async function go(call: () => Promise<unknown>, done: string) {
    try {
      await run(async () => {
        await call();
        invalidate();
      });
      toast(t(done), { variant: "default" });
      return true;
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
      return false;
    }
  }
  return { busy, go };
}

/** The "Remove zone" button, for a zone that is not removed. */
export function RemoveZoneButton({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { busy, go } = useRun();
  const hostname = zone.data.hostname ?? "";
  // Traffic that still reaches the edge for a removed zone gets "unknown host": say so first.
  const routed = zone.data.dnsRoutingStatus === "routed";
  return (
    <ConfirmAction
      title={t(`${KEY}.confirmTitle`, { hostname })}
      description={
        <>
          {t(`${KEY}.confirmBody`)}
          {routed ? (
            <span className="mt-2 block font-medium text-destructive">
              {t(`${KEY}.dnsWarning`, { hostname })}
            </span>
          ) : null}
        </>
      }
      confirmLabel={t(`${KEY}.remove`)}
      destructive
      onConfirm={async () => {
        if (await go(() => removeZone(zone.id), `${KEY}.removed`)) {
          navigate("/zones");
        }
      }}
    >
      <Button size="sm" variant="destructive" disabled={busy}>
        {t(`${KEY}.remove`)}
      </Button>
    </ConfirmAction>
  );
}

/** What a removed zone shows instead of its actions: when it goes for good, and Restore. */
export function RemovedZoneBanner({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const { busy, go } = useRun();
  const days = restoreDaysLeft(zone.data.removedAt);
  const hostname = zone.data.removedHostname ?? "";
  return (
    <Alert className="mb-4">
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <span className="flex-1">
          {days > 0
            ? t(`${KEY}.bannerRestorable`, { hostname, count: days })
            : t(`${KEY}.bannerExpired`, { hostname })}
        </span>
        {days > 0 ? (
          <ConfirmAction
            title={t(`${KEY}.restore`)}
            description={t(`${KEY}.restoreBody`, { hostname })}
            confirmLabel={t(`${KEY}.restore`)}
            onConfirm={() =>
              void go(() => restoreZone(zone.id), `${KEY}.restored`)
            }
          >
            <Button size="sm" disabled={busy}>
              {t(`${KEY}.restore`)}
            </Button>
          </ConfirmAction>
        ) : null}
      </div>
    </Alert>
  );
}
