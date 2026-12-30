import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {loadFormFields} from "./form-fields";
import {api, errorText, type ContentType, type Field, type GardenSummary, type Session} from "../../api";
import {useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";
import {SiteLanguageSelect} from "../../site-language-select";
import {workspaceMessages} from "../../workspace-messages";

function slugifyFormKey(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .replace(/-+$/, "")
    .slice(0, 63);
}

const formBuilderMessages = defineMessages("forms-builder#screen", [
  "Create and edit public forms backed by your site's content type schemas.",
  "Refresh",
  "Create or edit form",
  "Form key",
  "Title",
  "Language",
  "Content type",
  "Select a content type…",
  "Writable fields",
  "Choose a content type to pick writable fields.",
  "Enabled",
  "Notify from",
  "Notify to",
  "Save form",
  "Reset",
  "Configured forms",
  "No public forms configured yet.",
  "Public URL",
  "Edit",
  "Delete",
  "Form saved.",
  "Form deleted.",
  "Delete the form “{title}”?",
  "Spam protection",
  "Require a Google reCAPTCHA check on public forms",
  "reCAPTCHA site key",
  "Use a reCAPTCHA v2 checkbox key registered for this site's domain. Visitors load the check from Google only when they start it.",
  "Server secret key",
  "Loaded from the server's secret file.",
  "Not configured on this server. Ask your server administrator to set the reCAPTCHA secret file and restart. While protection is on, forms refuse submissions until it is configured.",
  "Manage content types and fields",
  "This is Google's test key: every check passes. Use it only for local development.",
  "Save spam protection",
  "Spam protection saved.",
  "Retry",
  "Loading fields...",
  "This type has no writable form fields.",
  "Notification action",
  "Keep current action",
  "Use email addresses",
  "Turn off notifications",
  "Disable",
  "Form disabled.",
  "Load more",
  "Contact Us",
  "Optional sender email",
  "Optional recipient email",
  "Actions",
  "Yes",
  "No",
  "Garden",
  "Share with all gardens",
  "All gardens",
]);

interface RecaptchaView {
  settings: {enabled: boolean; site_key: string; version: number};
  secret_configured: boolean;
  test_key: boolean;
}

// The secret key never reaches the Desk: the server reads it from a file and reports only whether it has one.
function RecaptchaBox() {
  const t = useMessages(formBuilderMessages);
  const [view, setView] = useState<RecaptchaView | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [siteKey, setSiteKey] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const apply = (next: RecaptchaView) => {
    setView(next);
    setEnabled(next.settings.enabled);
    setSiteKey(next.settings.site_key);
  };
  useEffect(() => {
    api<RecaptchaView>("/recaptcha/settings").then(apply, e => setError(errorText(e)));
  }, []);

  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (!view) return;
    setError(""); setNotice("");
    try {
      apply(await api<RecaptchaView>("/recaptcha/settings", "PUT", {expected_version: view.settings.version, enabled, site_key: siteKey.trim()}));
      setNotice(t("Spam protection saved."));
    } catch (err) { setError(errorText(err)); }
  };

  return <PostBox title={t("Spam protection")}>
    {notice && <Notice tone="success"><p>{notice}</p></Notice>}
    {error && <Notice tone="error"><p>{error}</p></Notice>}
    {view && <form onSubmit={e => void save(e)}>
      <FormTable>
        <FormTableRow label={t("Require a Google reCAPTCHA check on public forms")}>
          {c => <input {...c} type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)}/>}
        </FormTableRow>
        <FormTableRow label={t("reCAPTCHA site key")} description={t("Use a reCAPTCHA v2 checkbox key registered for this site's domain. Visitors load the check from Google only when they start it.")}>
          {c => <input {...c} className="form-control" value={siteKey} required={enabled} pattern="[A-Za-z0-9_\-]{20,128}" spellCheck={false} autoComplete="off" onChange={e => setSiteKey(e.target.value)}/>}
        </FormTableRow>
        <FormTableRow label={t("Server secret key")}>
          {() => <p className={view.secret_configured ? "" : "ps-muted"}>{view.secret_configured ? t("Loaded from the server's secret file.") :
            t("Not configured on this server. Ask your server administrator to set the reCAPTCHA secret file and restart. While protection is on, forms refuse submissions until it is configured.")}</p>}
        </FormTableRow>
      </FormTable>
      {view.test_key && <Notice tone="warning"><p>{t("This is Google's test key: every check passes. Use it only for local development.")}</p></Notice>}
      <div style={{display: "flex", gap: "8px", marginTop: "12px"}}>
        <button type="submit" className="rc-button rc-button-primary">{t("Save spam protection")}</button>
      </div>
    </form>}
  </PostBox>;
}

interface SiteFormSummary {
  key: string;
  version: number;
  definition: {
    key: string; title: string; locale: string; type_id: string;
    garden_id?: string; all_gardens?: boolean;
    notification_action?: {key: string; version: number};
    field_ids: string[]; enabled: boolean; notify_from?: string; notify_to?: string;
  };
}

export function FormsBuilderScreen({session, activeGarden, types}: {session?: Session; activeGarden?: GardenSummary; types: ContentType[]}) {
  const t = useMessages(formBuilderMessages);
  const tw = useMessages(workspaceMessages);
  const gardens = session?.gardens ?? [];
  const multiGarden = gardens.length > 1;
  const defaultGardenID = activeGarden?.garden_id ?? gardens.find(g => g.main)?.garden_id ?? "";
  const [forms, setForms] = useState<SiteFormSummary[]>([]);
  const [nextCursor, setNextCursor] = useState("");
  const [loading, setLoading] = useState(false);
  const listRequest = useRef(0);
  const [action, setAction] = useState<SiteFormSummary["definition"]["notification_action"]>();
  const [delivery, setDelivery] = useState("inline");
  const [fieldError, setFieldError] = useState("");
  const [retry, setRetry] = useState(0);
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const [version, setVersion] = useState(0);
  const [title, setTitle] = useState("");
  const [locale, setLocale] = useState("en");
  const [gardenID, setGardenID] = useState(defaultGardenID);
  const [allGardens, setAllGardens] = useState(false);
  const [typeID, setTypeID] = useState("");
  const [fields, setFields] = useState<Field[] | null>(null);
  const [selectedFields, setSelectedFields] = useState<string[]>([]);
  const [enabled, setEnabled] = useState(true);
  const [notifyFrom, setNotifyFrom] = useState("");
  const [notifyTo, setNotifyTo] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    if (version === 0) setGardenID(defaultGardenID);
  }, [defaultGardenID, version]);

  const load = useCallback(async (after = "") => {
    const request = ++listRequest.current;
    setLoading(true);
    setError("");
    try {
      const params = new URLSearchParams();
      if (after) params.set("after", after);
      if (activeGarden?.key) params.set("garden", activeGarden.key);
      const q = params.toString();
      const res = await api<{items: SiteFormSummary[]; next_cursor?: string}>(q ? `/forms?${q}` : "/forms");
      if (request !== listRequest.current) return;
      setForms(prev => after ? [...prev, ...res.items] : res.items);
      setNextCursor(res.next_cursor ?? "");
    } catch (e) {
      if (request === listRequest.current) setError(errorText(e));
    } finally {
      if (request === listRequest.current) setLoading(false);
    }
  }, [activeGarden?.key]);

  useEffect(() => { void load(); }, [load]);

  useEffect(() => {
    setFields(null);
    setFieldError("");
    if (!typeID) return;
    let active = true;
    loadFormFields(typeID).then(
      fields => { if (active) setFields(fields); },
      e => { if (active) setFieldError(errorText(e)); },
    );
    return () => { active = false; };
  }, [typeID, retry]);

  const reset = () => {
    setAction(undefined); setDelivery("inline");
    setKey(""); setKeyTouched(false); setVersion(0); setTitle(""); setLocale("en"); setGardenID(defaultGardenID); setAllGardens(false); setTypeID("");
    setSelectedFields([]); setEnabled(true); setNotifyFrom(""); setNotifyTo("");
  };

  const loadForEdit = (f: SiteFormSummary) => {
    setAction(f.definition.notification_action); setDelivery(f.definition.notification_action ? "keep" : "inline");
    setKey(f.key); setKeyTouched(true); setVersion(f.version); setTitle(f.definition.title);
    setLocale(f.definition.locale); setGardenID(f.definition.garden_id ?? defaultGardenID); setAllGardens(!!f.definition.all_gardens); setTypeID(f.definition.type_id);
    setSelectedFields(f.definition.field_ids ?? []); setEnabled(f.definition.enabled);
    setNotifyFrom(f.definition.notify_from ?? ""); setNotifyTo(f.definition.notify_to ?? "");
  };

  const toggleField = (id: string) => {
    setSelectedFields(prev => prev.includes(id) ? prev.filter(x => x !== id) : [...prev, id]);
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setError(""); setNotice("");
    try {
      await api(`/forms/${encodeURIComponent(key.trim())}`, "PUT", {
        expected_version: version,
        title: title.trim(),
        locale: locale.trim(),
        ...(multiGarden && gardenID ? {garden_id: gardenID} : {}),
        ...(multiGarden ? {all_gardens: allGardens} : {}),
        type_id: typeID,
        field_ids: selectedFields,
        enabled,
        notify_from: delivery === "inline" ? notifyFrom.trim() : undefined,
        notify_to: delivery === "inline" ? notifyTo.trim() : undefined,
        clear_notification: delivery === "off" || (delivery === "inline" && !notifyFrom.trim() && !notifyTo.trim()),
      });
      setNotice(t("Form saved."));
      reset();
      await load();
    } catch (err) { setError(errorText(err)); }
  };

  const disable = async (form: SiteFormSummary) => {
    setError(""); setNotice("");
    try {
      const saved = await api<SiteFormSummary>(`/forms/${encodeURIComponent(form.key)}/disable`, "POST", {
        expected_version: form.version,
      });
      setForms(prev => prev.map(item => item.key === form.key ? saved : item));
      if (key === form.key && version === form.version) {
        setVersion(saved.version);
        setEnabled(false);
      }
      setNotice(t("Form disabled."));
    } catch (err) { setError(errorText(err)); }
  };

  const remove = async (form: SiteFormSummary) => {
    if (!window.confirm(t("Delete the form “{title}”?", {title: form.definition.title}))) return;
    setError(""); setNotice("");
    try {
      await api(`/forms/${encodeURIComponent(form.key)}`, "DELETE", {expected_version: form.version});
      if (key === form.key) reset();
      setNotice(t("Form deleted."));
      await load();
    } catch (err) { setError(errorText(err)); }
  };

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader title={tw("Form builder")} actions={<button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>}>
      <p>{t("Create and edit public forms backed by your site's content type schemas.")}</p>
      {notice && <Notice tone="success"><p>{notice}</p></Notice>}
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <PostBox title={t("Create or edit form")}>
      <form onSubmit={e => void save(e)}>
        <FormTable>
          <FormTableRow label={t("Title")}>
            {c => <input {...c} className="form-control" required value={title} onChange={e => {
              const next = e.target.value;
              setTitle(next);
              if (version === 0 && !keyTouched) setKey(slugifyFormKey(next));
            }} placeholder={t("Contact Us")}/>}
          </FormTableRow>
          <FormTableRow label={t("Form key")}>
            {c => <input {...c} className="form-control" required pattern="[a-z][a-z0-9-]{0,62}" value={key} disabled={version > 0} onChange={e => {
              setKeyTouched(true);
              setKey(e.target.value);
            }} placeholder="contact-us"/>}
          </FormTableRow>
          <FormTableRow label={t("Language")}>
            {c => <SiteLanguageSelect id={c.id} describedBy={c["aria-describedby"]} required value={locale} onChange={setLocale}/>}
          </FormTableRow>
          {multiGarden && <FormTableRow label={t("Garden")}>
            {c => <select {...c} className="form-select" value={gardenID} onChange={e => setGardenID(e.target.value)}>
              {gardens.map(g => <option key={g.garden_id} value={g.garden_id}>{g.name}</option>)}
            </select>}
          </FormTableRow>}
          {multiGarden && <FormTableRow label={t("Share with all gardens")}>
            {c => <input {...c} type="checkbox" checked={allGardens} onChange={e => setAllGardens(e.target.checked)}/>}
          </FormTableRow>}
          <FormTableRow label={t("Content type")} description={<a href={deskHref("types")}>{t("Manage content types and fields")}</a>}>
            {c => <select {...c} className="form-select" required value={typeID} onChange={e => { setTypeID(e.target.value); setSelectedFields([]); }}>
              <option value="">{t("Select a content type…")}</option>
              {types.map(ct => <option key={ct.type_id} value={ct.type_id}>{ct.label} ({ct.key})</option>)}
            </select>}
          </FormTableRow>
          <FormTableRow label={t("Writable fields")}>
            {() => !typeID ? <p className="ps-muted">{t("Choose a content type to pick writable fields.")}</p> :
              fieldError ? <Notice tone="error"><p>{fieldError}</p>
                <button type="button" className="rc-button" onClick={() => setRetry(n => n + 1)}>{t("Retry")}</button>
              </Notice> :
              !fields ? <p>{t("Loading fields...")}</p> :
              !fields.length ? <p>{t("This type has no writable form fields.")}</p> :
              <div style={{display: "flex", flexDirection: "column", gap: "6px"}}>
                {fields.map(f => <label key={f.id} className="ps-check">
                  <input type="checkbox" checked={selectedFields.includes(f.id)} onChange={() => toggleField(f.id)}/>
                  <span>{f.label || f.key} (<code>{f.kind}</code>)</span>
                </label>)}
              </div>}
          </FormTableRow>
          <FormTableRow label={t("Enabled")}>
            {c => <input {...c} type="checkbox" checked={enabled} onChange={e => setEnabled(e.target.checked)}/>}
          </FormTableRow>
          {action && <FormTableRow label={t("Notification action")}>
            {c => <select {...c} className="form-select" value={delivery} onChange={e => setDelivery(e.target.value)}>
              <option value="keep">{t("Keep current action")} ({action.key} v{String(action.version)})</option>
              <option value="inline">{t("Use email addresses")}</option>
              <option value="off">{t("Turn off notifications")}</option>
            </select>}
          </FormTableRow>}
          {delivery === "inline" && <FormTableRow label={t("Notify from")}>
            {c => <input {...c} type="email" required={!!action || !!notifyFrom || !!notifyTo} className="form-control" value={notifyFrom} onChange={e => setNotifyFrom(e.target.value)} placeholder={t("Optional sender email")}/>}
          </FormTableRow>}
          {delivery === "inline" && <FormTableRow label={t("Notify to")}>
            {c => <input {...c} type="email" required={!!action || !!notifyFrom || !!notifyTo} className="form-control" value={notifyTo} onChange={e => setNotifyTo(e.target.value)} placeholder={t("Optional recipient email")}/>}
          </FormTableRow>}
        </FormTable>
        <div style={{display: "flex", gap: "8px", marginTop: "12px"}}>
          <button type="submit" className="rc-button rc-button-primary" disabled={!fields || !selectedFields.length || selectedFields.some(id => !fields.some(f => f.id === id))}>{t("Save form")}</button>
          {version > 0 && <button type="button" className="rc-button" onClick={reset}>{t("Reset")}</button>}
        </div>
      </form>
    </PostBox>

    <PostBox title={t("Configured forms")}>
      {forms.length === 0 ? <p>{t("No public forms configured yet.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr><th>{t("Form key")}</th><th>{t("Title")}</th><th>{t("Language")}</th>{multiGarden && <th>{t("Garden")}</th>}<th>{t("Public URL")}</th><th>{t("Enabled")}</th><th>{t("Actions")}</th></tr></thead>
            <tbody>{forms.map(f => <tr key={f.key}>
              <td><code>{f.key}</code></td>
              <td>{f.definition.title}</td>
              <td>{f.definition.locale}</td>
              {multiGarden && <td>{gardens.find(g => g.garden_id === f.definition.garden_id)?.name ?? "—"}{f.definition.all_gardens ? ` · ${t("All gardens")}` : ""}</td>}
              <td><code>/_pressprout/forms/{f.key}</code></td>
              <td>{f.definition.enabled ? t("Yes") : t("No")}</td>
              <td>
                <div style={{display: "flex", gap: "6px"}}>
                  <button type="button" className="rc-button" onClick={() => loadForEdit(f)}>{t("Edit")}</button>
                  {f.definition.enabled && <button type="button" className="rc-button" onClick={() => void disable(f)}>{t("Disable")}</button>}
                  <button type="button" className="rc-button" onClick={() => void remove(f)}>{t("Delete")}</button>
                </div>
              </td>
            </tr>)}</tbody>
          </table>
        </div>}
      {nextCursor && <button type="button" className="rc-button" disabled={loading} onClick={() => void load(nextCursor)}>{t("Load more")}</button>}
    </PostBox>

    <RecaptchaBox/>
  </main>;
}
