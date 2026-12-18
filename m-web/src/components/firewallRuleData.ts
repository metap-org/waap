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
};

export const EMPTY: RuleData = {
  name: "",
  ruleType: "waf",
  action: "block",
  priority: 100,
  enabled: true,
  matchCondition: { field: "uri.path", op: "contains", value: "/admin" },
};
