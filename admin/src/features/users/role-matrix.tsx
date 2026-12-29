import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";
import type {CustomRole} from "./api";
import {identityMessages} from "./identity-messages";
import {languageCapabilities, roleNameFromLabel, toggleCapability} from "./roles-model";
import {CapabilityMark} from "./ui/capability-mark";
import {userLinks, usersMessages} from "./users-messages";

export type RoleScope = "site-wide" | "locale" | "garden" | "any";
export interface RoleColumn {id: string; capabilities: string[]; scope: RoleScope; custom?: CustomRole;}

/** A custom role being added or edited in its matrix column. */
export type RoleDraft =
  | {mode: "new"; label: string; name: string; nameEdited: boolean; capabilities: string[]}
  | {mode: "edit"; role: CustomRole; label: string; capabilities: string[]};

const scopes = {"site-wide": "Whole site only", locale: "One language required", garden: "Selected gardens only", any: "All languages or one language"} as const;

// The capability × role matrix. Built-in roles are fixed; a custom role's column turns into
// checkboxes and a label field while it is edited, and a new role gets a column of its own.
export function RoleMatrix({heldCapabilities, capabilities, columns, draft, busy, count, roleLabel, capabilityLabel, onDraft, onEdit, onDelete}: {
  heldCapabilities?: readonly string[]; capabilities: readonly string[]; columns: readonly RoleColumn[]; draft: RoleDraft | null; busy: boolean;
  count: (role: string) => number; roleLabel: (id: string) => string; capabilityLabel: (capability: string) => string;
  onDraft: (draft: RoleDraft) => void; onEdit: (role: CustomRole) => void; onDelete: (role: CustomRole) => void;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const {locale} = useDeskLanguage();
  const allowed = (capability: string) => !heldCapabilities || heldCapabilities.includes(capability);
  const restrictedRole = (role: CustomRole) => !role.capabilities.every(allowed);
  const hasRestrictions = columns.some(column => column.custom && restrictedRole(column.custom)) ||
    (draft && capabilities.some(capability => !allowed(capability)));
  const restriction = ti("You can only manage roles with capabilities you have.");
  const editing = (column: RoleColumn) => draft?.mode === "edit" && draft.role.id === column.id;
  const shown: (RoleColumn & {draft?: boolean})[] = [...columns.map(column => editing(column) ? {...column, draft: true} : column),
    ...(draft?.mode === "new" ? [{id: "", capabilities: draft.capabilities, scope: "any" as const, draft: true}] : [])];
  const draftLabel = draft?.label.trim() || ti("New role");
  const header = (column: typeof shown[number]) => {
    if (column.draft && draft) return <div className="ps-users-role-fields">
      <label>
        <span className="visually-hidden">{ti("Role name")}</span>
        <input autoFocus className="form-control form-control-sm" value={draft.label} maxLength={128} disabled={busy} placeholder={ti("Role name")}
          onChange={event => {
            const label = event.target.value;
            onDraft(draft.mode === "new" && !draft.nameEdited ? {...draft, label, name: roleNameFromLabel(label)} : {...draft, label});
          }}/>
      </label>
      {draft.mode === "new" ? <label className="ps-users-role-id">
        <span aria-hidden="true">custom:</span>
        <span className="visually-hidden">{ti("Role ID after custom:")}</span>
        <input className="form-control form-control-sm" value={draft.name} maxLength={40} disabled={busy} spellCheck={false}
          autoCapitalize="none" onChange={event => onDraft({...draft, name: event.target.value.toLowerCase(), nameEdited: true})}/>
      </label> : <code className="ps-users-role-code">{draft.role.id}</code>}
    </div>;
    const role = column.custom;
    const held = count(column.id);
    const restricted = role && restrictedRole(role);
    return <>
      <span className="ps-users-matrix-role">{roleLabel(column.id)}
        {role && <span className="ps-users-tag">{t("custom")}</span>}
        {!role && column.scope === "garden" && <span className="ps-users-tag" title={t("Selected gardens only")}>{t("Garden-scoped")}</span>}
      </span>
      <a href={deskHref("users", {role: column.id})}>{held ? deskPlural(locale, userLinks, held) : t("No users")}</a>
      {role && <span className="ps-users-role-actions">
        <button type="button" className="rc-button" disabled={busy || !!draft || restricted} title={restricted ? restriction : undefined}
          aria-label={ti("Edit the role {role}", {role: role.label})}
          onClick={() => onEdit(role)}>{ti("Edit")}</button>
        <button type="button" className="rc-button" disabled={busy || !!draft || restricted} title={restricted ? restriction : undefined}
          aria-label={ti("Delete the role {role}", {role: role.label})}
          onClick={() => onDelete(role)}>{ti("Delete")}</button>
      </span>}
    </>;
  };
  const cell = (column: typeof shown[number], capability: string) => {
    if (!column.draft || !draft) return <CapabilityMark allowed={column.capabilities.includes(capability)} yes={t("Yes")} no={t("No")}/>;
    const checked = draft.capabilities.includes(capability);
    return <input type="checkbox" className="form-check-input" checked={checked} disabled={busy || !allowed(capability)} title={allowed(capability) ? undefined : restriction}
      aria-label={ti("{capability} for {role}", {capability: capabilityLabel(capability), role: draftLabel})}
      onChange={event => onDraft({...draft, capabilities: toggleCapability(draft.capabilities, capability, event.target.checked)})}/>;
  };
  return <div className="ps-users-matrix-box">
    {hasRestrictions && <p className="ps-muted">{restriction}</p>}
    <table className="ps-users-matrix">
      <caption className="visually-hidden">{t("Capabilities by role")}</caption>
      <thead><tr>
        <th scope="col" className="ps-users-matrix-capability">{t("Capability")}</th>
        {shown.map(column => <th key={column.id || "new"} scope="col" className={column.draft ? "is-editing" : undefined}>{header(column)}</th>)}
      </tr></thead>
      <tbody>{capabilities.map(capability => <tr key={capability}>
        <th scope="row">{capabilityLabel(capability)}
          {!languageCapabilities.includes(capability) && <small>{t("Site-wide grants only")}</small>}
        </th>
        {shown.map(column => <td key={column.id || "new"} className={column.draft ? "is-editing" : undefined}>{cell(column, capability)}</td>)}
      </tr>)}</tbody>
      <tfoot><tr>
        <th scope="row">{t("Scope")}</th>
        {shown.map(column => <td key={column.id || "new"} className={column.draft ? "is-editing" : undefined}>{t(scopes[column.scope])}</td>)}
      </tr></tfoot>
    </table>
  </div>;
}
