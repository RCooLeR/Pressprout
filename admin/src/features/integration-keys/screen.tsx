import {useEffect, useRef, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, can} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {canonicalLocale} from "../../canonical-locale";
import {deskHref} from "../../desk/router";
import {referenceID} from "../../reference-picker";
import {integrationKeyMessages} from "./messages";
import {editKey, keyCapabilityAllowed, keyPolicy, localDateTime, mcpLifetime, validKeyForm} from "./model";
import type {IntegrationKey, IssuedKey, KeyForm, KeyPage} from "./model";
import {customCapabilities} from "../users/roles-model";
import {useCapabilityLabel} from "../users/use-roles";

type Action = {kind: "rotate" | "revoke"; key: IntegrationKey; trigger: HTMLButtonElement};
const statuses = {active: "Active", expired: "Expired", revoked: "Revoked", owner_changed: "Owner permissions changed", restore_disarmed: "Disabled by restore", owner_erased: "Owner erased"} as const;

export function IntegrationKeys({session, userID, onDirty, onBusy, close}: {
  session: Session; userID?: string; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(integrationKeyMessages);
  const capabilityLabel = useCapabilityLabel();
  const {locale} = useDeskLanguage();
  const own = userID === undefined;
  const permitted = own || can(session, "users") && !!userID && referenceID(userID) === userID;
  const base = own ? "/session/integration-keys" : `/users/${encodeURIComponent(userID ?? "")}/integration-keys`;
  const [page, setPage] = useState<KeyPage>();
  const [loading, setLoading] = useState(false);
  const [problem, setProblem] = useState(false);
  const [form, setForm] = useState<KeyForm>();
  const [action, setAction] = useState<Action>();
  const [pending, setPending] = useState(false);
  const [blocked, setBlocked] = useState<"" | "conflict" | "uncertain">("");
  const [refused, setRefused] = useState<"" | "quota" | "inactive" | "other">("");
  const [saved, setSaved] = useState(false);
  const [issued, setIssued] = useState<IssuedKey>();
  const [copy, setCopy] = useState<"" | "copied" | "failed">("");
  const [after, setAfter] = useState("");
  const [revision, setRevision] = useState(0);
  const confirmation = useRef<HTMLDivElement>(null);
  useEffect(() => { if (action) confirmation.current?.focus(); }, [action]);
  const writing = useRef(false);
  const mounted = useRef(true);
  const secret = useRef<HTMLTextAreaElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const locked = pending || loading || problem || !!issued || !!blocked;
  // A key takes capabilities its owner holds; the server checks the owner's grant again.
  const ownCapabilities: readonly string[] = customCapabilities.filter(capability => can(session, capability));
  const canCreate = ownCapabilities.length > 0;
  const enteredLocale = form?.locale.trim() ?? "";
  const suggestedLocale = canonicalLocale(enteredLocale);
  const localeIssue = !form?.original?.policy.locale && enteredLocale !== suggestedLocale;
  const canSubmit = !!form && !!page && !localeIssue && validKeyForm(form, page.limits.max_expiry_days) &&
    (!!form.original || !!keyPolicy(form)?.capabilities.every(capability => ownCapabilities.includes(capability)));
  const lifetime = form && mcpLifetime(form);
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
  function reload() {
    if (pending || issued) return;
    setForm(undefined); setAction(undefined); setRefused(""); setSaved(false);
    setAfter(""); setRevision(value => value + 1);
  }
  async function mutate(kind: "create" | "reduce" | "rotate" | "revoke", key?: IntegrationKey) {
    if (writing.current || locked || !page || kind !== "revoke" && !own) return;
    if ((kind === "create" || kind === "reduce") && !canSubmit) return;
    if ((kind === "create" || kind === "rotate") && !page.available) return;
    writing.current = true; setPending(true); setRefused(""); setSaved(false);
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
      else if (error instanceof APIError && [400, 403, 404, 409, 422, 429].includes(error.status)) {
        const type = (error.payload as {type?: unknown} | null)?.type;
        setRefused(type === "urn:pressprout:problem:integration-key-quota" ? "quota" :
          type === "urn:pressprout:problem:integration-key-inactive" ? "inactive" : "other");
      }
      else setBlocked("uncertain");
    } finally {
      writing.current = false;
      if (mounted.current) setPending(false);
    }
  }
  const scope = (key: IntegrationKey) => key.policy.locale || t("All permitted languages");
  return <main id="main" className="ps-main ps-users ps-integration-keys" lang={locale}>
    <ScreenHeader title={t(own ? "Integration keys" : "User integration keys")}>
      <a href={deskHref(own ? "profile" : `users/${userID}`)}>← {t(own ? "Profile" : "Edit user")}</a>
      <p>{own ? t("A key holds the capabilities you choose from your own. Your current account permissions always apply.") : t("Only the owner can create, rotate or reduce these keys. Operators can inspect and revoke them.")}</p>
      {own && <p>{t("Use keys only on a server. Keep them out of browser code, URLs and agent prompts.")}</p>}
    </ScreenHeader>
    {!permitted && <Notice tone="error">{t("Your access to manage users changed. Sign in again.")}</Notice>}
    {problem && <Notice tone="error"><p>{t("Could not load keys.")}</p></Notice>}
    {loading && <p role="status">{t("Loading keys…")}</p>}
    {page && <>
      {!page.available && <Notice tone="warning">{t("HTTPS is required to create, rotate or use keys. Existing keys can still be inspected, reduced or revoked.")}</Notice>}
      {own && !canCreate && <Notice tone="info">{t("Your current account has no capability to give a key.")}</Notice>}
      {own && <p>{t("Choose an expiry within {days} days. Each owner can have {owner} active keys; the site limit is {site}.", {
        days: page.limits.max_expiry_days, owner: page.limits.max_active_per_owner, site: page.limits.max_active_per_site})}</p>}
      {own && <p className="ps-users-lead">{t("Inactive keys also count toward the retained limits: {retainedOwner} per owner and {retainedSite} per site.", {retainedOwner: page.limits.max_retained_per_owner, retainedSite: page.limits.max_retained_per_site})}</p>}
    </>}
    {blocked && <Notice tone="warning">{t(blocked === "conflict" ? "This key changed. Reload the keys and review its current permissions before trying again." : "The request may have completed. Reload keys before acting again. If a secret was lost, revoke or rotate its key.")}</Notice>}
    {refused && <Notice tone="error">{t(refused === "quota" ? "Key limit reached. Revoke unused keys to free active slots. If the retained limit is full, wait for key history to expire." :
      refused === "inactive" ? "This key is inactive. Revoke it and create a replacement." :
      "The request was refused. Review the permissions, expiry and available key limits.")}</Notice>}
    {saved && <Notice tone="success">{t("Key updated.")}</Notice>}
    {issued && <PostBox title={t("Save this secret now. It will not be shown again.")} className="ps-key-secret">
      <p><strong id="ps-key-secret-heading"><bdi>{issued.key.name}</bdi></strong></p>
      <label htmlFor="ps-key-secret">{t("Key secret")}</label>
      <textarea id="ps-key-secret" className="form-control" ref={secret} rows={3} readOnly value={issued.credential} dir="ltr" autoComplete="off" spellCheck={false}/>
      <div className="ps-users-actions" style={{marginTop: "0.75rem"}}>
        <button type="button" className="ps-primary btn btn-primary" onClick={async () => {
          try { await navigator.clipboard.writeText(issued.credential); setCopy("copied"); }
          catch { secret.current?.focus(); secret.current?.select(); setCopy("failed"); }
        }}>{t("Copy secret")}</button>
        <button type="button" className="rc-button" onClick={() => { setIssued(undefined); setCopy(""); heading.current?.focus(); }}>{t("I have saved the secret")}</button>
      </div>
      {copy && <p role="status">{t(copy === "copied" ? "Copied" : "Select and copy the secret manually.")}</p>}
    </PostBox>}
    {permitted && <div className="ps-users-actions">
      <button type="button" className="rc-button" disabled={pending || loading || !!issued} onClick={reload}>{t(form || action ? "Reload keys and discard edits" : "Reload keys")}</button>
      {own && page && <button type="button" className="ps-primary btn btn-primary" disabled={locked || !!form || !!action || !page.available || !canCreate}
        onClick={() => { setForm(editKey()); setRefused(""); setSaved(false); }}>{t("Create key")}</button>}
    </div>}
    {form && page && <PostBox title={form.original ? t("Reduce access") : t("Create key")}>
      {form.original && <p className="ps-muted">{t("Permissions can only be reduced. Create a separate key if more access is needed.")}</p>}
      <form onSubmit={event => {event.preventDefault(); void mutate(form.original ? "reduce" : "create", form.original);}}>
        <FormTable>
          <FormTableRow label={t("Key name")}>{control => <input {...control} className="form-control" required maxLength={160} autoComplete="off" readOnly={!!form.original} disabled={locked} value={form.name} onChange={event => setForm({...form, name: event.target.value})}/>}</FormTableRow>
          <FormTableRow label={t("Permissions")} description={t("Reading and previewing drafts come with content, SEO or publishing. With a language, only content, SEO, publishing, media, discussion and forms apply.")}>
            {() => <div className="ps-key-permissions">
              {customCapabilities.map(capability => {
                const allowed = form.original ? form.original.policy.capabilities.includes(capability) : ownCapabilities.includes(capability);
                const checked = form.capabilities.includes(capability);
                const incompatible = !keyCapabilityAllowed(capability, form.locale.trim());
                return <div key={capability}><label style={{display: "inline-flex", alignItems: "center", gap: "0.45rem"}}><input type="checkbox" className="form-check-input" checked={checked} aria-invalid={checked && incompatible} aria-describedby={checked && incompatible ? "ps-key-" + capability : undefined}
                  disabled={locked || !checked && (!allowed || incompatible)}
                  onChange={event => setForm({...form, capabilities: event.target.checked ? [...form.capabilities, capability] : form.capabilities.filter(selected => selected !== capability)})}/>{" "}{capabilityLabel(capability)}</label>
                  {checked && incompatible && <span id={"ps-key-" + capability} className="text-danger" role="status"> {t("Clear this permission to use a language.")}</span>}
                </div>;
              })}
              {!form.capabilities.length && <p role="status">{t("Choose at least one permission.")}</p>}
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Language")} description={t("Leave it empty to use every language your account can.")}>
            {control => <>
              <input {...control} className="form-control ps-users-short" maxLength={64} autoCapitalize="none" spellCheck={false} disabled={locked || !!form.original?.policy.locale}
                aria-invalid={localeIssue} aria-errormessage={localeIssue ? "ps-key-language-error" : undefined} value={form.locale} onChange={event => setForm({...form, locale: event.target.value})}/>
              {localeIssue && <div id="ps-key-language-error" role="status">{suggestedLocale
                ? <button type="button" className="rc-button" disabled={locked} onClick={() => setForm({...form, locale: suggestedLocale})}>{t("Use {language}", {language: suggestedLocale})}</button>
                : t("Enter a language tag such as en-US.")}</div>}
            </>}
          </FormTableRow>
          <FormTableRow label={t("Expiry (your time zone)")} description={t(lifetime === "closed" ?
            "The 30-day MCP window has closed. Create a new key for MCP." : lifetime === "long" ?
            "This expiry works for HTTP only. For MCP, shorten the lifetime to 30 days or less from creation." :
            "MCP requires expiry within 30 days of creation. Rotation keeps the original dates.")}>{control => <input {...control} className="form-control ps-users-short" type="datetime-local" required disabled={locked} value={form.expires}
            max={localDateTime(form.original?.policy.expires_at ?? new Date(Date.now() + page.limits.max_expiry_days * 86400000).toISOString())} onChange={event => setForm({...form, expires: event.target.value})}/>}</FormTableRow>
        </FormTable>
        <FormActions><button type="submit" className="ps-primary btn btn-primary" disabled={locked || !canSubmit}>{t(form.original ? "Save reduced access" : "Create key")}</button>
          <button type="button" className="rc-button" disabled={pending} onClick={() => setForm(undefined)}>{t("Cancel")}</button></FormActions>
      </form>
    </PostBox>}
    {action && <PostBox title={`${t(action.kind === "rotate" ? "Rotate secret" : "Revoke key")} · ${action.key.name}`}>
      <div ref={confirmation} tabIndex={-1} role="group" aria-labelledby="ps-key-target" aria-describedby="ps-key-action">
        <p id="ps-key-target"><bdi>{action.key.name}</bdi> · <code dir="ltr">{action.key.id}</code> · {t("Created")} {date(action.key.created_at)}</p>
      <p id="ps-key-action" className="ps-muted">{t(action.kind === "rotate" ? "Rotating immediately replaces the secret. The old secret stops working; permissions and expiry stay the same." : "Revoking ends this key’s access. This cannot be undone.")}</p>
      <div className="ps-users-actions"><button type="button" className={action.kind === "revoke" ? "btn btn-outline-danger" : "ps-primary btn btn-primary"} disabled={locked} onClick={() => void mutate(action.kind, action.key)}>{t(action.kind === "rotate" ? "Confirm rotation" : "Confirm revocation")}</button>
        <button type="button" className="rc-button" disabled={pending} onClick={() => {
          setAction(undefined);
          requestAnimationFrame(() => action.trigger.focus());
        }}>{t("Cancel")}</button></div>
      </div>
    </PostBox>}
    {page && <section className="ps-users-section" aria-labelledby="ps-key-list">
      <h2 id="ps-key-list" tabIndex={-1} ref={heading}>{t("Integration keys")}</h2>
      {!page.items.length && <p>{t("No keys on this page.")}</p>}
      <ul className="ps-key-list">{page.items.map(key => <li key={key.id} className="ps-panel">
        <h3><bdi>{key.name}</bdi> <span className="ps-status-badge">{t(statuses[key.status])}</span></h3>
        <p><code dir="ltr">{key.id}</code></p>
        <ul>{key.policy.capabilities.map(capability => <li key={capability}>{capabilityLabel(capability)}</li>)}</ul>
        <p><bdi>{scope(key)}</bdi></p>
        <dl><div><dt>{t("Created")}</dt><dd>{date(key.created_at)}</dd></div><div><dt>{t("Expires")}</dt><dd>{date(key.policy.expires_at)}</dd></div><div><dt>{t("Last used")}</dt><dd>{date(key.last_used_at)}</dd></div></dl>
        <div className="ps-users-actions">
          {own && key.status === "active" && <><button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => {setForm(editKey(key)); setRefused("");}}>{t("Reduce access")}</button>
            <button type="button" className="rc-button" disabled={locked || !!form || !!action || !page.available} onClick={event => {setAction({kind: "rotate", key, trigger: event.currentTarget}); setRefused("");}}>{t("Rotate secret")}</button></>}
          {!key.revoked_at && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={event => {setAction({kind: "revoke", key, trigger: event.currentTarget}); setRefused("");}}>{t("Revoke key")}</button>}
        </div>
      </li>)}</ul>
      <div className="ps-users-actions">{after && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => setAfter("")}>{t("First page")}</button>}
        {page.next && <button type="button" className="rc-button" disabled={locked || !!form || !!action} onClick={() => setAfter(page.next!)}>{t("Next page")}</button>}</div>
    </section>}
  </main>;
}
