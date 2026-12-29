/**
 * Who holds a role inside one scope (an account, a zone group, a single zone), with grant and
 * revoke. For the operator and the admins of the account the scope is in; the server checks again.
 * People are added by address: an account's admin cannot list everyone in the workspace.
 */
import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
} from "@metap/ui";
import { ApiErrorMessage, apiFetch, useAsyncAction } from "@metap/platform-ui";
import { ConfirmAction } from "./ConfirmAction";

type ScopeMember = {
  userId: string;
  email: string;
  displayName: string;
  role: string;
  status: string;
};

type Added = { member: ScopeMember; emailSent: boolean; acceptUrl: string };

export function ScopeMembersDialog({
  scope,
  name,
  hint,
  adminGrantable = false,
  onClose,
}: {
  scope: { type: string; id: string };
  /** What the scope is called, for the title. */
  name: string;
  hint: string;
  /** Whether `admin` means something in this scope: it does in an account, not on a zone or a
   *  group of zones (ADR-0059). */
  adminGrantable?: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const { busy, run } = useAsyncAction();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("");
  const [error, setError] = useState<Error | null>(null);
  const [added, setAdded] = useState<Added | null>(null);
  const key = ["scope-members", scope.type, scope.id];
  const members = useQuery({
    queryKey: key,
    queryFn: () =>
      apiFetch<{ members: ScopeMember[]; grantableRoles: string[] }>(
        `/admin/scope-members?scopeType=${scope.type}&scopeId=${encodeURIComponent(scope.id)}`,
      ),
  });
  // `admin` held in an account runs that account only (its people and single sign-on included).
  const grantable = (members.data?.grantableRoles ?? []).filter(
    (name) => adminGrantable || name !== "admin",
  );

  async function change(action: () => Promise<unknown>) {
    setError(null);
    setAdded(null);
    try {
      await run(async () => {
        await action();
        await queryClient.invalidateQueries({ queryKey: key });
      });
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("waf.accounts.membersOf", { name })}</DialogTitle>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">{hint}</p>
        {members.error ? <ApiErrorMessage error={members.error} /> : null}
        {(members.data?.members ?? []).length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t("waf.members.none")}
          </p>
        ) : (
          <ul className="divide-y text-sm">
            {(members.data?.members ?? []).map((m) => (
              <li
                key={`${m.userId}-${m.role}`}
                className="flex items-center justify-between py-2"
              >
                <span>
                  {m.email}{" "}
                  <span className="text-muted-foreground">· {m.role}</span>
                  {m.status === "invited" ? (
                    <Badge variant="outline" className="ml-2">
                      {t("waf.members.invited")}
                    </Badge>
                  ) : null}
                </span>
                <ConfirmAction
                  title={t("waf.accounts.revoke")}
                  description={t("waf.confirm.revokeBody", {
                    email: m.email,
                    role: m.role,
                  })}
                  confirmLabel={t("waf.accounts.revoke")}
                  destructive
                  onConfirm={() =>
                    void change(() =>
                      apiFetch(
                        `/admin/scope-members/${encodeURIComponent(m.userId)}/${encodeURIComponent(m.role)}?scopeType=${scope.type}&scopeId=${encodeURIComponent(scope.id)}`,
                        { method: "DELETE" },
                      ),
                    )
                  }
                >
                  <Button size="sm" variant="ghost" disabled={busy}>
                    {t("waf.accounts.revoke")}
                  </Button>
                </ConfirmAction>
              </li>
            ))}
          </ul>
        )}
        <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
          <div>
            <Label htmlFor="member-email">{t("waf.members.email")}</Label>
            <Input
              id="member-email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="member-role">{t("waf.accounts.role")}</Label>
            <Select
              id="member-role"
              value={role}
              onValueChange={(v) => setRole(String(v))}
              options={grantable.map((name) => ({ value: name, label: name }))}
            />
          </div>
          <Button
            disabled={busy || !email.trim() || !role}
            onClick={() =>
              void change(async () => {
                setAdded(
                  await apiFetch<Added>("/admin/scope-members", {
                    method: "POST",
                    body: JSON.stringify({
                      email: email.trim(),
                      role,
                      scopeType: scope.type,
                      scopeId: scope.id,
                    }),
                  }),
                );
                setEmail("");
              })
            }
          >
            {t("waf.accounts.grant")}
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">
          {t("waf.members.emailHint")}
        </p>
        {added?.member.status === "invited" ? (
          <Alert>
            <AlertDescription>
              {added.emailSent
                ? t("waf.members.invitationSent", { email: added.member.email })
                : added.acceptUrl
                  ? t("waf.members.invitationLink", {
                      email: added.member.email,
                    })
                  : t("waf.members.invitationNotSent", {
                      email: added.member.email,
                    })}
              {added.acceptUrl ? (
                <span className="mt-1 block break-all font-mono text-xs">
                  {new URL(added.acceptUrl, window.location.origin).href}
                </span>
              ) : null}
            </AlertDescription>
          </Alert>
        ) : null}
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error.message}</AlertDescription>
          </Alert>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("waf.accounts.done")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
