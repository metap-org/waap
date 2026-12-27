/**
 * Single sign-on of one account (roadmap 133): the identity provider connections that belong to
 * the account. The account's admins run them here; the roles a connection gives are held inside
 * this account only, and a person with access beyond it is never taken over by it.
 */
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router-dom";
import { PageHeader } from "@metap/ui";
import { SsoConnectionsPanel, useRecord } from "@metap/platform-ui";
import { ENTITIES } from "../api/waf";
import { ACCOUNT_SCOPE } from "../accountScope";

export function AccountSsoPage() {
  const { t } = useTranslation();
  const { accountId = "" } = useParams<{ accountId: string }>();
  const { data: account } = useRecord<{ name?: string }>(
    ENTITIES.accounts,
    accountId,
  );
  const name = account?.data.name ?? accountId;
  return (
    <div>
      <div className="mb-2 text-sm">
        <Link className="text-muted-foreground hover:underline" to="/accounts">
          ← {t("waf.accounts.title")}
        </Link>
      </div>
      <PageHeader
        title={t("waf.accounts.ssoTitle", { name })}
        description={t("waf.accounts.ssoDescription")}
      />
      <SsoConnectionsPanel scope={{ type: ACCOUNT_SCOPE, id: accountId }} />
    </div>
  );
}
