import {useEffect, useState} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import type {ContentType, GardenSummary, SiteUserGrant} from "../../api";
import {useMessages} from "../../desk-language";
import {useSiteLocales} from "../../hooks/use-site-locales";
import {SiteLanguageSelect} from "../../site-language-select";
import type {CustomRole, Grant} from "./api";
import {
  builtInRoles,
  defaultSiteGrant,
  endDateToSiteMidnightUTC,
  MAX_USER_GRANTS,
  utcEndsAtToDateInput,
} from "./roles-model";
import type {GrantProblem, SiteGrantProblem} from "./roles-model";
import {useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

// Role and language rows of a grant, shared by legacy single-grant callers. Administrators always hold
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

function toggleItem(list: readonly string[] | undefined, value: string, checked: boolean): string[] {
  const next = new Set(list ?? []);
  if (checked) next.add(value);
  else next.delete(value);
  return [...next];
}

// Multi-grant editor shared by Edit user, Add user, and Garden users. Supports 0 to 20 grants per account,
// each with role, gardens, languages, content types, and an optional end date in the site timezone.
export function MultiGrantEditor({grants, onChange, roles, gardens, types, timeZone, disabled, problems, allowedBuiltInRoles, defaultGardenID}: {
  grants: readonly SiteUserGrant[];
  onChange: (grants: SiteUserGrant[]) => void;
  roles: readonly CustomRole[];
  gardens: readonly GardenSummary[];
  types: readonly ContentType[];
  timeZone?: string;
  disabled: boolean;
  problems: readonly SiteGrantProblem[];
  /** When set (e.g. Garden users screen), limits built-in role choices to those assignable in this garden. */
  allowedBuiltInRoles?: readonly string[];
  /** When set (e.g. Garden users screen), forces grants to stay within the provided gardens list and defaults new grants to this garden. */
  defaultGardenID?: string;
}) {
  const t = useMessages(usersMessages);
  const siteLocales = useSiteLocales();
  const roleLabel = useRoleLabel(roles);
  const builtInChoices = allowedBuiltInRoles ? [...allowedBuiltInRoles] : [...builtInRoles];
  const baseChoices = [...builtInChoices, ...roles.map(role => role.id)];
  const gardenOnly = Boolean(defaultGardenID);

  const updateRow = (index: number, next: SiteUserGrant) => {
    const copy = grants.map((g, i) => i === index ? next : g);
    onChange(copy);
  };
  const removeRow = (index: number) => {
    onChange(grants.filter((_, i) => i !== index));
  };
  const addRow = () => {
    if (grants.length >= MAX_USER_GRANTS) return;
    const firstRole = baseChoices.includes("editor") ? "editor" : (baseChoices[0] ?? "viewer");
    const next = defaultSiteGrant(firstRole);
    if (defaultGardenID) {
      next.all_gardens = false;
      next.gardens = [defaultGardenID];
    }
    onChange([...grants, next]);
  };

  return <div className="ps-users-grants">
    {grants.length === 0 && <Notice tone="info" inline>
      <p>{t("This account has no grants. They can still sign in to manage their profile, but cannot access site content or settings.")}</p>
    </Notice>}
    {grants.map((grant, index) => {
      const choices = [...baseChoices];
      if (grant.role && !choices.includes(grant.role)) choices.push(grant.role);
      const isAdmin = grant.role === "admin";
      const isGardenAdmin = grant.role === "garden_admin";
      const isTranslator = grant.role === "translator";
      const rowProblem = problems[index] ?? "";
      const showGardens = isGardenAdmin || gardens.length > 1 || !grant.all_gardens;
      const dateValue = utcEndsAtToDateInput(grant.ends_at, timeZone);

      const gardenSummary = isAdmin || grant.all_gardens
        ? t("All gardens")
        : (grant.gardens ?? []).map(gid => gardens.find(g => g.garden_id === gid)?.name ?? gid).join(", ") || t("Selected gardens");
      const localeSummary = isAdmin || grant.all_locales
        ? t("All languages")
        : (grant.locales ?? []).join(", ") || t("Selected languages");
      const typeSummary = isAdmin || grant.all_types
        ? t("All content types")
        : (grant.types ?? []).map(tid => types.find(tp => tp.type_id === tid)?.label ?? tid).join(", ") || t("Selected content types");
      const summaryParts = [roleLabel(grant.role), gardenSummary, localeSummary, typeSummary];
      if (!isAdmin && dateValue) summaryParts.push(t("Through {date}", {date: dateValue}));

      return <fieldset key={index} className="ps-panel ps-users-grant-card" style={{marginBottom: "1rem", padding: "1rem"}}>
        <legend style={{display: "flex", alignItems: "center", justifyContent: "space-between", width: "100%", fontWeight: 600, marginBottom: "0.5rem"}}>
          <span>{t("Grant {index}", {index: String(index + 1)})}</span>
          <button type="button" className="rc-button" disabled={disabled} onClick={() => removeRow(index)}>
            {t("Remove grant")}
          </button>
        </legend>
        <FormTable>
          <FormTableRow label={t("Role")} description={isAdmin
            ? t("Administrators manage the whole site, in every language, garden and content type, with no end date.")
            : isGardenAdmin
              ? t("Garden admins manage only selected gardens and their child gardens.")
              : undefined}>
            {control => <select {...control} className="form-select ps-users-role" value={grant.role} disabled={disabled}
              onChange={event => {
                const nextRole = event.target.value;
                if (nextRole === "admin") {
                  updateRow(index, {role: "admin", all_gardens: true, all_locales: true, all_types: true});
                } else if (nextRole === "garden_admin") {
                  updateRow(index, {...grant, role: nextRole, all_gardens: false, gardens: grant.gardens ?? []});
                } else if (nextRole === "translator") {
                  updateRow(index, {...grant, role: nextRole, all_locales: false, locales: grant.locales ?? []});
                } else {
                  updateRow(index, {...grant, role: nextRole});
                }
              }}>
              {choices.map(role => <option key={role} value={role}>{roleLabel(role)}</option>)}
            </select>}
          </FormTableRow>

          {!isAdmin && showGardens && <FormTableRow label={isGardenAdmin || gardenOnly ? t("Gardens (required)") : t("Gardens")}
            error={rowProblem === "garden-required" ? t("Select at least one garden.") : undefined}>
            {() => <div className="ps-users-stack">
              {!isGardenAdmin && !gardenOnly && <>
                <label className="form-check">
                  <input className="form-check-input" type="radio" name={`ps-grant-gardens-${index}`}
                    checked={grant.all_gardens} disabled={disabled}
                    onChange={() => updateRow(index, {...grant, all_gardens: true, gardens: undefined})}/>{" "}
                  {t("All gardens")}
                </label>
                <label className="form-check">
                  <input className="form-check-input" type="radio" name={`ps-grant-gardens-${index}`}
                    checked={!grant.all_gardens} disabled={disabled}
                    onChange={() => updateRow(index, {...grant, all_gardens: false, gardens: grant.gardens ?? []})}/>{" "}
                  {t("Selected gardens")}
                </label>
              </>}
              {(!grant.all_gardens || isGardenAdmin || gardenOnly) && <div className="ps-users-checklist" style={{marginLeft: (isGardenAdmin || gardenOnly) ? undefined : "1.5rem", display: "grid", gap: "0.25rem"}}>
                {gardens.map(garden => <label key={garden.garden_id} className="form-check" style={{marginLeft: garden.parent_garden_id ? "1rem" : undefined}}>
                  <input className="form-check-input" type="checkbox" disabled={disabled}
                    checked={(grant.gardens ?? []).includes(garden.garden_id)}
                    onChange={event => updateRow(index, {...grant, all_gardens: false, gardens: toggleItem(grant.gardens, garden.garden_id, event.target.checked)})}/>{" "}
                  <bdi>{garden.name}</bdi>
                </label>)}
              </div>}
            </div>}
          </FormTableRow>}

          {!isAdmin && <FormTableRow label={isTranslator ? t("Language (required)") : t("Languages")}
            description={!siteLocales.length && !grant.all_locales ? t("Enter language codes separated by commas (for example: en, uk).") : undefined}
            error={rowProblem === "locale-required" ? t("Select at least one language.") : undefined}>
            {control => <div className="ps-users-stack">
              {!isTranslator && <>
                <label className="form-check">
                  <input className="form-check-input" type="radio" name={`ps-grant-locales-${index}`}
                    checked={grant.all_locales} disabled={disabled}
                    onChange={() => updateRow(index, {...grant, all_locales: true, locales: undefined})}/>{" "}
                  {t("All languages")}
                </label>
                <label className="form-check">
                  <input className="form-check-input" type="radio" name={`ps-grant-locales-${index}`}
                    checked={!grant.all_locales} disabled={disabled}
                    onChange={() => updateRow(index, {...grant, all_locales: false, locales: grant.locales ?? []})}/>{" "}
                  {t("Selected languages")}
                </label>
              </>}
              {(!grant.all_locales || isTranslator) && (siteLocales.length > 0
                ? <div className="ps-users-checklist" style={{marginLeft: isTranslator ? undefined : "1.5rem", display: "flex", flexWrap: "wrap", gap: "0.75rem"}}>
                  {siteLocales.map(loc => <label key={loc} className="form-check">
                    <input className="form-check-input" type="checkbox" disabled={disabled}
                      checked={(grant.locales ?? []).includes(loc)}
                      onChange={event => updateRow(index, {...grant, all_locales: false, locales: toggleItem(grant.locales, loc, event.target.checked)})}/>{" "}
                    <bdi>{loc}</bdi>
                  </label>)}
                </div>
                : <CommaLocalesInput id={control.id} disabled={disabled} value={grant.locales ?? []}
                  onChange={locales => updateRow(index, {...grant, all_locales: false, locales})}/>
              )}
            </div>}
          </FormTableRow>}

          {!isAdmin && types.length > 0 && <FormTableRow label={t("Content types")}
            error={rowProblem === "type-required" ? t("Select at least one content type.") : undefined}>
            {() => <div className="ps-users-stack">
              <label className="form-check">
                <input className="form-check-input" type="radio" name={`ps-grant-types-${index}`}
                  checked={grant.all_types} disabled={disabled}
                  onChange={() => updateRow(index, {...grant, all_types: true, types: undefined})}/>{" "}
                {t("All content types")}
              </label>
              <label className="form-check">
                <input className="form-check-input" type="radio" name={`ps-grant-types-${index}`}
                  checked={!grant.all_types} disabled={disabled}
                  onChange={() => updateRow(index, {...grant, all_types: false, types: grant.types ?? []})}/>{" "}
                {t("Selected content types")}
              </label>
              {!grant.all_types && <div className="ps-users-checklist" style={{marginLeft: "1.5rem", display: "flex", flexWrap: "wrap", gap: "0.75rem"}}>
                {types.map(tp => <label key={tp.type_id} className="form-check">
                  <input className="form-check-input" type="checkbox" disabled={disabled}
                    checked={(grant.types ?? []).includes(tp.type_id)}
                    onChange={event => updateRow(index, {...grant, all_types: false, types: toggleItem(grant.types, tp.type_id, event.target.checked)})}/>{" "}
                  <bdi>{tp.label}</bdi>
                </label>)}
              </div>}
            </div>}
          </FormTableRow>}

          {!isAdmin && <FormTableRow label={t("End date (optional)")}
            description={t("Access continues through this date in the site's time zone.")}>
            {control => <div style={{display: "flex", alignItems: "center", gap: "0.5rem"}}>
              <input {...control} type="date" className="form-control ps-users-short" disabled={disabled}
                value={dateValue}
                onChange={event => {
                  const val = event.target.value;
                  updateRow(index, {...grant, ends_at: val ? endDateToSiteMidnightUTC(val, timeZone) : undefined});
                }}/>
              {dateValue && <button type="button" className="rc-button" disabled={disabled}
                onClick={() => updateRow(index, {...grant, ends_at: undefined})}>
                {t("Clear date")}
              </button>}
            </div>}
          </FormTableRow>}
        </FormTable>
        <p className="ps-muted" style={{marginTop: "0.5rem", marginBottom: 0}}>{summaryParts.join(" · ")}</p>
      </fieldset>;
    })}
    <p>
      <button type="button" className="rc-button" disabled={disabled || grants.length >= MAX_USER_GRANTS} onClick={addRow}>
        + {t("Add grant")}
      </button>
    </p>
  </div>;
}

function CommaLocalesInput({id, disabled, value, onChange}: {
  id: string;
  disabled: boolean;
  value: readonly string[];
  onChange: (locales: string[]) => void;
}) {
  const joined = value.join(", ");
  const [text, setText] = useState(joined);
  useEffect(() => {
    const parsed = text.split(",").map(s => s.trim()).filter(Boolean).join(", ");
    if (parsed !== joined) setText(joined);
  }, [joined]);
  return <input id={id} className="form-control ps-users-short" disabled={disabled} value={text}
    onChange={event => {
      const next = event.target.value;
      setText(next);
      onChange(next.split(",").map(s => s.trim()).filter(Boolean));
    }}/>;
}
