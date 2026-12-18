import { useTranslation } from "react-i18next";
import {
  Button,
  ButtonGroup,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  TagsInput,
  Toggle,
  Textarea,
} from "@metap/ui";
import { type WafRecord } from "../api/waf";
import { ActionPicker, SectionLabel } from "./RuleFormParts";
import {
  FIELDS,
  FIELD_LABEL_KEYS,
  OPS,
  OP_LABEL_KEYS,
  type BuilderCombinator,
  type BuilderState,
  type MatchField,
  type MatchOp,
  type Predicate,
} from "../lib/matchCondition";
import type { Dispatch, SetStateAction } from "react";
import { type RuleData } from "./firewallRuleData";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editing: WafRecord<RuleData> | null;
  draft: RuleData;
  setDraft: Dispatch<SetStateAction<RuleData>>;
  builder: BuilderState;
  setBuilder: Dispatch<SetStateAction<BuilderState>>;
  conditionMode: "builder" | "advanced";
  conditionText: string;
  setConditionText: (text: string) => void;
  autoFellBackToAdvanced: boolean;
  expiry: string;
  setExpiry: (expiry: string) => void;
  busy: boolean;
  updatePredicate: (index: number, patch: Partial<Predicate>) => void;
  addPredicate: () => void;
  removePredicate: (index: number) => void;
  switchToAdvanced: () => void;
  switchToBuilder: () => void;
  save: () => void | Promise<void>;
};

/** The create/edit form of one firewall rule: name, what it matches (builder or raw JSON), the
 *  action and, for a rate limit, its threshold. State lives in `FirewallRulesPanel`. */
export function FirewallRuleDialog({
  open,
  onOpenChange,
  editing,
  draft,
  setDraft,
  builder,
  setBuilder,
  conditionMode,
  conditionText,
  setConditionText,
  autoFellBackToAdvanced,
  expiry,
  setExpiry,
  busy,
  updatePredicate,
  addPredicate,
  removePredicate,
  switchToAdvanced,
  switchToBuilder,
  save,
}: Props) {
  const { t } = useTranslation();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* Header and footer stay put; only the body scrolls. */}
      <DialogContent className="flex max-h-[90vh] max-w-3xl flex-col gap-0 p-0">
        <DialogHeader className="px-lg pb-md pt-lg">
          <DialogTitle>
            {editing
              ? t("waf.zoneTabs.rules.editRule")
              : t("waf.zoneTabs.rules.newRule")}
          </DialogTitle>
          <p className="text-sm text-muted-foreground">
            {t("waf.zoneTabs.rules.dialogHint")}
          </p>
        </DialogHeader>

        <div className="grid gap-6 overflow-y-auto border-y border-border px-lg py-lg">
          <div>
            <Label htmlFor="rule-name">{t("waf.zoneTabs.rules.name")}</Label>
            <Input
              id="rule-name"
              value={draft.name ?? ""}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </div>

          <section>
            <SectionLabel
              aside={
                <>
                  {conditionMode === "builder" &&
                  builder.predicates.length > 1 ? (
                    <ButtonGroup
                      aria-label={t("waf.zoneTabs.rules.combinatorLabel")}
                    >
                      {(["all", "any"] as const).map((value) => (
                        <Button
                          key={value}
                          type="button"
                          size="sm"
                          variant={
                            builder.combinator === value ? "default" : "outline"
                          }
                          aria-pressed={builder.combinator === value}
                          onClick={() =>
                            setBuilder((current) => ({
                              ...current,
                              combinator: value as BuilderCombinator,
                            }))
                          }
                        >
                          {t(
                            value === "all"
                              ? "waf.zoneTabs.rules.combinatorAll"
                              : "waf.zoneTabs.rules.combinatorAny",
                          )}
                        </Button>
                      ))}
                    </ButtonGroup>
                  ) : null}
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={
                      conditionMode === "builder"
                        ? switchToAdvanced
                        : switchToBuilder
                    }
                  >
                    {conditionMode === "builder"
                      ? t("waf.zoneTabs.rules.switchToAdvanced")
                      : t("waf.zoneTabs.rules.switchToBuilder")}
                  </Button>
                </>
              }
            >
              {t("waf.zoneTabs.rules.sectionWhen")}
            </SectionLabel>

            {conditionMode === "builder" ? (
              <div className="grid gap-2">
                {builder.predicates.length === 0 ? (
                  <div className="rounded-md border border-dashed border-border p-4 text-center text-sm text-muted-foreground">
                    {t("waf.zoneTabs.rules.noPredicatesYet")}
                  </div>
                ) : null}
                {builder.predicates.map((predicate, index) => (
                  // One condition reads left to right as a sentence: "If | path | contains | /x".
                  <div
                    key={index}
                    className="grid items-start gap-2 sm:grid-cols-[2.75rem_9.5rem_10.5rem_minmax(0,1fr)_auto]"
                  >
                    <span className="pt-2.5 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                      {index === 0
                        ? t("waf.zoneTabs.rules.if")
                        : t(
                            builder.combinator === "any"
                              ? "waf.zoneTabs.rules.or"
                              : "waf.zoneTabs.rules.and",
                          )}
                    </span>
                    <Select
                      aria-label={t("waf.zoneTabs.rules.fieldLabel")}
                      value={predicate.field}
                      onValueChange={(value) =>
                        updatePredicate(index, { field: value as MatchField })
                      }
                      options={FIELDS.map((f) => ({
                        value: f,
                        label: t(`waf.zoneTabs.rules.${FIELD_LABEL_KEYS[f]}`),
                      }))}
                    />
                    <Select
                      aria-label={t("waf.zoneTabs.rules.operatorLabel")}
                      value={predicate.op}
                      onValueChange={(value) =>
                        updatePredicate(index, { op: value as MatchOp })
                      }
                      options={OPS.map((op) => ({
                        value: op,
                        label: t(`waf.zoneTabs.rules.${OP_LABEL_KEYS[op]}`),
                      }))}
                    />
                    {predicate.op === "in" || predicate.op === "notIn" ? (
                      <TagsInput
                        value={predicate.values}
                        onChange={(values) =>
                          updatePredicate(index, { values })
                        }
                        placeholder={t("waf.zoneTabs.rules.valuesLabel")}
                      />
                    ) : (
                      <Input
                        aria-label={t("waf.zoneTabs.rules.valueLabel")}
                        placeholder={
                          predicate.field === "sourceIpCidr"
                            ? t("waf.zoneTabs.rules.valuePlaceholderCidr")
                            : predicate.op === "regex"
                              ? t("waf.zoneTabs.rules.valuePlaceholderRegex")
                              : t("waf.zoneTabs.rules.valueLabel")
                        }
                        value={predicate.value}
                        onChange={(e) =>
                          updatePredicate(index, { value: e.target.value })
                        }
                      />
                    )}
                    <Button
                      type="button"
                      variant="ghost"
                      aria-label={t("waf.zoneTabs.rules.removePredicate")}
                      title={t("waf.zoneTabs.rules.removePredicate")}
                      onClick={() => removePredicate(index)}
                    >
                      ×
                    </Button>
                    {predicate.field === "header" ? (
                      <Input
                        className="sm:col-start-2 sm:col-end-5"
                        placeholder={t(
                          "waf.zoneTabs.rules.headerNamePlaceholder",
                        )}
                        aria-label={t("waf.zoneTabs.rules.headerNameLabel")}
                        value={predicate.param}
                        onChange={(e) =>
                          updatePredicate(index, { param: e.target.value })
                        }
                      />
                    ) : null}
                  </div>
                ))}
                <div>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={addPredicate}
                  >
                    {t("waf.zoneTabs.rules.addPredicate")}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="grid gap-2">
                {autoFellBackToAdvanced ? (
                  <p className="text-xs text-destructive">
                    {t("waf.zoneTabs.rules.advancedFallbackNotice")}
                  </p>
                ) : null}
                <Textarea
                  id="rule-condition"
                  rows={8}
                  className="font-mono text-xs"
                  value={conditionText}
                  onChange={(e) => setConditionText(e.target.value)}
                />
              </div>
            )}
          </section>

          <section>
            <SectionLabel>{t("waf.zoneTabs.rules.sectionThen")}</SectionLabel>
            <ActionPicker
              label={t("waf.zoneTabs.rules.action")}
              value={draft.action}
              onChange={(value) => setDraft({ ...draft, action: value })}
              options={[
                {
                  value: "block",
                  label: t("waf.zoneTabs.rules.actionBlock"),
                  hint: t("waf.zoneTabs.rules.actionBlockHint"),
                },
                {
                  value: "challenge",
                  label: t("waf.zoneTabs.rules.actionChallenge"),
                  hint: t("waf.zoneTabs.rules.actionChallengeHint"),
                },
                {
                  value: "log",
                  label: t("waf.zoneTabs.rules.actionLog"),
                  hint: t("waf.zoneTabs.rules.actionLogHint"),
                },
                {
                  value: "allow",
                  label: t("waf.zoneTabs.rules.actionAllow"),
                  hint: t("waf.zoneTabs.rules.actionAllowHint"),
                },
              ]}
            />
            {/* A rate-limit rule is the same rule with a counter in front: it acts only once a
                  client has sent more than this many requests within the window. `ipFirewall`/
                  `geoFirewall` rule types were removed (Increment 2): IP lists have their own
                  screen, and a country rule is an ordinary rule on the `country` field. */}
            <div className="mt-4 rounded-md border border-border p-3">
              <div className="flex items-center gap-2">
                <Toggle
                  id="rule-rate-limit"
                  checked={draft.ruleType === "rateLimit"}
                  onCheckedChange={(checked) =>
                    setDraft({
                      ...draft,
                      ruleType: checked ? "rateLimit" : "waf",
                    })
                  }
                />
                <Label htmlFor="rule-rate-limit">
                  {t("waf.zoneTabs.rules.typeRateLimit")}
                </Label>
              </div>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("waf.zoneTabs.rules.rateLimitHint")}
              </p>
              {draft.ruleType === "rateLimit" ? (
                <div className="mt-3 grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="rl-threshold">
                      {t("waf.zoneTabs.rules.requests")}
                    </Label>
                    <Input
                      id="rl-threshold"
                      type="number"
                      value={draft.rateLimitThreshold ?? 100}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          rateLimitThreshold: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                  <div>
                    <Label htmlFor="rl-window">
                      {t("waf.zoneTabs.rules.windowSeconds")}
                    </Label>
                    <Input
                      id="rl-window"
                      type="number"
                      value={draft.rateLimitWindow ?? 60}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          rateLimitWindow: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                </div>
              ) : null}
            </div>
          </section>

          {/* Priority is set for a new rule (after the last one) and rarely needs touching, so
                it sits behind a line that says what it currently is. */}
          <details className="group rounded-md border border-border">
            <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-sm">
              <span className="font-medium">
                {t("waf.zoneTabs.rules.sectionOptions")}
              </span>
              <span className="text-xs text-muted-foreground">
                {t("waf.zoneTabs.rules.priority")} {draft.priority ?? 100} ·{" "}
                {t(
                  expiry === ""
                    ? "waf.zoneTabs.rules.expiryNever"
                    : expiry === "keep"
                      ? "waf.zoneTabs.rules.expiryKeep"
                      : "waf.zoneTabs.rules.expiryTemporary",
                )}
              </span>
            </summary>
            <div className="grid gap-3 border-t border-border p-3 sm:grid-cols-2">
              <div>
                <Label htmlFor="rule-priority">
                  {t("waf.zoneTabs.rules.priority")}
                </Label>
                <Input
                  id="rule-priority"
                  type="number"
                  value={draft.priority ?? 100}
                  onChange={(e) =>
                    setDraft({ ...draft, priority: Number(e.target.value) })
                  }
                />
                <p className="mt-1 text-xs text-muted-foreground">
                  {t("waf.zoneTabs.rules.priorityHint")}
                </p>
              </div>
              <div>
                <Label htmlFor="rule-expiry">
                  {t("waf.zoneTabs.rules.expiry")}
                </Label>
                <Select
                  id="rule-expiry"
                  value={expiry}
                  onValueChange={(value) => setExpiry(String(value))}
                  options={[
                    {
                      value: "",
                      label: t("waf.zoneTabs.rules.expiryNever"),
                    },
                    ...(editing?.data.expiresAt
                      ? [
                          {
                            value: "keep",
                            label: t("waf.zoneTabs.rules.expiryKeep"),
                          },
                        ]
                      : []),
                    { value: "1", label: t("waf.zoneTabs.rules.expiry1h") },
                    { value: "6", label: t("waf.zoneTabs.rules.expiry6h") },
                    { value: "24", label: t("waf.zoneTabs.rules.expiry24h") },
                    { value: "168", label: t("waf.zoneTabs.rules.expiry7d") },
                  ]}
                />
                <p className="mt-1 text-xs text-muted-foreground">
                  {t("waf.zoneTabs.rules.expiryHint")}
                </p>
              </div>
            </div>
          </details>
        </div>

        <DialogFooter className="mt-0 px-lg py-md">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("waf.common.cancel")}
          </Button>
          <Button onClick={save} disabled={busy}>
            {t("waf.common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
