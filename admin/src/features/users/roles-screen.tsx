import {useEffect, useRef, useState} from "react";
import {Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {capabilityShown} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {AccountActivity} from "./account-activity";
import {accessLost, countUsers, createRole, deleteRole, problemType, readCapabilities, updateRole} from "./api";
import type {CapabilityMatrix, CustomRole, RoleCounts} from "./api";
import {identityMessages, roleHolders, signedOutAccounts} from "./identity-messages";
import {NetworkSites} from "./network-sites";
import {RoleMatrix} from "./role-matrix";
import type {RoleColumn, RoleDraft} from "./role-matrix";
import {roleLabelUsable, sameCapabilities, validRoleName} from "./roles-model";
import {useCapabilityLabel, useCustomRoles, useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

type Problem = "" | "label" | "name" | "exists" | "stale" | "gone" | "in-use" | "invalid" | "restricted";

// Roles: what each built-in and custom role may do, read from the server's own policy, with the
// number of accounts holding it. Custom roles are added, edited in their matrix column and deleted
// here; a capability change signs out everyone holding the role, so the screen asks first.
// Network operators also see the other sites of the network.
export function RolesScreen({session, onDirty, onBusy, close}: {
  session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const labels = useAdminPatternLabels();
  const {locale} = useDeskLanguage();
  const capabilityLabel = useCapabilityLabel();
  const [matrix, setMatrix] = useState<CapabilityMatrix>();
  const [counts, setCounts] = useState<RoleCounts>();
  const [readProblem, setReadProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [draft, setDraft] = useState<RoleDraft | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState<CustomRole | null>(null);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<Problem>("");
  const [failure, setFailure] = useState("");
  const [done, setDone] = useState("");
  const [activity, setActivity] = useState(0);
  const status = useRef<HTMLDivElement>(null);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const roleLabel = useRoleLabel(custom.roles);
  useEffect(() => {
    const request = new AbortController();
    setReadProblem("");
    Promise.all([readCapabilities(request.signal), countUsers(request.signal)]).then(([capabilities, held]) => {
      if (request.signal.aborted) return;
      setMatrix(capabilities);
      setCounts(held);
    }).catch(error => {
      if (!request.signal.aborted && !deny(error)) setReadProblem(errorText(error));
    });
    return () => request.abort();
  }, [attempt]);
  useEffect(() => { onDirty(!!draft); return () => onDirty(false); }, [draft, onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);
  useEffect(() => { if (done || problem || failure) status.current?.focus(); }, [done, problem, failure]);

  const count = (role: string) => counts?.roles.find(entry => entry.role === role)?.count ?? 0;
  const reload = () => { setAttempt(previous => previous + 1); custom.retry(); setActivity(previous => previous + 1); };
  const reset = () => { setProblem(""); setFailure(""); setConfirming(false); };
  const start = (next: RoleDraft | null) => { reset(); setDone(""); setDeleting(null); setDraft(next); };
  const refused = (error: unknown) => {
    const type = problemType(error);
    if (type === "role-restricted") { setProblem("restricted"); return; }
    if (deny(error)) return;
    if (type === "role-exists") setProblem("exists");
    else if (type === "stale") setProblem("stale");
    else if (type === "role-in-use") setProblem("in-use");
    else if (error instanceof APIError && error.status === 404) setProblem("gone");
    else if (error instanceof APIError && error.status === 422) setProblem("invalid");
    else setFailure(errorText(error));
  };

  const save = async (confirmed = false) => {
    if (!draft || saving) return;
    reset();
    const label = draft.label.trim();
    if (!roleLabelUsable(label)) { setProblem("label"); return; }
    if (draft.mode === "new" && !validRoleName(draft.name)) { setProblem("name"); return; }
    const {capabilities} = draft;
    if (draft.mode === "edit" && !confirmed && count(draft.role.id) > 0 && !sameCapabilities(capabilities, draft.role.capabilities)) {
      setConfirming(true);
      return;
    }
    setSaving(true);
    try {
      if (draft.mode === "new") {
        await createRole({id: "custom:" + draft.name, label, capabilities});
        setDone(ti("Role {role} added.", {role: label}));
      } else {
        const saved = await updateRole(draft.role, {label, capabilities});
        setDone(saved.signed_out
          ? ti("Role {role} saved.", {role: label}) + " " + deskPlural(locale, signedOutAccounts, saved.signed_out)
          : ti("Role {role} saved.", {role: label}));
      }
      setDraft(null);
      reload();
    } catch (error) {
      refused(error);
    } finally {
      setSaving(false);
    }
  };
  const askDelete = (role: CustomRole) => { start(null); setDeleting(role); };
  const remove = async () => {
    if (!deleting || saving) return;
    reset();
    setSaving(true);
    try {
      await deleteRole(deleting);
      setDone(ti("Role {role} deleted.", {role: deleting.label}));
      setDeleting(null);
      reload();
    } catch (error) {
      refused(error);
    } finally {
      setSaving(false);
    }
  };

  const columns: RoleColumn[] = matrix ? [
    ...matrix.roles.map(role => ({id: role.id, capabilities: role.capabilities, scope: role.scope})),
    ...[...custom.roles].sort((left, right) => left.label.localeCompare(right.label))
      .map(role => ({id: role.id, capabilities: role.capabilities, scope: "any" as const, custom: role})),
  ] : [];
  const editedHolders = draft?.mode === "edit" ? count(draft.role.id) : 0;
  const editedLabel = draft?.label.trim() || (draft?.mode === "edit" ? draft.role.label : "");
  const deletingHolders = deleting ? count(deleting.id) : 0;
  return <main className="ps-main ps-users ps-users-roles" id="main">
    <ScreenHeader title={t("Roles")} action={{label: ti("Add role"), disabled: !matrix || saving || !!draft,
      onSelect: () => start({mode: "new", label: "", name: "", nameEdited: false, capabilities: []})}}>
      <p className="ps-users-lead">{t("What each role may do on this site. A grant can also narrow a role to one language; the site always keeps one site-wide administrator.")}</p>
      {(readProblem || custom.problem) && <Notice tone="error">
        <p>{t("Could not load the roles.")} <span lang="en">{readProblem || custom.problem}</span></p>
        <button type="button" className="rc-button" onClick={() => { setAttempt(previous => previous + 1); custom.retry(); }}>{t("Retry")}</button>
      </Notice>}
      <div ref={status} tabIndex={-1} className="ps-users-status">
        {done && <Notice tone="success" onDismiss={() => setDone("")} dismissLabel={labels.dismiss}><p>{done}</p></Notice>}
        {problem === "label" && <Notice tone="error"><p>{ti("Give the role a name of up to 128 characters.")}</p></Notice>}
        {problem === "name" && <Notice tone="error"><p>{ti("Give the role an ID: a lowercase Latin letter, then up to 39 lowercase letters, digits or hyphens.")}</p></Notice>}
        {problem === "exists" && <Notice tone="error"><p>{ti("Another role uses this ID. Choose another one.")}</p></Notice>}
        {problem === "restricted" && <Notice tone="error"><p>{ti("You can only manage roles with capabilities you have.")}</p></Notice>}
        {problem === "invalid" && <Notice tone="error"><p>{ti("The server refused this role. Check its name, ID and capabilities.")}</p></Notice>}
        {(problem === "stale" || problem === "gone") && <Notice tone="error">
          <p>{problem === "stale" ? ti("This role changed since you opened it. Reload the roles and edit it again.") : ti("This role does not exist any more.")}</p>
          <button type="button" className="rc-button" onClick={() => { start(null); reload(); }}>{ti("Reload the roles")}</button>
        </Notice>}
        {problem === "in-use" && <Notice tone="error"><p>{ti("Accounts still hold this role. Give them another role first.")}</p></Notice>}
        {failure && <Notice tone="error"><p>{ti("Could not save the role.")} <span lang="en">{failure}</span></p></Notice>}
      </div>
    </ScreenHeader>
    {!matrix && !readProblem && <p role="status">{t("Loading roles…")}</p>}
    {matrix && <RoleMatrix heldCapabilities={session.role === "admin" ? undefined : session.capabilities} capabilities={matrix.capabilities.filter(capability => capabilityShown(session, capability))} columns={columns} draft={draft} busy={saving} count={count}
      roleLabel={roleLabel} capabilityLabel={capabilityLabel} onDraft={next => { setDraft(next); setConfirming(false); }}
      onEdit={role => start({mode: "edit", role, label: role.label, capabilities: role.capabilities})} onDelete={askDelete}/>}
    {draft && <div className="ps-users-role-editor" role="group" aria-label={draft.mode === "new" ? ti("New role") : ti("Edit the role {role}", {role: draft.role.label})}>
      <p>{draft.mode === "new" ? ti("Name the new role and choose its capabilities in the highlighted column.")
        : ti("Choose the capabilities of {role} in the highlighted column.", {role: editedLabel})}</p>
      {draft.mode === "edit" && editedHolders > 0 && <p className="ps-muted">
        {deskPlural(locale, roleHolders, editedHolders)} {ti("Changing its capabilities signs them out everywhere; a new name keeps them signed in.")}</p>}
      {confirming && <Notice tone="warning" inline>
        <p>{ti("Save {role}? Everyone holding it is signed out and signs in again with the new capabilities.", {role: editedLabel})}</p>
        <div className="ps-users-actions">
          <button type="button" className="ps-primary btn btn-primary" disabled={saving} onClick={() => void save(true)}>{ti("Save and sign them out")}</button>
          <button type="button" className="rc-button" disabled={saving} onClick={() => setConfirming(false)}>{ti("Keep editing")}</button>
        </div>
      </Notice>}
      {!confirming && <div className="ps-users-actions">
        <button type="button" className="ps-primary btn btn-primary" disabled={saving} onClick={() => void save()}>{draft.mode === "new" ? ti("Add role") : ti("Save role")}</button>
        <button type="button" className="rc-button" disabled={saving} onClick={() => start(null)}>{ti("Cancel")}</button>
      </div>}
    </div>}
    {deleting && <div className="ps-users-role-editor" role="group" aria-label={ti("Delete the role {role}", {role: deleting.label})}>
      {deletingHolders > 0 ? <Notice tone="warning" inline>
        <p>{deskPlural(locale, roleHolders, deletingHolders)} {ti("Give those accounts another role before you delete {role}.", {role: deleting.label})}</p>
        <div className="ps-users-actions">
          <a className="rc-button" href={deskHref("users", {role: deleting.id})}>{ti("Show those accounts")}</a>
          <button type="button" className="rc-button" onClick={() => setDeleting(null)}>{ti("Cancel")}</button>
        </div>
      </Notice> : <Notice tone="warning" inline>
        <p>{ti("Delete the role {role}? Accounts cannot be given it any more. This cannot be undone.", {role: deleting.label})}</p>
        <div className="ps-users-actions">
          <button type="button" className="btn btn-outline-danger" disabled={saving} onClick={() => void remove()}>{ti("Delete role")}</button>
          <button type="button" className="rc-button" disabled={saving} onClick={() => setDeleting(null)}>{ti("Cancel")}</button>
        </div>
      </Notice>}
    </div>}
    {matrix && !custom.roles.length && !custom.pending && !custom.problem && !readProblem && !draft && <p className="ps-muted">{ti("This site has no custom roles yet. Add one to combine capabilities for a team.")}</p>}
    <AccountActivity title={ti("Role changes")} filter={{kind: "role"}} revision={activity} deny={deny}/>
    {session.can_manage_network && <NetworkSites session={session}/>}
  </main>;
}
