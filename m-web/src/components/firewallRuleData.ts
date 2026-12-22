export type RuleData = {
  zoneId?: string;
  name?: string;
  ruleType?: string;
  priority?: number;
  action?: string;
  enabled?: boolean;
  matchCondition?: unknown;
  rateLimitThreshold?: number;
  rateLimitWindow?: number;
  expiresAt?: string | null;
  /** Staged enforcement (ADR-0053): empty is enforce; logOnlySince is written by the server. */
  mode?: "enforce" | "logOnly" | null;
  logOnlySince?: string | null;
};

export const EMPTY: RuleData = {
  name: "",
  ruleType: "waf",
  action: "block",
  priority: 100,
  enabled: true,
  matchCondition: { field: "uri.path", op: "contains", value: "/admin" },
};
