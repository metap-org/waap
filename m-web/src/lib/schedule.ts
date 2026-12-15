/**
 * A scan job's schedule as people pick it (manual, daily, weekly, monthly at a time of day, UTC),
 * and the 5-field cron expression the backend runs (`m-management/scanning/schedule.go` reads it
 * in UTC). A cron the picker cannot express stays "custom" and is kept as typed.
 */

export type ScheduleKind = "manual" | "daily" | "weekly" | "monthly" | "custom";

export type Schedule = {
  kind: ScheduleKind;
  /** Hour and minute, UTC. */
  hour: number;
  minute: number;
  /** 0 = Sunday … 6 = Saturday (weekly). */
  weekday: number;
  /** 1 to 28, so every month has it (monthly). */
  monthDay: number;
  /** The expression itself (custom). */
  cron: string;
};

export const DEFAULT_SCHEDULE: Schedule = {
  kind: "daily",
  hour: 3,
  minute: 0,
  weekday: 1,
  monthDay: 1,
  cron: "",
};

const NUMBER = /^\d+$/;

/** The cron expression of s; "" for a manual-only job. */
export function toCron(s: Schedule): string {
  switch (s.kind) {
    case "manual":
      return "";
    case "daily":
      return `${s.minute} ${s.hour} * * *`;
    case "weekly":
      return `${s.minute} ${s.hour} * * ${s.weekday}`;
    case "monthly":
      return `${s.minute} ${s.hour} ${s.monthDay} * *`;
    case "custom":
      return s.cron.trim();
  }
}

/** What the picker shows for a stored expression: one of its kinds, else custom. */
export function fromCron(cron: string | undefined): Schedule {
  const text = (cron ?? "").trim();
  if (text === "") return { ...DEFAULT_SCHEDULE, kind: "manual" };
  const custom: Schedule = { ...DEFAULT_SCHEDULE, kind: "custom", cron: text };
  const parts = text.split(/\s+/);
  if (parts.length !== 5) return custom;
  const [minute = "", hour = "", dom = "", month = "", dow = ""] = parts;
  if (!NUMBER.test(minute) || !NUMBER.test(hour) || month !== "*")
    return custom;
  const at = { minute: Number(minute), hour: Number(hour) };
  if (at.minute > 59 || at.hour > 23) return custom;
  if (dom === "*" && dow === "*")
    return { ...DEFAULT_SCHEDULE, ...at, kind: "daily" };
  if (dom === "*" && NUMBER.test(dow) && Number(dow) <= 6)
    return { ...DEFAULT_SCHEDULE, ...at, kind: "weekly", weekday: Number(dow) };
  if (dow === "*" && NUMBER.test(dom) && Number(dom) >= 1 && Number(dom) <= 28)
    return {
      ...DEFAULT_SCHEDULE,
      ...at,
      kind: "monthly",
      monthDay: Number(dom),
    };
  return custom;
}

/** "03:00" */
export function timeOfDay(s: Pick<Schedule, "hour" | "minute">): string {
  return `${String(s.hour).padStart(2, "0")}:${String(s.minute).padStart(2, "0")}`;
}

/** The weekday's name in locale, 0 = Sunday. */
export function weekdayName(day: number, locale: string): string {
  // 2026-12-13 is a Sunday.
  const date = new Date(Date.UTC(2026, 11, 13 + day));
  return new Intl.DateTimeFormat(locale, {
    weekday: "long",
    timeZone: "UTC",
  }).format(date);
}

/**
 * A sentence for a stored expression, built from the translation function: "Every Monday at 03:00
 * UTC". A custom expression is shown as it is, a manual job as "manual".
 */
export function describeSchedule(
  cron: string | undefined,
  t: (key: string, options?: Record<string, unknown>) => string,
  locale: string,
): string {
  const s = fromCron(cron);
  const time = timeOfDay(s);
  switch (s.kind) {
    case "manual":
      return t("waf.zoneTabs.scans.manual");
    case "daily":
      return t("waf.zoneTabs.scans.everyDay", { time });
    case "weekly":
      return t("waf.zoneTabs.scans.everyWeek", {
        day: weekdayName(s.weekday, locale),
        time,
      });
    case "monthly":
      return t("waf.zoneTabs.scans.everyMonth", { day: s.monthDay, time });
    case "custom":
      return s.cron;
  }
}
