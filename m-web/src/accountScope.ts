import type { RoleScope } from "@metap/platform-ui";
import { ENTITIES } from "./api/waf";

/** The scope type of `waf.accounts` (`model.ScopeAccount`): roles and SSO connections can be
 *  held inside one account. */
export const ACCOUNT_SCOPE = "account";

/** The scope types of a zone group and of one zone (`model.ScopeZoneGroup`, `model.ScopeZone`). */
export const ZONE_GROUP_SCOPE = "zone_group";
export const ZONE_SCOPE = "zone";

/** An account as a scope for the workspace admin screens (single sign-on connections). */
export function accountScope(t: (key: string) => string): RoleScope {
  return {
    type: ACCOUNT_SCOPE,
    entity: ENTITIES.accounts,
    displayField: "name",
    title: t("waf.accounts.scopeTitle"),
    label: t("waf.accounts.scopeLabel"),
  };
}
