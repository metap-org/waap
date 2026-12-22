/**
 * Staged enforcement of one zone (UC-29, ADR-0053). While the zone monitors, or a rule is log only,
 * the edge only records what the rule would do. The report says, for each held-back rule, what it
 * would have blocked in the last 7 days and whether it looks like it would block real visitors; the
 * person picks the rules that block and turns blocking on as one change (a change request when the
 * account has change control). DDoS policies and IP lists act in every mode, so they are not here.
 *
 * Seven days of data is a warning, never a gate (OQ-4, OQ-17): blocking can always be turned on.
 */
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Checkbox,
  SectionCard,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from "@metap/ui";
import { ApiErrorMessage, useAsyncAction } from "@metap/platform-ui";
import {
  enableEnforcement,
  useEnforcementReadiness,
  useInvalidateWaf,
  type RuleReadiness,
  type Zone,
} from "../api/waf";
import { ConfirmAction } from "./ConfirmAction";
import { StatusBadge } from "./primitives";

const KEY = "waf.zoneTabs.overview.enforcement";

/** Whole days since an ISO time, or null. */
function daysSince(at?: string | null): number | null {
  if (!at) return null;
  const ms = Date.now() - Date.parse(at);
  return Number.isNaN(ms) ? null : Math.floor(ms / 86_400_000);
}

/** The rules suggested for the first step: those that block now or would, minus the suspect. */
function suggested(rules: RuleReadiness[]): Set<string> {
  return new Set(
    rules.filter((r) => r.mode === "enforce" && !r.suspect).map((r) => r.id),
  );
}

export function ZoneEnforcement({ zone }: { zone: Zone }) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [open, setOpen] = useState(false);
  const report = useEnforcementReadiness(zone.id, open);
  const [chosen, setChosen] = useState<Set<string> | null>(null);
  const rules = useMemo(() => report.data?.rules ?? [], [report.data]);

  // A fresh report resets the choice to the suggestion.
  useEffect(() => {
    if (report.data) setChosen(suggested(report.data.rules));
  }, [report.data]);

  const monitoring = zone.data.protectionMode !== "enforce";
  const monitorDays = daysSince(zone.data.monitorSince);
  const picked = chosen ?? new Set<string>();

  function toggle(id: string, on: boolean) {
    const next = new Set(picked);
    if (on) next.add(id);
    else next.delete(id);
    setChosen(next);
  }

  async function enable() {
    try {
      await run(async () => {
        const { data } = await enableEnforcement(zone.id, [...picked]);
        invalidate();
        toast(
          !data.applied
            ? t(`${KEY}.toastChangeRequest`)
            : data.operations === 0
              ? t(`${KEY}.toastNothing`)
              : t(`${KEY}.toastEnabled`),
          { variant: "default" },
        );
      });
    } catch (e) {
      toast(e instanceof Error ? e.message : String(e), {
        variant: "destructive",
      });
    }
  }

  return (
    <SectionCard
      title={t(`${KEY}.title`)}
      description={t(`${KEY}.description`)}
      actions={
        <Button size="sm" variant="outline" onClick={() => setOpen(!open)}>
          {t(open ? `${KEY}.hideReport` : `${KEY}.showReport`)}
        </Button>
      }
    >
      <div className="grid gap-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={monitoring ? "outline" : "default"}>
            {t(`${KEY}.mode.${monitoring ? "monitor" : "enforce"}`)}
          </Badge>
          {monitoring && monitorDays !== null ? (
            <span className="text-muted-foreground">
              {t(`${KEY}.monitorDays`, { count: monitorDays })}
            </span>
          ) : null}
          <span className="text-muted-foreground">{t(`${KEY}.alwaysOn`)}</span>
        </div>

        {!open ? null : report.isLoading ? (
          <p className="text-muted-foreground">{t("waf.common.loading")}</p>
        ) : report.error ? (
          <ApiErrorMessage error={report.error} />
        ) : report.data ? (
          <>
            <p className="text-muted-foreground">
              {report.data.requests === undefined
                ? t(`${KEY}.requestsUnknown`)
                : t(`${KEY}.requests`, {
                    count: report.data.requests,
                    days: report.data.windowDays,
                    min: report.data.minRequests,
                  })}
            </p>
            {!report.data.enoughData ? (
              <Alert>
                <AlertDescription>
                  {t(`${KEY}.notEnoughData`, {
                    days: report.data.windowDays,
                    min: report.data.minRequests,
                  })}
                </AlertDescription>
              </Alert>
            ) : null}
            {report.data.requestDataHidden ? (
              <p className="text-xs text-muted-foreground">
                {t(`${KEY}.requestDataHidden`)}
              </p>
            ) : null}
            {report.data.reportsHidden ? (
              <p className="text-xs text-muted-foreground">
                {t(`${KEY}.reportsHidden`)}
              </p>
            ) : null}
            {rules.length === 0 ? (
              <p className="text-muted-foreground">{t(`${KEY}.noRules`)}</p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-10">
                      <span className="sr-only">{t(`${KEY}.colBlock`)}</span>
                    </TableHead>
                    <TableHead>{t(`${KEY}.colRule`)}</TableHead>
                    <TableHead>{t(`${KEY}.colMode`)}</TableHead>
                    <TableHead className="text-right">
                      {t(`${KEY}.colWouldAct`, {
                        days: report.data.windowDays,
                      })}
                    </TableHead>
                    <TableHead className="text-right">
                      {t(`${KEY}.colAddresses`)}
                    </TableHead>
                    <TableHead>{t(`${KEY}.colTopPath`)}</TableHead>
                    <TableHead className="text-right">
                      {t(`${KEY}.colReports`)}
                    </TableHead>
                    <TableHead>{t(`${KEY}.colSignals`)}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rules.map((r) => (
                    <TableRow key={r.id}>
                      <TableCell>
                        <Checkbox
                          checked={picked.has(r.id)}
                          onCheckedChange={(on) => toggle(r.id, on)}
                          aria-label={t(`${KEY}.colBlock`)}
                        />
                      </TableCell>
                      <TableCell>
                        <div className="font-medium">{r.name}</div>
                        <div className="flex items-center gap-1 text-xs text-muted-foreground">
                          <StatusBadge value={r.action} />
                          {!r.enabled ? t(`${KEY}.disabled`) : null}
                        </div>
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <Badge
                          variant={
                            r.mode === "logOnly" ? "secondary" : "default"
                          }
                        >
                          {t(`${KEY}.ruleMode.${r.mode}`)}
                        </Badge>
                        {r.heldBack ? (
                          <div className="text-xs text-muted-foreground">
                            {r.heldBackDays === undefined
                              ? t(`${KEY}.heldBackUnknown`)
                              : t(`${KEY}.heldBackDays`, {
                                  count: r.heldBackDays,
                                })}
                          </div>
                        ) : null}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {r.heldBack ? r.wouldAct : "—"}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {r.addresses === undefined
                          ? "—"
                          : `${r.addresses}${r.addressesCapped ? "+" : ""}`}
                      </TableCell>
                      <TableCell className="max-w-48 truncate">
                        {r.topPath ? (
                          <>
                            <code>{r.topPath}</code>{" "}
                            <span className="text-xs text-muted-foreground">
                              {Math.round((r.topPathShare ?? 0) * 100)}%
                            </span>
                          </>
                        ) : (
                          "—"
                        )}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {r.openReports > 0 ? (
                          <Link to="/false-positives" className="underline">
                            {r.openReports}
                          </Link>
                        ) : (
                          r.openReports
                        )}
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap gap-1">
                          {r.reasons.map((reason) => (
                            <Badge key={reason} variant="destructive">
                              {t(`${KEY}.reason.${reason}`)}
                            </Badge>
                          ))}
                          {r.heldBack && !r.enoughData ? (
                            <Badge variant="outline">
                              {t(`${KEY}.fewDays`)}
                            </Badge>
                          ) : null}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            <div className="flex flex-wrap items-center gap-2">
              <ConfirmAction
                title={t(`${KEY}.confirmTitle`)}
                description={t(`${KEY}.confirmBody`, {
                  chosen: picked.size,
                  total: rules.length,
                })}
                confirmLabel={t(`${KEY}.enable`)}
                onConfirm={enable}
              >
                <Button size="sm" disabled={busy}>
                  {t(monitoring ? `${KEY}.enable` : `${KEY}.apply`, {
                    count: picked.size,
                  })}
                </Button>
              </ConfirmAction>
              <span className="text-xs text-muted-foreground">
                {t(`${KEY}.enableHint`)}
              </span>
            </div>
          </>
        ) : null}
      </div>
    </SectionCard>
  );
}
