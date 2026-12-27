/**
 * Who holds a role inside one scope (an account, a zone group, a single zone), with grant and
 * revoke. Only a workspace admin may give roles, so callers show it to them alone; the server
 * checks again.
 */
import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  Alert,
  AlertDescription,
  Button,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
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
};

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
  const [userId, setUserId] = useState("");
  const [role, setRole] = useState("");
  const [error, setError] = useState<Error | null>(null);
  const key = ["scope-members", scope.type, scope.id];
  const members = useQuery({
    queryKey: key,
    queryFn: () =>
      apiFetch<{ members: ScopeMember[] }>(
        `/admin/scope-members?scopeType=${scope.type}&scopeId=${encodeURIComponent(scope.id)}`,
      ),
  });
  const users = useQuery({
    queryKey: ["scope-members", "users"],
    queryFn: () =>
      apiFetch<{ users: { id: string; email: string; status: string }[] }>(
        "/admin/users?limit=100",
      ),
  });
  const roles = useQuery({
    queryKey: ["scope-members", "roles"],
    queryFn: () =>
      apiFetch<{ roles: { name: string; builtin: boolean }[] }>("/admin/roles"),
  });
  // `admin` held in an account runs that account only (and its single sign-on). The other built-in
  // role, `platform_admin`, means nothing inside a scope.
  const grantable = (roles.data?.roles ?? []).filter(
    (r) => !r.builtin || (adminGrantable && r.name === "admin"),
  );

  async function change(action: () => Promise<unknown>) {
    setError(null);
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
                        `/admin/users/${encodeURIComponent(m.userId)}/roles/${encodeURIComponent(m.role)}?scopeType=${scope.type}&scopeId=${encodeURIComponent(scope.id)}`,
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
            <Label htmlFor="member-user">{t("waf.accounts.person")}</Label>
            <Select
              id="member-user"
              value={userId}
              onValueChange={(v) => setUserId(String(v))}
              options={(users.data?.users ?? [])
                .filter((u) => u.status === "active")
                .map((u) => ({ value: u.id, label: u.email }))}
            />
          </div>
          <div>
            <Label htmlFor="member-role">{t("waf.accounts.role")}</Label>
            <Select
              id="member-role"
              value={role}
              onValueChange={(v) => setRole(String(v))}
              options={grantable.map((r) => ({ value: r.name, label: r.name }))}
            />
          </div>
          <Button
            disabled={busy || !userId || !role}
            onClick={() =>
              void change(() =>
                apiFetch(`/admin/users/${encodeURIComponent(userId)}/roles`, {
                  method: "POST",
                  body: JSON.stringify({
                    role,
                    scopeType: scope.type,
                    scopeId: scope.id,
                  }),
                }),
              )
            }
          >
            {t("waf.accounts.grant")}
          </Button>
        </div>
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
