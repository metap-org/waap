import type { ConfigSources, PolicySnapshot } from "../../api/waf";

export type SnapshotDiff = {
  kind: "added" | "removed" | "changed";
  entity: string;
  id: string;
  /** A short name for the record: its name, value or sensitivity, whichever it has. */
  title: string;
  /** For a change: each field that differs, rendered for display. */
  fields: { field: string; before: string; after: string }[];
};

const show = (value: unknown): string =>
  value === undefined || value === null
    ? "—"
    : typeof value === "string"
      ? value
      : JSON.stringify(value);

function titleOf(data: Record<string, unknown>): string {
  for (const key of ["name", "value", "pathPrefix", "sensitivity"]) {
    const v = data[key];
    if (typeof v === "string" && v) return v;
  }
  return "";
}

/** What differs between two snapshots of the same zone, matched by record id. A record that a
 *  rollback re-created has a new id, so it reads as removed and added rather than changed. */
export function diffSnapshots(
  before: PolicySnapshot,
  after: PolicySnapshot,
): SnapshotDiff[] {
  const out: SnapshotDiff[] = [];
  for (const entity of new Set([
    ...Object.keys(before),
    ...Object.keys(after),
  ])) {
    const was = new Map((before[entity] ?? []).map((r) => [r.id, r.data]));
    const now = new Map((after[entity] ?? []).map((r) => [r.id, r.data]));
    for (const [id, data] of now) {
      const old = was.get(id);
      if (!old) {
        out.push({
          kind: "added",
          entity,
          id,
          title: titleOf(data),
          fields: [],
        });
        continue;
      }
      const fields = [...new Set([...Object.keys(old), ...Object.keys(data)])]
        .filter((f) => JSON.stringify(old[f]) !== JSON.stringify(data[f]))
        .map((f) => ({ field: f, before: show(old[f]), after: show(data[f]) }));
      if (fields.length > 0) {
        out.push({ kind: "changed", entity, id, title: titleOf(data), fields });
      }
    }
    for (const [id, data] of was) {
      if (!now.has(id)) {
        out.push({
          kind: "removed",
          entity,
          id,
          title: titleOf(data),
          fields: [],
        });
      }
    }
  }
  return out;
}

/** The keys of a config version's sources, in the order they are shown. */
export const SOURCE_KEYS = [
  "zone",
  "ddosPolicies",
  "firewallRules",
  "ipAccessLists",
  "globalFirewallRules",
  "globalIpAccessLists",
] as const;

/** A config version's sources as a snapshot diffSnapshots can compare: one list per kind of record
 *  (the zone itself is a list of one). */
export function sourcesSnapshot(
  sources: ConfigSources | undefined,
): PolicySnapshot {
  const out: PolicySnapshot = {};
  if (!sources) return out;
  for (const key of SOURCE_KEYS) {
    const value = sources[key];
    const list = Array.isArray(value) ? value : value ? [value] : [];
    out[key] = list.map((r) => ({ id: r.id, data: r.data }));
  }
  return out;
}

/** Whether an audit entry falls in a version's window: after the previous version was published
 *  and up to this one. With no previous version, everything up to this one. */
export function inWindow(
  at: string,
  after: string | undefined,
  upTo: string | undefined,
): boolean {
  const t = Date.parse(at);
  if (Number.isNaN(t)) return false;
  if (upTo && t > Date.parse(upTo)) return false;
  if (after && t <= Date.parse(after)) return false;
  return true;
}
