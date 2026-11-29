/**
 * Under Attack mode of one zone (UC-50): an emergency switch with an end time. The server decides
 * who may use it (whoever may change the zone's firewall rules).
 */
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge, Button, SectionCard, Select, toast } from "@metap/ui";
import { useAsyncAction } from "@metap/platform-ui";
import {
  disableUnderAttack,
  enableUnderAttack,
  useInvalidateWaf,
  type Zone,
} from "../api/waf";
import { ConfirmAction } from "./ConfirmAction";

const DURATIONS = [1, 2, 6, 24, 72];

export function ZoneUnderAttack({ zone }: { zone: Zone }) {
  const { t, i18n } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [hours, setHours] = useState(2);
  // Read once per mount and after each change: close enough for a mode measured in hours.
  const [now, setNow] = useState(() => Date.now());
  const until = zone.data.underAttackUntil
    ? new Date(zone.data.underAttackUntil)
    : null;
  const on = until !== null && until.getTime() > now;
  const active = (zone.data.status ?? zone.status) === "active";
  const key = "waf.zoneTabs.overview.underAttack";
  const duration = t(`${key}.hours`, { count: hours });

  async function change(call: () => Promise<unknown>) {
    try {
      await run(async () => {
        await call();
        setNow(Date.now());
        invalidate();
      });
      toast(t(`${key}.requested`), { variant: "default" });
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  return (
    <SectionCard
      title={t(`${key}.title`)}
      description={t(`${key}.description`)}
    >
      <div className="flex flex-wrap items-end gap-3">
        <Badge variant={on && active ? "destructive" : "secondary"}>
          {on
            ? t(`${key}.onUntil`, {
                time: until.toLocaleString(i18n.language),
              })
            : t(`${key}.off`)}
        </Badge>
        {active ? (
          <>
            <label className="grid gap-1 text-xs text-muted-foreground">
              {t(`${key}.duration`)}
              <Select
                value={String(hours)}
                onValueChange={(value) => setHours(Number(value))}
                options={DURATIONS.map((n) => ({
                  value: String(n),
                  label: t(`${key}.hours`, { count: n }),
                }))}
              />
            </label>
            <ConfirmAction
              title={t(`${key}.title`)}
              description={`${t(`${key}.confirmEnable`, { duration })} ${t(`${key}.warning`)}`}
              confirmLabel={t(`${key}.${on ? "extend" : "enable"}`)}
              destructive={!on}
              onConfirm={() => change(() => enableUnderAttack(zone.id, hours))}
            >
              <Button
                size="sm"
                variant={on ? "outline" : "destructive"}
                disabled={busy}
              >
                {t(`${key}.${on ? "extend" : "enable"}`)}
              </Button>
            </ConfirmAction>
          </>
        ) : (
          <span className="text-sm text-muted-foreground">
            {t(`${key}.needsActive`)}
          </span>
        )}
        {on ? (
          <ConfirmAction
            title={t(`${key}.title`)}
            description={t(`${key}.confirmDisable`)}
            confirmLabel={t(`${key}.disable`)}
            onConfirm={() => change(() => disableUnderAttack(zone.id))}
          >
            <Button size="sm" disabled={busy}>
              {t(`${key}.disable`)}
            </Button>
          </ConfirmAction>
        ) : null}
      </div>
    </SectionCard>
  );
}
