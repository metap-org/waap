/**
 * One zone's config versions (UC-47, UC-48; docs/delivery/management/07-phien-ban-cau-hinh.md):
 * each rule-set the control plane published to the edge, newest first, with what changed since the
 * one before, who changed it and whether every edge node runs it.
 *
 * A version does not store who changed what (D4): the zone's audit trail between the previous
 * version and this one says it. Nothing in that window means the change came from elsewhere: a
 * rule for every zone, or a temporary rule that expired.
 *
 * A rollback (UC-49) asks the server to bring the zone back to a version; it goes through the
 * account's change control, so it is either published at once or becomes a change request.
 */
import { Fragment, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
  Badge,
  Button,
  EmptyState,
  SectionCard,
  Select,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from "@metap/ui";
import {
  ApiErrorMessage,
  formatDateTime,
  useAsyncAction,
  useAuditFeed,
} from "@metap/platform-ui";
import {
  ENTITIES,
  rollbackConfigVersion,
  useInvalidateWaf,
  useRecord,
  useRecords,
  type ConfigVersion,
  type ConfigVersionData,
} from "../../api/waf";
import { UserName } from "../../components/UserName";
import { DiffLine } from "./ZoneVersionsTab";
import { diffSnapshots, inWindow, sourcesSnapshot } from "./versionDiff";

const KEY = "waf.zoneTabs.configVersions";

export function ZoneConfigVersions({ zoneId }: { zoneId: string }) {
  const { t, i18n } = useTranslation();
  const [open, setOpen] = useState<string | null>(null);
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const versions = useRecords<ConfigVersionData>(
    ENTITIES.configVersions,
    { zoneId },
    50,
    true,
    { sort: "-number" },
  );
  const rows = versions.data ?? [];
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();

  async function rollback(row: ConfigVersion) {
    await run(async () => {
      const { data } = await rollbackConfigVersion(row.id);
      invalidate();
      const number = data.restoredVersion;
      const message = !data.applied
        ? t(`${KEY}.toastChangeRequest`, { number })
        : data.operations === 0
          ? t(`${KEY}.toastAlreadyThere`, { number })
          : t(`${KEY}.toastRolledBack`, { number });
      const skipped = data.skipped?.length ?? 0;
      toast(
        skipped > 0
          ? `${message}. ${t(`${KEY}.toastSkipped`, { count: skipped })}`
          : message,
        { variant: "default" },
      );
    });
  }
  const options = rows.map((r) => ({
    value: r.id,
    label: `#${r.data.number}`,
  }));

  return (
    <SectionCard
      title={t(`${KEY}.title`)}
      description={t(`${KEY}.description`)}
    >
      {versions.isLoading ? (
        <p className="text-sm text-muted-foreground">
          {t("waf.common.loading")}
        </p>
      ) : versions.error ? (
        <ApiErrorMessage error={versions.error} />
      ) : rows.length === 0 ? (
        <EmptyState
          title={t(`${KEY}.empty`)}
          description={t(`${KEY}.emptyDescription`)}
        />
      ) : (
        <>
          {rows.length > 1 ? (
            <div className="mb-4 flex flex-wrap items-end gap-2 text-sm">
              <label className="grid gap-1 text-xs text-muted-foreground">
                {t(`${KEY}.compareFrom`)}
                <Select
                  value={from || "none"}
                  onValueChange={(v) => setFrom(v === "none" ? "" : v)}
                  options={[{ value: "none", label: "—" }, ...options]}
                />
              </label>
              <label className="grid gap-1 text-xs text-muted-foreground">
                {t(`${KEY}.compareTo`)}
                <Select
                  value={to || "none"}
                  onValueChange={(v) => setTo(v === "none" ? "" : v)}
                  options={[{ value: "none", label: "—" }, ...options]}
                />
              </label>
            </div>
          ) : null}
          {from && to && from !== to ? (
            <div className="mb-4 rounded-md border p-3">
              <SourcesDiff beforeId={from} afterId={to} />
            </div>
          ) : null}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t(`${KEY}.colNumber`)}</TableHead>
                <TableHead>{t(`${KEY}.colPublished`)}</TableHead>
                <TableHead>{t(`${KEY}.colWhy`)}</TableHead>
                <TableHead>{t(`${KEY}.colRollout`)}</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row, index) => {
                const previous = rows[index + 1];
                const expanded = open === row.id;
                return (
                  <Fragment key={row.id}>
                    <TableRow>
                      <TableCell className="font-mono">
                        #{row.data.number}
                        {index === 0 ? (
                          <Badge className="ml-2" variant="secondary">
                            {t(`${KEY}.current`)}
                          </Badge>
                        ) : null}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-muted-foreground">
                        {row.data.publishedAt
                          ? formatDateTime(row.data.publishedAt, i18n.language)
                          : "—"}
                      </TableCell>
                      <TableCell>
                        {row.data.restoredFrom ? (
                          t(`${KEY}.restoredFrom`, {
                            number: row.data.restoredFrom,
                          })
                        ) : (
                          <Changers
                            zoneId={zoneId}
                            after={previous?.data.publishedAt}
                            upTo={row.data.publishedAt}
                          />
                        )}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        <Rollout row={row} />
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setOpen(expanded ? null : row.id)}
                        >
                          {expanded ? t(`${KEY}.hide`) : t(`${KEY}.show`)}
                        </Button>
                        {index > 0 ? (
                          <AlertDialog>
                            <AlertDialogTrigger asChild>
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={busy}
                              >
                                {t(`${KEY}.rollback`)}
                              </Button>
                            </AlertDialogTrigger>
                            <AlertDialogContent>
                              <AlertDialogHeader>
                                <AlertDialogTitle>
                                  {t(`${KEY}.rollbackTitle`, {
                                    number: row.data.number,
                                  })}
                                </AlertDialogTitle>
                                <AlertDialogDescription>
                                  {t(`${KEY}.rollbackConfirm`, {
                                    number: row.data.number,
                                  })}
                                </AlertDialogDescription>
                                <AlertDialogDescription>
                                  {t(`${KEY}.rollbackChangeControl`)}
                                </AlertDialogDescription>
                              </AlertDialogHeader>
                              <AlertDialogFooter>
                                <AlertDialogCancel>
                                  {t("shell.cancel")}
                                </AlertDialogCancel>
                                <AlertDialogAction
                                  onClick={() => void rollback(row)}
                                >
                                  {t(`${KEY}.rollback`)}
                                </AlertDialogAction>
                              </AlertDialogFooter>
                            </AlertDialogContent>
                          </AlertDialog>
                        ) : null}
                      </TableCell>
                    </TableRow>
                    {expanded ? (
                      <TableRow>
                        <TableCell colSpan={5}>
                          {previous ? (
                            <SourcesDiff
                              beforeId={previous.id}
                              afterId={row.id}
                            />
                          ) : (
                            <p className="text-sm text-muted-foreground">
                              {t(`${KEY}.first`)}
                            </p>
                          )}
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </Fragment>
                );
              })}
            </TableBody>
          </Table>
        </>
      )}
    </SectionCard>
  );
}

/** Whether every edge node runs a version (written by the control plane, UC-47). */
function Rollout({ row }: { row: ConfigVersion }) {
  const { t, i18n } = useTranslation();
  if (!row.data.rolledOutAt) return <>{t(`${KEY}.notReported`)}</>;
  return (
    <>
      {t(`${KEY}.rolledOut`, {
        count: row.data.nodes ?? 0,
        time: formatDateTime(row.data.rolledOutAt, i18n.language),
      })}
    </>
  );
}

/** Who changed the zone in a version's window, read from the zone's audit trail (D4). */
function Changers({
  zoneId,
  after,
  upTo,
}: {
  zoneId: string;
  after?: string;
  upTo?: string;
}) {
  const { t } = useTranslation();
  const feed = useAuditFeed(
    ENTITIES.zones,
    zoneId,
    { includeChildren: true },
    true,
    100,
  );
  const entries = useMemo(
    () => (feed.data?.pages ?? []).flatMap((p) => p.data),
    [feed.data],
  );
  if (feed.isLoading) return <span className="text-muted-foreground">…</span>;
  const inside = entries.filter((e) => inWindow(e.occurredAt, after, upTo));
  const actors = [
    ...new Set(inside.map((e) => e.actorUserId).filter(Boolean)),
  ] as string[];
  // The feed is newest first: while its oldest entry is still inside the window, older pages may
  // hold more of it.
  const oldest = entries[entries.length - 1];
  const more =
    feed.hasNextPage && oldest && inWindow(oldest.occurredAt, after, upTo);
  if (actors.length === 0 && !more) {
    return (
      <span className="text-muted-foreground">{t(`${KEY}.automatic`)}</span>
    );
  }
  return (
    <span>
      {actors.map((id, i) => (
        <Fragment key={id}>
          {i > 0 ? ", " : null}
          <UserName id={id} />
        </Fragment>
      ))}
      {actors.length > 0 ? (
        <span className="ml-1 text-xs text-muted-foreground">
          {t(`${KEY}.changes`, { count: inside.length })}
        </span>
      ) : null}
      {more ? (
        <Button
          size="sm"
          variant="ghost"
          onClick={() => void feed.fetchNextPage()}
          disabled={feed.isFetchingNextPage}
        >
          {t(`${KEY}.loadMore`)}
        </Button>
      ) : null}
    </span>
  );
}

/** What differs between two versions' sources. Fetched only when asked: each holds every record
 *  of the zone. */
function SourcesDiff({
  beforeId,
  afterId,
}: {
  beforeId: string;
  afterId: string;
}) {
  const { t } = useTranslation();
  const before = useRecord<ConfigVersionData>(
    ENTITIES.configVersions,
    beforeId,
  );
  const after = useRecord<ConfigVersionData>(ENTITIES.configVersions, afterId);
  if (before.error || after.error) {
    return <ApiErrorMessage error={before.error ?? after.error} />;
  }
  if (!before.data || !after.data) {
    return (
      <p className="text-sm text-muted-foreground">{t("waf.common.loading")}</p>
    );
  }
  const diff = diffSnapshots(
    sourcesSnapshot(before.data.data.sources),
    sourcesSnapshot(after.data.data.sources),
  );
  if (diff.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">{t(`${KEY}.noDiff`)}</p>
    );
  }
  return (
    <ul className="space-y-1 text-sm">
      {diff.map((entry) => (
        <DiffLine
          key={`${entry.kind}-${entry.entity}-${entry.id}`}
          entry={entry}
          entityLabel={(entity) => t(`${KEY}.source.${entity}`)}
        />
      ))}
    </ul>
  );
}
