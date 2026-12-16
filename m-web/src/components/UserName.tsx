/**
 * A metap user id shown as a person: "you" for the caller, else the member's email, else the raw id
 * (a since-removed member). The tenant's user list is fetched once and shared (useTenantUsers).
 */
import { useTranslation } from "react-i18next";
import { useCurrentUser, useTenantUsers } from "@metap/platform-ui";

export function UserName({ id }: { id?: string | null }) {
  const { t } = useTranslation();
  const me = useCurrentUser().data?.userId;
  const users = useTenantUsers();
  if (!id) {
    return (
      <span className="text-muted-foreground">
        {t("waf.common.unassigned")}
      </span>
    );
  }
  if (id === me) return <>{t("waf.common.you")}</>;
  return <>{users.find((u) => u.id === id)?.email ?? id}</>;
}
