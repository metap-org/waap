/**
 * Accounts inside the workspace (UC-02): a way to group zones by team, project or customer, and to
 * give a person a role only inside one group. Every workspace has a "Default" account (created with
 * its first zone), so a workspace that does not need this never has to look at it.
 *
 * Membership here is a role held inside the account (metap's scoped roles): the person sees and
 * edits the zones of this account and nothing else. Closing is refused while a zone of the account
 * is running; the server's answer names the zones.
 */
import { ConfirmAction } from "../components/ConfirmAction";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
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
  Select,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@metap/ui";
import {
  ApiErrorMessage,
  administersScope,
  useAsyncAction,
  useCurrentUser,
  useHasRole,
} from "@metap/platform-ui";
import { ACCOUNT_SCOPE } from "../accountScope";
import {
  ENTITIES,
  createRecord,
  transitionRecord,
  updateRecord,
  useApproverStatus,
  useInvalidateWaf,
  useRecords,
  type WafRecord,
} from "../api/waf";
import { ScopeMembersDialog } from "../components/ScopeMembersDialog";
import { StatusBadge } from "../components/primitives";

type AccountData = {
  name?: string;
  slug?: string;
  status?: string;
  /** Empty means off. */
  changeControl?: string;
  /** Set by the server while a four-eyes account has fewer than two people who may approve. */
  approversShortSince?: string | null;
};

const CHANGE_CONTROL = ["off", "review", "fourEyes"] as const;
type Account = WafRecord<AccountData>;

function isShort(account: Account) {
  return (
    account.data.changeControl === "fourEyes" &&
    !!account.data.approversShortSince &&
    (account.data.status ?? account.status) !== "closed"
  );
}

/** "Team B" -> "team-b": the slug is only an identifier; the name is what people read. */
export function slugify(name: string): string {
  return name
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40);
}

export function AccountsPage() {
  const { t } = useTranslation();
  const { data: me } = useCurrentUser();
  // Opening accounts is the operator's; an account's admin runs the rest.
  const operator = useHasRole("admin");
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [editing, setEditing] = useState<Account | "new" | null>(null);
  const [members, setMembers] = useState<Account | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const accounts = useRecords<AccountData>(ENTITIES.accounts, {}, 100);
  const short = (accounts.data ?? []).filter(isShort);
  const zones = useRecords<{ accountId?: string }>(ENTITIES.zones, {}, 100);
  const zoneCount = (id: string) =>
    (zones.data ?? []).filter((z) => z.data.accountId === id).length;

  async function close(account: Account) {
    setError(null);
    try {
      await run(async () => {
        await transitionRecord(
          ENTITIES.accounts,
          account.id,
          "close",
          account.version,
        );
        invalidate();
      });
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    }
  }

  return (
    <div>
      <PageHeader
        title={t("waf.accounts.title")}
        description={t("waf.accounts.description")}
        actions={
          operator ? (
            <Button onClick={() => setEditing("new")}>
              {t("waf.accounts.new")}
            </Button>
          ) : null
        }
      />
      {error ? (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error.message}</AlertDescription>
        </Alert>
      ) : null}
      {short.length > 0 ? (
        <Alert className="mb-4">
          <AlertDescription>
            {t("waf.accounts.approversShort", {
              names: short.map((a) => a.data.name).join(", "),
            })}
          </AlertDescription>
        </Alert>
      ) : null}
      {accounts.isLoading ? (
        <p className="text-sm text-muted-foreground">
          {t("waf.common.loading")}
        </p>
      ) : accounts.error ? (
        <ApiErrorMessage error={accounts.error} />
      ) : (accounts.data ?? []).length === 0 ? (
        <EmptyState
          title={t("waf.accounts.none")}
          description={t("waf.accounts.noneDescription")}
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("waf.accounts.colName")}</TableHead>
              <TableHead>{t("waf.accounts.colSlug")}</TableHead>
              <TableHead>{t("waf.accounts.colZones")}</TableHead>
              <TableHead>{t("waf.accounts.colChangeControl")}</TableHead>
              <TableHead>{t("waf.accounts.colStatus")}</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {(accounts.data ?? []).map((account) => {
              const open = (account.data.status ?? account.status) !== "closed";
              return (
                <TableRow key={account.id}>
                  <TableCell className="font-medium">
                    {account.data.name}
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    {account.data.slug}
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {zoneCount(account.id)}
                  </TableCell>
                  <TableCell className="text-sm">
                    {t(
                      `waf.accounts.changeControl.${account.data.changeControl || "off"}`,
                    )}
                    {isShort(account) ? (
                      <span className="block text-xs text-amber-600 dark:text-amber-500">
                        {t("waf.accounts.approversShortBadge")}
                      </span>
                    ) : null}
                  </TableCell>
                  <TableCell>
                    <StatusBadge
                      value={account.data.status ?? account.status}
                    />
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-right">
                    {administersScope(me, ACCOUNT_SCOPE, account.id) ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setMembers(account)}
                      >
                        {t("waf.accounts.members")}
                      </Button>
                    ) : null}
                    <Button size="sm" variant="ghost" asChild>
                      <Link
                        to={`/accounts/${encodeURIComponent(account.id)}/zone-groups`}
                      >
                        {t("waf.zoneGroups.title")}
                      </Link>
                    </Button>
                    {open ? (
                      <>
                        {administersScope(me, ACCOUNT_SCOPE, account.id) ? (
                          <Button size="sm" variant="ghost" asChild>
                            <Link
                              to={`/accounts/${encodeURIComponent(account.id)}/sso`}
                            >
                              {t("waf.accounts.sso")}
                            </Link>
                          </Button>
                        ) : null}
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setEditing(account)}
                        >
                          {t("waf.accounts.edit")}
                        </Button>
                        <ConfirmAction
                          title={t("waf.accounts.close")}
                          description={t("waf.confirm.closeAccountBody")}
                          confirmLabel={t("waf.accounts.close")}
                          destructive
                          onConfirm={() => void close(account)}
                        >
                          <Button size="sm" variant="outline" disabled={busy}>
                            {t("waf.accounts.close")}
                          </Button>
                        </ConfirmAction>
                      </>
                    ) : null}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      {editing ? (
        <EditDialog
          account={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
        />
      ) : null}
      {members ? (
        <ScopeMembersDialog
          scope={{ type: ACCOUNT_SCOPE, id: members.id }}
          name={members.data.name ?? ""}
          hint={t("waf.accounts.membersHint")}
          adminGrantable
          onClose={() => setMembers(null)}
        />
      ) : null}
    </div>
  );
}

function EditDialog({
  account,
  onClose,
}: {
  account: Account | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const invalidate = useInvalidateWaf();
  const { busy, run } = useAsyncAction();
  const [name, setName] = useState(account?.data.name ?? "");
  const [changeControl, setChangeControl] = useState(
    account?.data.changeControl || "off",
  );
  const approvers = useApproverStatus(account?.id);
  const [error, setError] = useState<Error | null>(null);

  async function save() {
    setError(null);
    try {
      await run(async () => {
        if (account) {
          await updateRecord(ENTITIES.accounts, account.id, account.version, {
            name: name.trim(),
            changeControl,
          });
        } else {
          await createRecord(ENTITIES.accounts, {
            name: name.trim(),
            slug: slugify(name),
            changeControl,
          });
        }
        invalidate();
        onClose();
      });
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {account ? t("waf.accounts.edit") : t("waf.accounts.new")}
          </DialogTitle>
        </DialogHeader>
        <div>
          <Label htmlFor="account-name">{t("waf.accounts.colName")}</Label>
          <Input
            id="account-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div>
          <Label htmlFor="account-change-control">
            {t("waf.accounts.colChangeControl")}
          </Label>
          <Select
            id="account-change-control"
            value={changeControl}
            onValueChange={(value) => setChangeControl(String(value))}
            options={CHANGE_CONTROL.map((mode) => ({
              value: mode,
              label: t(`waf.accounts.changeControl.${mode}`),
            }))}
          />
          <p className="mt-1 text-xs text-muted-foreground">
            {t(`waf.accounts.changeControlHint.${changeControl}`)}
          </p>
          {changeControl === "fourEyes" && approvers.data ? (
            <p
              className={
                approvers.data.approvers < 2
                  ? "mt-1 text-xs text-amber-600 dark:text-amber-500"
                  : "mt-1 text-xs text-muted-foreground"
              }
            >
              {t("waf.accounts.approversCount", {
                count: approvers.data.approvers,
              })}
            </p>
          ) : null}
        </div>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error.message}</AlertDescription>
          </Alert>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("shell.cancel")}
          </Button>
          <Button
            disabled={busy || !name.trim() || (!account && !slugify(name))}
            onClick={() => void save()}
          >
            {t("waf.accounts.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
