/**
 * The zone groups of one account (UC-34, ADR-0059): the zones one team looks after. The account's
 * admins make and edit groups; a workspace admin gives people roles on them. Zones are put in and
 * taken out on the zone itself.
 */
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router-dom";
import {
  Alert,
  AlertDescription,
  Button,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Input,
  Label,
  PageHeader,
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
  administersScope,
  useAsyncAction,
  useCurrentUser,
  useHasRole,
} from "@metap/platform-ui";
import {
  ENTITIES,
  createRecord,
  deleteRecord,
  updateRecord,
  useAggregate,
  useInvalidateWaf,
  useRecord,
  useZoneGroups,
  type ZoneGroup,
} from "../api/waf";
import { ACCOUNT_SCOPE, ZONE_GROUP_SCOPE } from "../accountScope";
import { ConfirmAction } from "../components/ConfirmAction";
import { ScopeMembersDialog } from "../components/ScopeMembersDialog";

const KEY = "waf.zoneGroups";

function message(e: unknown) {
  return e instanceof Error ? e.message : String(e);
}

export function ZoneGroupsPage() {
  const { t } = useTranslation();
  const { accountId = "" } = useParams<{ accountId: string }>();
  const { data: me } = useCurrentUser();
  const operator = useHasRole("admin");
  const mayManage = administersScope(me, ACCOUNT_SCOPE, accountId);
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [editing, setEditing] = useState<ZoneGroup | "new" | null>(null);
  const [members, setMembers] = useState<ZoneGroup | null>(null);
  const account = useRecord<{ name?: string; status?: string }>(
    ENTITIES.accounts,
    accountId,
  );
  const groups = useZoneGroups(accountId, !!accountId);

  // A removed zone keeps its group so it can be restored, but is not one of the group's zones.
  const perGroup = { groupBy: "zoneGroupId", limit: 200 };
  const all = useAggregate(ENTITIES.zones, {
    ...perGroup,
    filters: { accountId },
  });
  const removed = useAggregate(ENTITIES.zones, {
    ...perGroup,
    filters: { accountId, status: "removed" },
  });
  const counted = (rows: typeof all.data, id: string) =>
    rows?.find((row) => row.group === id)?.count ?? 0;

  async function remove(group: ZoneGroup) {
    try {
      await run(async () => {
        await deleteRecord(ENTITIES.zoneGroups, group.id, group.version);
        invalidate();
      });
    } catch (e) {
      toast(message(e), { variant: "destructive" });
    }
  }

  return (
    <div>
      <div className="mb-2 text-sm">
        <Link className="text-muted-foreground hover:underline" to="/accounts">
          ← {t("waf.accounts.title")}
        </Link>
      </div>
      <PageHeader
        title={t(`${KEY}.titleOf`, { name: account.data?.data.name ?? "" })}
        description={t(`${KEY}.description`)}
        actions={
          mayManage ? (
            <Button onClick={() => setEditing("new")}>{t(`${KEY}.new`)}</Button>
          ) : null
        }
      />
      {groups.isLoading ? (
        <p className="text-sm text-muted-foreground">
          {t("waf.common.loading")}
        </p>
      ) : groups.error ? (
        <ApiErrorMessage error={groups.error} />
      ) : (groups.data ?? []).length === 0 ? (
        <EmptyState
          title={t(`${KEY}.empty`)}
          description={t(`${KEY}.emptyDescription`)}
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t(`${KEY}.colName`)}</TableHead>
              <TableHead>{t(`${KEY}.colDescription`)}</TableHead>
              <TableHead>{t(`${KEY}.colZones`)}</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {(groups.data ?? []).map((group) => (
              <TableRow key={group.id}>
                <TableCell className="font-medium">{group.data.name}</TableCell>
                <TableCell className="text-sm text-muted-foreground">
                  {group.data.description}
                </TableCell>
                <TableCell className="tabular-nums">
                  {all.data && removed.data
                    ? counted(all.data, group.id) -
                      counted(removed.data, group.id)
                    : "—"}
                </TableCell>
                <TableCell className="whitespace-nowrap text-right">
                  {operator ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => setMembers(group)}
                    >
                      {t("waf.accounts.members")}
                    </Button>
                  ) : null}
                  {mayManage ? (
                    <>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setEditing(group)}
                      >
                        {t("waf.accounts.edit")}
                      </Button>
                      <ConfirmAction
                        title={t(`${KEY}.deleteTitle`, {
                          name: group.data.name,
                        })}
                        description={t(`${KEY}.deleteBody`)}
                        confirmLabel={t(`${KEY}.delete`)}
                        destructive
                        onConfirm={() => void remove(group)}
                      >
                        <Button size="sm" variant="outline" disabled={busy}>
                          {t(`${KEY}.delete`)}
                        </Button>
                      </ConfirmAction>
                    </>
                  ) : null}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {editing ? (
        <EditGroupDialog
          accountId={accountId}
          group={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
        />
      ) : null}
      {members ? (
        <ScopeMembersDialog
          scope={{ type: ZONE_GROUP_SCOPE, id: members.id }}
          name={members.data.name ?? ""}
          hint={t(`${KEY}.membersHint`)}
          onClose={() => setMembers(null)}
        />
      ) : null}
    </div>
  );
}

function EditGroupDialog({
  accountId,
  group,
  onClose,
}: {
  accountId: string;
  group: ZoneGroup | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [name, setName] = useState(group?.data.name ?? "");
  const [description, setDescription] = useState(group?.data.description ?? "");
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    const data = { name: name.trim(), description: description.trim() };
    try {
      await run(async () => {
        if (group) {
          await updateRecord(
            ENTITIES.zoneGroups,
            group.id,
            group.version,
            data,
          );
        } else {
          await createRecord(ENTITIES.zoneGroups, { ...data, accountId });
        }
        invalidate();
        onClose();
      });
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t(group ? `${KEY}.edit` : `${KEY}.new`)}</DialogTitle>
        </DialogHeader>
        <div>
          <Label htmlFor="zone-group-name">{t(`${KEY}.colName`)}</Label>
          <Input
            id="zone-group-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div>
          <Label htmlFor="zone-group-description">
            {t(`${KEY}.colDescription`)}
          </Label>
          <Input
            id="zone-group-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("shell.cancel")}
          </Button>
          <Button disabled={busy || !name.trim()} onClick={() => void save()}>
            {t("waf.accounts.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
