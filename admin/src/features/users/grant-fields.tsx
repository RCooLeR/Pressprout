import {FormTableRow} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useSiteLocales} from "../../hooks/use-site-locales";
import {SiteLanguageSelect} from "../../site-language-select";
import type {CustomRole, Grant} from "./api";
import {builtInRoles} from "./roles-model";
import type {GrantProblem} from "./roles-model";
import {useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

// Role and language rows of a grant, shared by Add user and Edit user. Administrators always hold
// the whole site, so their language field is disabled.
export function GrantFields({grant, onChange, roles, disabled, problem}: {
  grant: Grant; onChange: (grant: Grant) => void; roles: readonly CustomRole[]; disabled: boolean; problem: GrantProblem;
}) {
  const t = useMessages(usersMessages);
  const siteLocales = useSiteLocales();
  const roleLabel = useRoleLabel(roles);
  const choices = [...builtInRoles, ...roles.map(role => role.id)];
  if (grant.role && !choices.includes(grant.role)) choices.push(grant.role);
  const siteWide = grant.role === "admin";
  return <>
    <FormTableRow label={t("Role")} description={siteWide ? t("Administrators manage the whole site, in every language.") : undefined}>
      {control => <select {...control} className="form-select ps-users-role" value={grant.role} disabled={disabled}
        onChange={event => onChange({...grant, role: event.target.value})}>
        {choices.map(role => <option key={role} value={role}>{roleLabel(role)}</option>)}
      </select>}
    </FormTableRow>
    <FormTableRow label={grant.role === "translator" ? t("Language (required)") : t("Language")}
      description={siteLocales.length ? undefined : t("A language code such as uk or en. Leave it empty for every language.")}
      error={problem === "locale-required" ? t("Enter a language for the translator.") : undefined}>
      {control => <SiteLanguageSelect id={control.id} describedBy={control["aria-describedby"]} className={siteLocales.length ? "form-select ps-users-short" : "form-control ps-users-short"}
        anyLabel={t("All languages")} required={grant.role === "translator"} disabled={disabled || siteWide}
        value={siteWide ? "" : grant.locale ?? ""} onChange={tag => onChange({...grant, locale: tag})}/>}
    </FormTableRow>
  </>;
}
