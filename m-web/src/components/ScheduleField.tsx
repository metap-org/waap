/**
 * The schedule picker of a scan job (spec 08 §5): how often (manual, daily, weekly, monthly,
 * custom), on which day, at what time (UTC), with a live sentence of what it means. It produces the
 * cron expression the backend runs; only "custom" asks for one typed by hand.
 */
import { useTranslation } from "react-i18next";
import { Input, Label, Select } from "@metap/ui";
import {
  describeSchedule,
  timeOfDay,
  toCron,
  weekdayName,
  type Schedule,
  type ScheduleKind,
} from "../lib/schedule";

const KINDS: ScheduleKind[] = [
  "manual",
  "daily",
  "weekly",
  "monthly",
  "custom",
];

export function ScheduleField({
  value,
  onChange,
}: {
  value: Schedule;
  onChange: (next: Schedule) => void;
}) {
  const { t, i18n } = useTranslation();
  const set = (patch: Partial<Schedule>) => onChange({ ...value, ...patch });
  const showsTime =
    value.kind === "daily" ||
    value.kind === "weekly" ||
    value.kind === "monthly";

  return (
    <div className="grid gap-2">
      <Label htmlFor="scan-frequency">{t("waf.zoneTabs.scans.schedule")}</Label>
      <Select
        id="scan-frequency"
        value={value.kind}
        onValueChange={(kind) => set({ kind: kind as ScheduleKind })}
        options={KINDS.map((kind) => ({
          value: kind,
          label: t(`waf.zoneTabs.scans.frequency.${kind}`),
        }))}
      />
      {value.kind === "weekly" ? (
        <Select
          aria-label={t("waf.zoneTabs.scans.weekday")}
          value={String(value.weekday)}
          onValueChange={(day) => set({ weekday: Number(day) })}
          options={[1, 2, 3, 4, 5, 6, 0].map((day) => ({
            value: String(day),
            label: weekdayName(day, i18n.language),
          }))}
        />
      ) : null}
      {value.kind === "monthly" ? (
        <Select
          aria-label={t("waf.zoneTabs.scans.monthDay")}
          value={String(value.monthDay)}
          onValueChange={(day) => set({ monthDay: Number(day) })}
          options={Array.from({ length: 28 }, (_, i) => ({
            value: String(i + 1),
            label: t("waf.zoneTabs.scans.dayOfMonth", { day: i + 1 }),
          }))}
        />
      ) : null}
      {showsTime ? (
        <Input
          type="time"
          aria-label={t("waf.zoneTabs.scans.timeUtc")}
          value={timeOfDay(value)}
          onChange={(e) => {
            const [hour, minute] = e.target.value.split(":").map(Number);
            if (Number.isFinite(hour) && Number.isFinite(minute))
              set({ hour, minute });
          }}
        />
      ) : null}
      {value.kind === "custom" ? (
        <Input
          className="font-mono"
          aria-label={t("waf.zoneTabs.scans.cron")}
          placeholder="0 3 * * 1-5"
          value={value.cron}
          onChange={(e) => set({ cron: e.target.value })}
        />
      ) : null}
      <p className="text-xs text-muted-foreground">
        {value.kind === "custom"
          ? t("waf.zoneTabs.scans.cronHint")
          : describeSchedule(toCron(value), t, i18n.language)}
      </p>
    </div>
  );
}
