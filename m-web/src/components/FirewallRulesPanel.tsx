/**
 * Module 4 — firewall rules. One engine for WAF custom rules, rate limiting and IP/geo firewall
 * (`docs/01-product-vision.md`'s deliberate decision not to ship three separate features), which
 * is why `ruleType` is a field on one entity rather than three entities.
 *
 * Priority is what makes this more than a CRUD list: rules are evaluated in priority order and the
 * first match wins, so the screen has to show that order and let it be changed. Reordering swaps
 * two rules' `priority` values rather than renumbering the whole list — two writes instead of N,
 * and no window where two rules share a priority.
 *
 * Shared by two contexts, distinguished only by whether `zoneId` is passed:
 * - `../pages/zone/ZoneRulesTab.tsx` — one zone's own rules (`zoneId` set).
 * - `../pages/GlobalRulesPage.tsx` — global ("global") rules that apply to every zone
 *   (`zoneId` omitted). See `../../../c-config-distributor/management`'s
 *   `GlobalRulesFor` for how a `zoneId: null` row gets merged into every zone at compile
 *   time.
 *
 * The global fetch can't ask the server to filter `zoneId IS NULL` through this hook:
 * `@metap/platform-ui`'s `useRecords` strips any filter value that is `""`/`undefined`
 * before building the query string, so the backend's own `?zoneId=` (empty string) → `IS
 * NULL` convention (metap's `pkg/query`) is unreachable through it. Fetching all
 * rows unfiltered and filtering client-side for `!rule.data.zoneId` is the workaround — changing
 * the shared hook is out of scope here (it would affect every other consumer app).
 */
import { ConfirmAction } from "./ConfirmAction";
import { useChangeProposal } from "./useChangeProposal";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  Badge,
  Button,
  EmptyState,
  SectionCard,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from "@metap/ui";
import {
  ENTITIES,
  createRecord,
  deleteRecord,
  syncConfigState,
  updateRecord,
  useInvalidateWaf,
  useRecords,
  type WafRecord,
} from "../api/waf";
import {
  ApiErrorMessage,
  formatDateTime,
  useAsyncAction,
} from "@metap/platform-ui";
import { StatusBadge } from "./primitives";
import {
  builderToJson,
  emptyPredicate,
  jsonToBuilder,
  type BuilderState,
  type Predicate,
} from "../lib/matchCondition";
import { FirewallRuleDialog } from "./FirewallRuleDialog";
import { EMPTY, type RuleData } from "./firewallRuleData";

/** `zoneId` present -> this zone's own rules (unchanged behaviour). Omitted -> every global
 *  rule, fetched unfiltered and filtered client-side (see the file header for why). */
export function FirewallRulesPanel({ zoneId }: { zoneId?: string }) {
  const { t, i18n } = useTranslation();
  const invalidate = useInvalidateWaf();
  const scoped = useRecords<RuleData>(
    ENTITIES.firewallRules,
    zoneId ? { zoneId } : {},
    zoneId ? 100 : 200,
  );
  const rules = zoneId
    ? scoped
    : { ...scoped, data: scoped.data?.filter((r) => !r.data.zoneId) };
  const [editing, setEditing] = useState<WafRecord<RuleData> | null>(null);
  const [draft, setDraft] = useState<RuleData>(EMPTY);
  const [conditionText, setConditionText] = useState(
    JSON.stringify(EMPTY.matchCondition, null, 2),
  );
  // `null` builder means "this condition is too complex for the builder" — `mode` then stays
  // (or is forced to) "advanced" and the raw JSON editor is the only way to change it.
  const [builder, setBuilder] = useState<BuilderState>(
    jsonToBuilder(EMPTY.matchCondition) ?? {
      combinator: "all",
      predicates: [],
    },
  );
  const [conditionMode, setConditionMode] = useState<"builder" | "advanced">(
    "builder",
  );
  // Distinguishes "started in advanced mode because this rule's saved condition uses nested
  // groups the builder can't show" from "the user chose Advanced themselves" — only the former
  // needs the persistent inline notice, the latter is just a normal mode the user picked.
  const [autoFellBackToAdvanced, setAutoFellBackToAdvanced] = useState(false);
  const [open, setOpen] = useState(false);
  // "" = permanent, "keep" = leave an existing expiry as it is, else hours from now (UC-51).
  const [expiry, setExpiry] = useState("");
  const { busy, run } = useAsyncAction();
  const proposal = useChangeProposal(zoneId);

  function loadCondition(condition: unknown) {
    setConditionText(JSON.stringify(condition ?? null, null, 2));
    const parsed = jsonToBuilder(condition);
    if (parsed) {
      setBuilder(parsed);
      setConditionMode("builder");
      setAutoFellBackToAdvanced(false);
    } else {
      setConditionMode("advanced");
      setAutoFellBackToAdvanced(true);
    }
  }

  function updatePredicate(index: number, patch: Partial<Predicate>) {
    setBuilder((current) => ({
      ...current,
      predicates: current.predicates.map((p, i) =>
        i === index ? { ...p, ...patch } : p,
      ),
    }));
  }

  function addPredicate() {
    setBuilder((current) => ({
      ...current,
      predicates: [...current.predicates, emptyPredicate()],
    }));
  }

  function removePredicate(index: number) {
    setBuilder((current) => ({
      ...current,
      predicates: current.predicates.filter((_, i) => i !== index),
    }));
  }

  function switchToAdvanced() {
    setConditionText(JSON.stringify(builderToJson(builder), null, 2));
    setConditionMode("advanced");
    setAutoFellBackToAdvanced(false);
  }

  function switchToBuilder() {
    let parsed: unknown;
    try {
      parsed = JSON.parse(conditionText);
    } catch {
      toast(t("waf.zoneTabs.rules.toastInvalidJson"), {
        variant: "destructive",
      });
      return;
    }
    const next = jsonToBuilder(parsed);
    if (!next) {
      toast(t("waf.zoneTabs.rules.advancedFallbackNotice"), {
        variant: "destructive",
      });
      return;
    }
    setBuilder(next);
    setConditionMode("builder");
  }

  // Sorted here rather than by the list API: `priority` is not in the entity's sortable fields,
  // and the list is small (one zone's rules, or the tenant's global rules), so ordering
  // client-side is cheaper than widening the metadata for it.
  const ordered = [...(rules.data ?? [])].sort(
    (a, b) => (a.data.priority ?? 0) - (b.data.priority ?? 0),
  );

  function startCreate() {
    setEditing(null);
    const nextPriority =
      ordered.length > 0
        ? (ordered[ordered.length - 1]?.data.priority ?? 0) + 10
        : 100;
    setDraft({ ...EMPTY, priority: nextPriority });
    setExpiry("");
    loadCondition(EMPTY.matchCondition);
    setOpen(true);
  }

  function startEdit(rule: WafRecord<RuleData>) {
    setEditing(rule);
    setDraft(rule.data);
    setExpiry(rule.data.expiresAt ? "keep" : "");
    loadCondition(rule.data.matchCondition);
    setOpen(true);
  }

  async function save() {
    await run(async () => {
      let matchCondition: unknown;
      if (conditionMode === "builder") {
        matchCondition = builderToJson(builder);
      } else {
        try {
          matchCondition = JSON.parse(conditionText);
        } catch {
          toast(t("waf.zoneTabs.rules.toastInvalidJson"), {
            variant: "destructive",
          });
          return;
        }
      }
      const expiresAt =
        expiry === "keep"
          ? draft.expiresAt
          : expiry === ""
            ? null
            : new Date(Date.now() + Number(expiry) * 3600 * 1000).toISOString();
      const payload = zoneId
        ? { ...draft, matchCondition, zoneId, expiresAt }
        : { ...draft, matchCondition, expiresAt };
      const written = editing
        ? await proposal.write(
            () =>
              updateRecord(
                ENTITIES.firewallRules,
                editing.id,
                editing.version,
                payload,
              ),
            [
              {
                op: "update",
                entity: ENTITIES.firewallRules,
                id: editing.id,
                data: payload,
              },
            ],
          )
        : await proposal.write(
            () => createRecord(ENTITIES.firewallRules, payload),
            [{ op: "create", entity: ENTITIES.firewallRules, data: payload }],
          );
      if (!written) {
        setOpen(false);
        return;
      }
      // A global (global) rule has no single zone to resync — the next periodic resync
      // picks it up, an accepted v1 trade-off (see `sync.rs`'s `zone_id_from_event`).
      if (zoneId) {
        await syncConfigState(zoneId);
      }
      invalidate();
      setOpen(false);
      toast(t("waf.zoneTabs.rules.toastSaved"), { variant: "default" });
    });
  }

  async function remove(rule: WafRecord<RuleData>) {
    await run(async () => {
      const written = await proposal.write(
        () => deleteRecord(ENTITIES.firewallRules, rule.id, rule.version),
        [{ op: "delete", entity: ENTITIES.firewallRules, id: rule.id }],
      );
      if (!written) return;
      if (zoneId) {
        await syncConfigState(zoneId);
      }
      invalidate();
      toast(t("waf.zoneTabs.rules.toastDeleted"), { variant: "default" });
    });
  }

  /** Moves a rule between blocking and log only (ADR-0053): a rule change, so under change control
   *  it is proposed. Log only holds the rule back even when the zone enforces. */
  async function setMode(
    rule: WafRecord<RuleData>,
    mode: "enforce" | "logOnly",
  ) {
    await run(async () => {
      const data = { mode };
      const written = await proposal.write(
        () => updateRecord(ENTITIES.firewallRules, rule.id, rule.version, data),
        [
          {
            op: "update",
            entity: ENTITIES.firewallRules,
            id: rule.id,
            data,
          },
        ],
      );
      if (!written) return;
      if (zoneId) {
        await syncConfigState(zoneId);
      }
      invalidate();
      toast(t(`waf.zoneTabs.rules.toastMode.${mode}`), { variant: "default" });
    });
  }

  /** Swaps this rule's priority with its neighbour's — see the file header for why swap, not
   *  renumber. */
  async function move(rule: WafRecord<RuleData>, direction: -1 | 1) {
    const index = ordered.findIndex((r) => r.id === rule.id);
    const neighbour = ordered[index + direction];
    if (!neighbour) return;
    await run(async () => {
      const swap = [
        { rule, priority: neighbour.data.priority },
        { rule: neighbour, priority: rule.data.priority },
      ];
      // Change control refuses the first of the two, so neither is written and both are proposed.
      await proposal.write(
        async () => {
          for (const { rule: target, priority } of swap) {
            await updateRecord(
              ENTITIES.firewallRules,
              target.id,
              target.version,
              { priority },
            );
          }
        },
        swap.map(({ rule: target, priority }) => ({
          op: "update" as const,
          entity: ENTITIES.firewallRules,
          id: target.id,
          data: { name: target.data.name, priority },
        })),
      );
      invalidate();
    });
  }

  return (
    <div className="mt-4">
      <SectionCard
        title={t("waf.zoneTabs.rules.title")}
        description={t("waf.zoneTabs.rules.description")}
        actions={
          <Button size="sm" onClick={startCreate}>
            {t("waf.zoneTabs.rules.addRule")}
          </Button>
        }
      >
        {rules.isLoading ? (
          <p className="text-sm text-muted-foreground">
            {t("waf.common.loading")}
          </p>
        ) : rules.error ? (
          <ApiErrorMessage error={rules.error} />
        ) : ordered.length === 0 ? (
          <EmptyState
            title={t("waf.zoneTabs.rules.noRulesYet")}
            description={t("waf.zoneTabs.rules.noRulesYetDescription")}
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-24">
                  {t("waf.zoneTabs.rules.colPriority")}
                </TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colName")}</TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colType")}</TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colAction")}</TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colEnabled")}</TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colMode")}</TableHead>
                <TableHead>{t("waf.zoneTabs.rules.colExpires")}</TableHead>
                <TableHead className="text-right">
                  {t("waf.zoneTabs.rules.colActions")}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {ordered.map((rule, index) => (
                <TableRow key={rule.id}>
                  <TableCell className="tabular-nums">
                    <div className="flex items-center gap-1">
                      {rule.data.priority}
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={busy || index === 0}
                        onClick={() => move(rule, -1)}
                        aria-label={t("waf.zoneTabs.rules.moveUp")}
                      >
                        ↑
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={busy || index === ordered.length - 1}
                        onClick={() => move(rule, 1)}
                        aria-label={t("waf.zoneTabs.rules.moveDown")}
                      >
                        ↓
                      </Button>
                    </div>
                  </TableCell>
                  <TableCell className="font-medium">
                    {rule.data.name}
                  </TableCell>
                  <TableCell>
                    <StatusBadge value={rule.data.ruleType} />
                  </TableCell>
                  <TableCell>
                    <StatusBadge value={rule.data.action} />
                  </TableCell>
                  <TableCell>
                    {rule.data.enabled
                      ? t("waf.common.yes")
                      : t("waf.common.no")}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {rule.data.mode === "logOnly" ? (
                      <Badge
                        variant="secondary"
                        title={
                          rule.data.logOnlySince
                            ? formatDateTime(
                                rule.data.logOnlySince,
                                i18n.language,
                              )
                            : undefined
                        }
                      >
                        {t("waf.zoneTabs.rules.mode.logOnly")}
                      </Badge>
                    ) : (
                      <Badge variant="outline">
                        {t("waf.zoneTabs.rules.mode.enforce")}
                      </Badge>
                    )}
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() =>
                        setMode(
                          rule,
                          rule.data.mode === "logOnly" ? "enforce" : "logOnly",
                        )
                      }
                    >
                      {rule.data.mode === "logOnly"
                        ? t("waf.zoneTabs.rules.toEnforce")
                        : t("waf.zoneTabs.rules.toLogOnly")}
                    </Button>
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                    {rule.data.expiresAt
                      ? Date.parse(rule.data.expiresAt) <= Date.now()
                        ? t("waf.zoneTabs.rules.expired")
                        : formatDateTime(rule.data.expiresAt, i18n.language)
                      : "—"}
                  </TableCell>
                  <TableCell className="text-right">
                    {zoneId ? (
                      <Button size="sm" variant="ghost" asChild>
                        <Link
                          to={`/zones/${zoneId}?tab=events&rule=${encodeURIComponent(rule.id)}`}
                        >
                          {t("waf.zoneTabs.rules.events")}
                        </Link>
                      </Button>
                    ) : null}
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => startEdit(rule)}
                    >
                      {t("waf.common.edit")}
                    </Button>
                    <ConfirmAction
                      title={t("waf.common.delete")}
                      description={t("waf.confirm.deleteBody")}
                      confirmLabel={t("waf.common.delete")}
                      destructive
                      onConfirm={() => remove(rule)}
                    >
                      <Button
                        size="sm"
                        variant="ghost"

                        disabled={busy}
                      >
                        {t("waf.common.delete")}
                      </Button>
                    </ConfirmAction>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </SectionCard>

      <FirewallRuleDialog
        open={open}
        onOpenChange={setOpen}
        editing={editing}
        draft={draft}
        setDraft={setDraft}
        builder={builder}
        setBuilder={setBuilder}
        conditionMode={conditionMode}
        conditionText={conditionText}
        setConditionText={setConditionText}
        autoFellBackToAdvanced={autoFellBackToAdvanced}
        expiry={expiry}
        setExpiry={setExpiry}
        busy={busy}
        updatePredicate={updatePredicate}
        addPredicate={addPredicate}
        removePredicate={removePredicate}
        switchToAdvanced={switchToAdvanced}
        switchToBuilder={switchToBuilder}
        save={save}
      />
      {proposal.dialog}
    </div>
  );
}
