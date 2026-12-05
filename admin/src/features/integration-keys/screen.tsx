import {useEffect, useRef, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, can} from "../../api";
import type {ContentType, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {ReferencePicker, referenceID, useReferenceSummaries} from "../../reference-picker";
import {integrationKeyMessages} from "./messages";
import {articleHistoryMessages} from "../article-history/messages";
import {editKey, keyPolicy, localDateTime, validKeyForm} from "./model";
import type {IntegrationKey, IssuedKey, KeyForm, KeyPage} from "./model";
import {adminOperationMessages} from "../admin-operations/messages";
import {formReviewOperation, draftCreationOperation, operationLabel, supportedOperation, translationCreationOperation, wholeSiteOperation} from "../admin-operations/model";
import type {OperationCatalog} from "../admin-operations/model";

type Action = {kind: "rotate" | "revoke"; key: IntegrationKey};
const statuses = {active: "Active", expired: "Expired", revoked: "Revoked", owner_changed: "Owner permissions changed", restore_disarmed: "Disabled by restore", owner_erased: "Owner erased"} as const;

export function IntegrationKeys({session, userID, onDirty, onBusy, close}: {
  session: Session; userID?: string; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(integrationKeyMessages);
  const historyText = useMessages(articleHistoryMessages);
  const operationText = useMessages(adminOperationMessages);
  const permissionLabel = (id: string) => { const label = operationLabel(id); return label ? operationText(label) : id; };
  const {locale} = useDeskLanguage();
  const own = userID === undefined;
  const permitted = own || can(session, "users") && !!userID && referenceID(userID) === userID;
  const base = own ? "/session/integration-keys" : `/users/${encodeURIComponent(userID ?? "")}/integration-keys`;
  const [page, setPage] = useState<KeyPage>();
  const [catalog, setCatalog] = useState<OperationCatalog>();
  const [catalogProblem, setCatalogProblem] = useState(false);
  const [loading, setLoading] = useState(false);
  const [problem, setProblem] = useState(false);
  const [form, setForm] = useState<KeyForm>();
  const [action, setAction] = useState<Action>();
  const [pending, setPending] = useState(false);
  const [blocked, setBlocked] = useState<"" | "conflict" | "uncertain">("");
  const [refused, setRefused] = useState(false);
  const [saved, setSaved] = useState(false);
  const [issued, setIssued] = useState<IssuedKey>();
  const [copy, setCopy] = useState<"" | "copied" | "failed">("");
  const [types, setTypes] = useState<ContentType[]>([]);
  const [after, setAfter] = useState("");
  const [revision, setRevision] = useState(0);
  const writing = useRef(false);
  const mounted = useRef(true);
  const secret = useRef<HTMLTextAreaElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const summaries = useReferenceSummaries("article", `${session.site_id}/${session.user_id}`, form?.content ? [form.content] : []);
  const selected = summaries.lookup(form?.content ?? "");
  const locked = pending || loading || problem || !!issued || !!blocked;
  const canCreate = !!catalog?.operations.some(operation => operation.eligible && supportedOperation(operation));
  const restricted = !!form && !!(form.locale || form.type || form.content);
  const formAccess = !!form?.adminOperations.some(formReviewOperation);
  const creationAccess = !!form?.adminOperations.some(draftCreationOperation);
  const translationAccess = !!form?.adminOperations.some(translationCreationOperation);
  const siteAccess = !!form?.adminOperations.some(wholeSiteOperation);
  const taxonomyAccess = !!form?.adminOperations.includes("listTaxonomyTerms");
  const canSubmit = !!form && !!page && validKeyForm(form, page.limits.max_expiry_days) &&
    (!!form.original || !!keyPolicy(form)?.operations.every(id => catalog?.operations.some(operation => operation.id === id && operation.eligible && supportedOperation(operation))));
  const adminOperations = [...new Set([
    ...catalog?.operations.filter(operation => operation.binding_kind === "per_call").map(operation => operation.id) ?? [],
    ...form?.original?.policy.operations.filter(id => !["article", "history", "save"].includes(id)) ?? [],
  ])];
  const time = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"});
  const date = (value?: string) => value ? <time dateTime={value}>{time.format(new Date(value))}</time> : t("Never");
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  useEffect(() => { onDirty(!!form || !!issued || !!action); return () => onDirty(false); }, [form, issued, action, onDirty]);
  useEffect(() => { onBusy(pending); return () => onBusy(false); }, [pending, onBusy]);
  useEffect(() => { if (issued) secret.current?.focus(); }, [issued]);
  useEffect(() => {
    if (!permitted) return;
    const controller = new AbortController();
    setLoading(true); setProblem(false);
    const query = new URLSearchParams({limit: "25"});
    if (after) query.set("after", after);
    api<KeyPage>(`${base}?${query}`, "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) { setPage(value); setBlocked(""); }
    }).catch(error => {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && error.status === 401) close(t("Your session ended. Sign in again."));
      else setProblem(true);
    }).finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [base, after, revision, permitted]);
  useEffect(() => {
    if (!own || !permitted) return;
    const controller = new AbortController();
    setCatalog(undefined); setCatalogProblem(false);
    api<OperationCatalog>("/session/integration-keys/operations", "GET", undefined, undefined, controller.signal).then(value => {
      if (!Array.isArray(value.operations) || !Array.isArray(value.presets)) throw new Error("Invalid operation catalog");
      if (!controller.signal.aborted) setCatalog(value);
    }).catch(error => {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && error.status === 401) close(t("Your session ended. Sign in again."));
      else setCatalogProblem(true);
    });
    return () => controller.abort();
  }, [own, permitted, revision]);
  useEffect(() => {
    if (!form || !own) return;
    const controller = new AbortController();
    api<{items: ContentType[]}>("/types", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) setTypes(value.items);
    }).catch(() => { /* Existing scopes remain visible even if the type list is unavailable. */ });
    return () => controller.abort();
  }, [!!form, own]);
  function reload() {
    if (pending || issued) return;
    setForm(undefined); setAction(undefined); setRefused(false); setSaved(false);
    setAfter(""); setRevision(value => value + 1);
  }
  async function mutate(kind: "create" | "reduce" | "rotate" | "revoke", key?: IntegrationKey) {
    if (writing.current || locked || !page || kind !== "revoke" && !own) return;
    if ((kind === "create" || kind === "reduce") && !canSubmit) return;
    if ((kind === "create" || kind === "rotate") && !page.available) return;
    writing.current = true; setPending(true); setRefused(false); setSaved(false);
    try {
      const path = kind === "create" ? base : `${base}/${key!.id}${kind === "reduce" ? "/policy" : kind === "rotate" ? "/rotate" : ""}`;
      const body = kind === "create" ? {name: form!.name, ...keyPolicy(form!)} : kind === "reduce" ? keyPolicy(form!) : kind === "rotate" ? {} : undefined;
      const result = await api<IssuedKey | {key: IntegrationKey}>(path, kind === "reduce" ? "PUT" : kind === "revoke" ? "DELETE" : "POST", body, key?.version);
      if (!mounted.current) return;
      if (kind === "create" || kind === "rotate") {
        if (!("credential" in result) || !result.credential.startsWith(`ppk1_${result.key.id}_`) || key && result.key.id !== key.id) throw new Error("Invalid key receipt");
        setIssued(result); setCopy("");
      } else setSaved(true);
      setForm(undefined); setAction(undefined); setAfter(""); setRevision(value => value + 1);
    } catch (error) {
      if (!mounted.current) return;
      if (error instanceof APIError && error.status === 401) { setIssued(undefined); close(t("Your session ended. Sign in again.")); }
      else if (error instanceof APIError && error.status === 412) setBlocked("conflict");
      else if (error instanceof APIError && [400, 403, 404, 409, 422, 429].includes(error.status)) setRefused(true);
      else setBlocked("uncertain");
    } finally {
      writing.current = false;
      if (mounted.current) setPending(false);
    }
  }
  const scope = (key: IntegrationKey) => key.policy.operations.some(wholeSiteOperation)
    ? operationText("Site-wide access") : [key.policy.scope.locale || t("All permitted languages"), key.policy.scope.type_id, key.policy.scope.content_id || t("All permitted articles")].filter(Boolean).join(" · ");
  return <main id="main" className="ps-main ps-users ps-integration-keys" lang={locale}>
    <ScreenHeader title={t(own ? "Integration keys" : "User integration keys")}>
      <a href={deskHref(own ? "profile" : `users/${userID}`)}>{t(own ? "Profile" : "Edit user")}</a>
      <p>{own ? operationText("Keys can perform only the operations you select. Your current account permissions always apply.") : t("Only the owner can create, rotate or reduce these keys. Operators can inspect and revoke them.")}</p>
      {own && <p>{t("Use keys only on a server. Keep them out of browser code, URLs and agent prompts.")}</p>}
    </ScreenHeader>
    {!permitted && <Notice tone="error">{t("Your access to manage users changed. Sign in again.")}</Notice>}
    {problem && <Notice tone="error"><p>{t("Could not load keys.")}</p></Notice>}
    {catalogProblem && <Notice tone="error">{operationText("Could not load available permissions. Reload before creating a key or approving site access.")}</Notice>}
    {loading && <p role="status">{t("Loading keys…")}</p>}
    {page && <>
      {!page.available && <Notice tone="warning">{t("HTTPS is required to create, rotate or use keys. Existing keys can still be inspected, reduced or revoked.")}</Notice>}
      {own && catalog && !canCreate && <Notice tone="info">{operationText("Your current account cannot create a key with any available permission.")}</Notice>}
      {own && <p>{t("Choose an expiry within {days} days. Each owner can have {owner} active keys; the site limit is {site}.", {
        days: page.limits.max_expiry_days, owner: page.limits.max_active_per_owner, site: page.limits.max_active_per_site})}</p>}
      {own && <p className="ps-users-lead">{t("Inactive keys also count toward the retained limits: {retainedOwner} per owner and {retainedSite} per site.", {retainedOwner: page.limits.max_retained_per_owner, retainedSite: page.limits.max_retained_per_site})}</p>}
    </>}
    {blocked && <Notice tone="warning">{t(blocked === "conflict" ? "This key changed. Reload the keys and review its current permissions before trying again." : "The request may have completed. Reload keys before acting again. If a secret was lost, revoke or rotate its key.")}</Notice>}
    {refused && <Notice tone="error">{t("The request was refused. Review the permissions, expiry and available key limits.")}</Notice>}
    {saved && <Notice tone="success">{t("Key updated.")}</Notice>}
    {issued && <section className="ps-panel ps-users-section ps-key-secret" aria-labelledby="ps-key-secret-heading">
      <h2 id="ps-key-secret-heading">{t("Save this secret now. It will not be shown again.")}</h2>
      <p><bdi>{issued.key.name}</bdi></p>
      <label htmlFor="ps-key-secret">{t("Key secret")}</label>
      <textarea id="ps-key-secret" ref={secret} rows={3} readOnly value={issued.credential} dir="ltr" autoComplete="off" spellCheck={false}/>
      <div className="ps-users-actions">
        <button type="button" className="rc-button" onClick={async () => {
          try { await navigator.clipboard.writeText(issued.credential); setCopy("copied"); }
          catch { secret.current?.focus(); secret.current?.select(); setCopy("failed"); }
        }}>{t("Copy secret")}</button>
        <button type="button" className="rc-button" onClick={() => { setIssued(undefined); setCopy(""); heading.current?.focus(); }}>{t("I have saved the secret")}</button>
      </div>
      {copy && <p role="status">{t(copy === "copied" ? "Copied" : "Select and copy the secret manually.")}</p>}
    </section>}
    {permitted && <div className="ps-users-actions">
      <button type="button" className="rc-button" disabled={pending || loading || !!issued} onClick={reload}>{t(form || action ? "Reload keys and discard edits" : "Reload keys")}</button>
      {own && page && <button type="button" className="ps-primary btn btn-primary" disabled={locked || !!form || !!action || !page.available || !canCreate}
        onClick={() => { setForm({...editKey(), read: page.can_create_read}); setRefused(false); setSaved(false); }}>{t("Create key")}</button>}
    </div>}
    {form && page && <section className="ps-panel ps-users-section">
      <h2>{form.original ? t("Reduce access") : t("Create key")}</h2>
      {form.original && <p>{t("Permissions can only be reduced. Create a separate key if more access is needed.")}</p>}
      <form onSubmit={event => {event.preventDefault(); void mutate(form.original ? "reduce" : "create", form.original);}}>
        <FormTable>
          <FormTableRow label={t("Key name")}>{control => <input {...control} className="form-control" required maxLength={160} autoComplete="off" readOnly={!!form.original} disabled={locked} value={form.name} onChange={event => setForm({...form, name: event.target.value})}/>}</FormTableRow>
          <FormTableRow label={t("Permissions")} description={t("Saving requires read access. A type restriction also limits newly selected article references; new private media cannot be selected.")}>
            {() => <div className="ps-users-stack"><label><input type="checkbox" checked={form.read}
              disabled={locked || (!form.original ? !page.can_create_read : !form.original.policy.operations.includes("article"))}
              onChange={event => setForm({...form, read: event.target.checked, save: event.target.checked && form.save})}/> {t("Read drafts")}</label>
              <label><input type="checkbox" checked={form.history} disabled={locked || (!form.original ? !page.can_create_history : !form.original.policy.operations.includes("history"))}
                onChange={event => setForm({...form, history: event.target.checked})}/> {historyText("Read revision history")}</label>
              <p>{historyText("History includes earlier titles, bodies and fields you can currently access. It does not allow restoring or publishing.")}</p>
              <label><input type="checkbox" checked={form.save} disabled={locked || !form.read || (!form.original ? !page.can_create_save : !form.original.policy.operations.includes("save"))} onChange={event => setForm({...form, save: event.target.checked})}/> {t("Save drafts")}</label>
              {!form.read && !form.history && !form.adminOperations.length && <p role="status">{operationText("Choose at least one permission.")}</p>}
            </div>}
          </FormTableRow>
          {([false, true] as const).map(wholeSite => {
            const choices = adminOperations.filter(id => wholeSiteOperation(id) === wholeSite);
            return choices.length > 0 && <FormTableRow key={String(wholeSite)} label={operationText(wholeSite ? "Site permissions" : "Content permissions")}
              description={operationText(wholeSite ? "Site permissions apply across the site and cannot be combined with language, content type or article restrictions." : "Content permissions use your current account access and every selected content restriction.")}>
              {() => <div className="ps-key-permissions">
                {restricted && wholeSite && <p>{operationText("Remove the content restrictions before selecting a site permission.")}</p>}
                {choices.map(id => {
                  const operation = catalog?.operations.find(item => item.id === id);
                  const allowed = form.original ? form.original.policy.operations.includes(id) : !!operation && operation.eligible && supportedOperation(operation);
                  return <div key={id}><label><input type="checkbox" checked={form.adminOperations.includes(id)} disabled={locked || restricted && wholeSite || !!form.content && (draftCreationOperation(id) || formReviewOperation(id)) || !!form.locale && translationCreationOperation(id) || id === "listTaxonomyTerms" && !!(form.type || form.content) || !allowed}
                    onChange={event => setForm({...form, adminOperations: event.target.checked ? [...form.adminOperations, id] : form.adminOperations.filter(selected => selected !== id)})}/>{" "}{permissionLabel(id)}</label>
                    {id === "listTaxonomyTerms" && <p>{operationText("Language restrictions are supported. Remove content type and article restrictions to use this permission.")}</p>}
                    {id === "moderateDiscussion" && <p>{operationText("Approving a comment can make it public. This permission also allows moving comments to pending, spam or trash.")}</p>}
                    {formReviewOperation(id) && <p>{operationText("Language and content type restrictions apply to submitted receipts. Article restrictions cannot be used.")}</p>}
                    {translationCreationOperation(id) && <p>{operationText("Creates an unpublished linked edition and copies eligible source fields. Language and article restrictions cannot be used; a content type restriction is allowed.")}</p>}
                  </div>;
                })}
              </div>}
            </FormTableRow>;
          })}
          {siteAccess && <FormTableRow label={operationText("Site-wide access")}>{() => <p>{operationText("Remove all site permissions before adding content restrictions.")}</p>}</FormTableRow>}
          <FormTableRow label={t("Language")} description={t("Every selected restriction applies. Leaving a restriction empty keeps your account’s existing scope.")}>
            {control => <input {...control} className="form-control ps-users-short" maxLength={64} autoCapitalize="none" spellCheck={false} disabled={locked || siteAccess || translationAccess || !!form.original?.policy.scope.locale} value={form.locale} onChange={event => setForm({...form, locale: event.target.value})}/>}
          </FormTableRow>
          <FormTableRow label={t("Content type")}>{control => <select {...control} className="form-select" disabled={locked || siteAccess || taxonomyAccess || !!form.original?.policy.scope.type_id} value={form.type} onChange={event => setForm({...form, type: event.target.value})}>
            <option value="">{t("All permitted types")}</option>
            {form.type && !types.some(type => type.type_id === form.type) && <option value={form.type}>{form.type}</option>}
            {types.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
          </select>}</FormTableRow>
          <FormTableRow label={t("Selected article")}>{() => <ReferencePicker kind="article" label={t("Selected article")} value={form.content} summary={typeof selected === "object" ? selected : undefined}
            autoOpen={false} disabled={locked || siteAccess || taxonomyAccess || creationAccess || formAccess || !!form.original?.policy.scope.content_id} loading={!!form.content && selected === undefined} loadFailed={selected === "failed"}
            onChange={id => setForm({...form, content: id ?? ""})}/>}</FormTableRow>
          <FormTableRow label={t("Expiry (your time zone)")}>{control => <input {...control} className="form-control ps-users-short" type="datetime-local" required disabled={locked} value={form.expires}
            max={localDateTime(form.original?.policy.expires_at ?? new Date(Date.now() + page.limits.max_expiry_days * 86400000).toISOString())} onChange={event => setForm({...form, expires: event.target.value})}/>}</FormTableRow>
        </FormTable>
        <FormActions><button type="submit" className="ps-primary btn btn-primary" disabled={locked || !canSubmit}>{t(form.original ? "Save reduced access" : "Create key")}</button>
          <button type="button" className="rc-button" disabled={pending} onClick={() => setForm(undefined)}>{t("Cancel")}</button></FormActions>
      </form>
    </section>}
    {action && <section className="ps-panel ps-users-section" aria-labelledby="ps-key-action">
      <h2 id="ps-key-action">{t(action.kind === "rotate" ? "Rotate secret" : "Revoke key")} · <bdi>{action.key.name}</bdi></h2>
      <p>{t(action.kind === "rotate" ? "Rotating immediately replaces the secret. The old secret stops working; permissions and expiry stay the same." : "Revoking ends this key’s access. This cannot be undone.")}</p>
      <div className="ps-users-actions"><button type="button" className="rc-button" disabled={locked} onClick={() => void mutate(action.kind, action.key)}>{t(action.kind === "rotate" ? "Confirm rotation" : "Confirm revocation")}</button>
        <button type="button" className="rc-button" disabled={pending} onClick={() => setAction(undefined)}>{t("Cancel")}</button></div>
    </section>}
    {page && <section className="ps-users-section" aria-labelledby="ps-key-list">
      <h2 id="ps-key-list" tabIndex={-1} ref={heading}>{t("Integration keys")}</h2>
      {!page.items.length && <p>{t("No keys on this page.")}</p>}
      <ul className="ps-key-list">{page.items.map(key => <li key={key.id} className="ps-panel">
        <h3><bdi>{key.name}</bdi> <span className="ps-status-badge">{t(statuses[key.status])}</span></h3>
        <p><code dir="ltr">{key.id}</code></p>
        <ul>{key.policy.operations.map(operation => <li key={operation}>{permissionLabel(operation)}</li>)}</ul>
        <p><bdi>{scope(key)}</bdi></p>
        <dl><div><dt>{t("Created")}</dt><dd>{date(key.created_at)}</dd></div><div><dt>{t("Expires")}</dt><dd>{date(key.policy.expires_at)}</dd></div><div><dt>{t("Last used")}</dt><dd>{date(key.last_used_at)}</dd></div></dl>
        <div className="ps-users-actions">
          {own && key.status === "active" && <><button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => {setForm(editKey(key)); setRefused(false);}}>{t("Reduce access")}</button>
            <button type="button" className="rc-button" disabled={locked || !!form || !!action || !page.available} onClick={() => {setAction({kind: "rotate", key}); setRefused(false);}}>{t("Rotate secret")}</button></>}
          {!key.revoked_at && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => {setAction({kind: "revoke", key}); setRefused(false);}}>{t("Revoke key")}</button>}
        </div>
      </li>)}</ul>
      <div className="ps-users-actions">{after && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => setAfter("")}>{t("First page")}</button>}
        {page.next && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => setAfter(page.next!)}>{t("Next page")}</button>}</div>
    </section>}
  </main>;
}
