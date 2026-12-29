import {useEffect, useId, useMemo, useRef, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, Notice as AdminNotice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, canonicalJSON, errorText, writeJSON} from "./api";
import type {Field, GardenSummary, JSONInteger} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {deskHref, navigate} from "./desk/router";
import {parseFieldValues} from "./field-values";
import type {FieldValue} from "./field-values";
import {FieldsEditor} from "./fields";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages("site-options", [
  "Site options",
  "Options pages hold site-wide custom fields for each language. Create pages here and configure their fields in the field group builder.",
  "Options pages",
  "Add options page",
  "Page title",
  "Page key",
  "Lowercase letters, digits and hyphens, starting with a letter.",
  "Create & add fields",
  "Cancel",
  "Enter a title.",
  "Enter a key of lowercase letters, digits and hyphens.",
  "An options page with this key already exists.",
  "Edit fields",
  "Loading options pages…",
  "Could not load options pages.",
  "No options pages are configured.",
  "More options pages",
  "Retry",
  "Open options page {title}",
  "Edition locale",
  "Load locale",
  "Enter a language tag such as en or uk.",
  "Options for {locale}",
  "Loading option values…",
  "Could not load option values.",
  "Save options",
  "Options saved.",
  "Could not save these option values. Check the fields and try again.",
  "These options changed elsewhere. Your edits are still here.",
  "Review latest saved options",
  "Latest saved options",
  "The page fields changed. Use the saved options to continue with the new fields.",
  "Saving your edits replaces the latest value set for this locale.",
  "Keep my edits",
  "Use saved options",
  "Leave this options edition without saving your changes?",
  "Viewing option values for garden: {name}",
  "Inherited from {garden}. Saving creates an override for this garden.",
  "Reset to inherited",
  "Reset to inherited values.",
]);

const termMessages = defineMessages("site-options#termMessages", [
  "Field groups",
  "Loading field groups…",
  "Could not load field groups.",
  "No field groups are configured.",
  "More field groups",
  "Open field group {title}",
  "Fields for {locale}",
  "Loading field values…",
  "Could not load field values.",
  "Save fields",
  "Fields saved.",
  "Could not save these field values. Check the fields and try again.",
  "These fields changed elsewhere. Your edits are still here.",
  "Review latest saved fields",
  "Latest saved fields",
  "The field group changed. Use the saved values to continue with the new fields.",
  "Use saved fields",
  "Leave these fields without saving your changes?",
  "Private custom fields",
  "These values are saved for this term and locale.",
  "Private profile fields",
  "Fields for {username}",
  "Saving your edits replaces the latest value set for this account.",
]);

const termCopy = {
  "Options pages":"Field groups",
  "Loading options pages…":"Loading field groups…",
  "Could not load options pages.":"Could not load field groups.",
  "No options pages are configured.":"No field groups are configured.",
  "More options pages":"More field groups",
  "Open options page {title}":"Open field group {title}",
  "Options for {locale}":"Fields for {locale}",
  "Loading option values…":"Loading field values…",
  "Could not load option values.":"Could not load field values.",
  "Save options":"Save fields",
  "Options saved.":"Fields saved.",
  "Could not save these option values. Check the fields and try again.":"Could not save these field values. Check the fields and try again.",
  "These options changed elsewhere. Your edits are still here.":"These fields changed elsewhere. Your edits are still here.",
  "Review latest saved options":"Review latest saved fields",
  "Latest saved options":"Latest saved fields",
  "The page fields changed. Use the saved options to continue with the new fields.":"The field group changed. Use the saved values to continue with the new fields.",
  "Use saved options":"Use saved fields",
  "Leave this options edition without saving your changes?":"Leave these fields without saving your changes?",
} satisfies Partial<Record<keyof typeof messages, keyof typeof termMessages>>;

type Summary = {key:string; title:string; version:JSONInteger};
type Page = {items:Summary[]; next?:string};
type Selection = {key:string; locale?:string};
type Edition = {
  page:Summary & {fields:Field[]};
  garden_id?:string;
  locale?:string;
  version:JSONInteger;
  inherited?:boolean;
  inherited_from_garden_id?:string;
  values:FieldValue[];
};
type Notice = keyof typeof messages;
type TermScope = {term_id:string; kind:"category"|"tag"; locale:string};
type EditionProps = {onDirty:(dirty:boolean)=>void; onBusy:(busy:boolean)=>void};
type FieldScope = {
  catalogPath:string;
  editionBase:string;
  locale?:string;
  onDenied?:(error:unknown)=>boolean;
};

async function fetchEdition(path: string, grouped: boolean, signal: AbortSignal,
  edit?: {values:FieldValue[]; version:string}): Promise<Edition> {
  const method = edit ? "PUT" : "GET";
  const body = edit && {values:edit.values};
  if (grouped) {
    const {group, ...edition} = await api<Omit<Edition, "page"> & {group: Edition["page"]}>(path,method,body,edit?.version,signal);
    return {...edition,page:group};
  }
  return api<Edition>(path,method,body,edit?.version,signal);
}

function resetEdition(path: string, version: string, signal: AbortSignal): Promise<Edition> {
  return api<Edition>(path, "DELETE", undefined, version, signal);
}

function editionLocale(value: string) {
  try {
    const locale = Intl.getCanonicalLocales(value.trim())[0];
    return locale && locale.length <= 35 ? locale : undefined;
  } catch {
    return undefined;
  }
}

const optionPageKeyPattern = /^[a-z][a-z0-9-]{0,63}$/;
function slugifyOptionPageKey(title: string): string {
  return title
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .replace(/-+$/g, "")
    .slice(0, 64)
    .replace(/-+$/g, "");
}

export function SiteOptions({canDefine, garden, gardens, ...props}: EditionProps & {canDefine?: boolean; garden?: GardenSummary; gardens?: readonly GardenSummary[]}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const subGarden = garden && !garden.main ? garden : undefined;
  return <main id="main" className="ps-main ps-site-options" lang={locale}>
    <ScreenHeader title={t("Site options")}>
      <p className="ps-screen-lead">{t("Options pages hold site-wide custom fields for each language. Create pages here and configure their fields in the field group builder.")}</p>
      {subGarden && <AdminNotice tone="info"><p>{t("Viewing option values for garden: {name}", {name: subGarden.name})}</p></AdminNotice>}
    </ScreenHeader>
    <div className="ps-site-options-body"><FieldEditions key={subGarden?.garden_id ?? "main"} canDefine={canDefine} garden={subGarden} gardens={gardens} {...props}/></div>
  </main>;
}

export function TermFields({term, ...props}: EditionProps & {term:TermScope; disabled:boolean}) {
  const t = useMessages(termMessages);
  const {locale} = useDeskLanguage();
  const heading = useId();
  return <section aria-labelledby={heading} lang={locale}>
    <h3 id={heading}>{t("Private custom fields")}</h3>
    <p>{t("These values are saved for this term and locale.")}</p>
    <FieldEditions key={`${term.term_id}:${term.kind}:${term.locale}`} scope={{
      catalogPath:`/taxonomy/field-groups/${term.kind}`,
      editionBase:`/taxonomy/terms/${encodeURIComponent(term.term_id)}/fields/${term.kind}`,
      locale:term.locale,
    }} {...props}/>
  </section>;
}

export function UserFields({userID,username,onDenied,...props}: EditionProps &
  {userID:string; username:string; disabled:boolean; onDenied:(error:unknown)=>boolean}) {
  const t = useMessages(termMessages);
  const {locale} = useDeskLanguage();
  const heading = useId();
  return <section className="ps-panel" aria-labelledby={heading} lang={locale}>
    <h2 id={heading}>{t("Private profile fields")}</h2>
    <p>{t("Fields for {username}",{username})}</p>
    <FieldEditions key={userID} scope={{
      catalogPath:"/user-field-groups",
      editionBase:`/users/${encodeURIComponent(userID)}/fields`,
      onDenied,
    }} {...props}/>
  </section>;
}

function FieldEditions({onDirty,onBusy,scope,disabled,canDefine,garden,gardens}: EditionProps & {scope?:FieldScope; disabled?:boolean; canDefine?:boolean; garden?:GardenSummary; gardens?:readonly GardenSummary[]}) {
  const optionsMessage = useMessages(messages);
  const termMessage = useMessages(termMessages);
  function t(key: Notice, values?: Record<string,string>) {
    const replacement = (termCopy as Partial<Record<Notice,keyof typeof termMessages>>)[key];
    if (scope && !scope.locale && key === "Saving your edits replaces the latest value set for this locale.") {
      return termMessage("Saving your edits replaces the latest value set for this account.");
    }
    return scope && replacement ? termMessage(replacement, values) : optionsMessage(key, values);
  }
  const endpoint = scope?.catalogPath ?? "/options";
  const denied = useRef(scope?.onDenied);
  const grouped = !!scope;
  const catalogHeading = useId();
  const langHint = useId();
  const [catalog,setCatalog] = useState<Page>();
  const [catalogRequest,setCatalogRequest] = useState({after:""});
  const [catalogProblem,setCatalogProblem] = useState(false);
  const [catalogPending,setCatalogPending] = useState(true);
  const [selection,setSelection] = useState<Selection>();
  const [language,setLanguage] = useState("en");
  const [receipt,setReceipt] = useState<Edition>();
  const [document,setDocument] = useState("[]");
  const [notice,setNotice] = useState<Notice>();
  const [attempt,setAttempt] = useState(0);
  const [latest,setLatest] = useState<Edition>();
  const [conflict,setConflict] = useState(false);
  const [checking,setChecking] = useState(false);
  const [saving,setSaving] = useState(false);
  const [creatingPage,setCreatingPage] = useState(false);
  const [newPageTitle,setNewPageTitle] = useState("");
  const [newPageKey,setNewPageKey] = useState("");
  const [newPageKeyTouched,setNewPageKeyTouched] = useState(false);
  const [newPageError,setNewPageError] = useState("");
  const [newPageBusy,setNewPageBusy] = useState(false);
  const followup = useRef<AbortController>(null);
  const values = useMemo(()=>parseFieldValues(document),[document]);
  const baseline = useMemo(()=>receipt && canonicalJSON(receipt.values),[receipt]);
  const dirty = baseline !== undefined && !!values && canonicalJSON(values) !== baseline;
  const languageTag = scope ? scope.locale : editionLocale(language);
  const gardenParam = !scope && garden ? `?garden=${encodeURIComponent(garden.key)}` : "";
  const path = selection && (scope?.editionBase ?? "/options") + "/" + encodeURIComponent(selection.key) +
    (selection.locale ? "/" + encodeURIComponent(selection.locale) : "") + gardenParam;
  const locked = disabled || saving;
  const gardenName = (gardenID?: string) => gardens?.find(g => g.garden_id === gardenID)?.name ?? "Main";

  useEffect(() => {denied.current = scope?.onDenied;},[scope?.onDenied]);
  useEffect(()=>{
    const controller = new AbortController();
    const query = new URLSearchParams({limit:"25"});
    if (catalogRequest.after) query.set("after",catalogRequest.after);
    setCatalogProblem(false);
    setCatalogPending(true);
    void api<Page>(endpoint+"?"+query,"GET",undefined,undefined,controller.signal).then(page=>{
      if (controller.signal.aborted) return;
      setCatalog(previous=>{
        const items = catalogRequest.after ? new Map(previous?.items.map(item=>[item.key,item])) : new Map();
        for (const item of page.items) items.set(item.key,item);
        return {items:[...items.values()],next:page.next};
      });
    }).catch(error=>{
      if (!controller.signal.aborted && !denied.current?.(error)) setCatalogProblem(true);
    }).finally(()=>{
      if (!controller.signal.aborted) setCatalogPending(false);
    });
    return ()=>controller.abort();
  },[catalogRequest,endpoint]);

  useEffect(()=>{
    if (!path) return;
    const controller = new AbortController();
    void fetchEdition(path,grouped,controller.signal).then(edition=>{
      if (!controller.signal.aborted) {
        setReceipt(edition);
        setDocument(writeJSON(edition.values));
      }
    }).catch(error=>{
      if (!controller.signal.aborted && !denied.current?.(error)) setNotice("Could not load option values.");
    });
    return ()=>controller.abort();
  },[path,attempt,grouped]);
  useEffect(()=>{onDirty(dirty);return ()=>onDirty(false);},[dirty,onDirty]);
  useEffect(()=>{onBusy(saving);return ()=>onBusy(false);},[saving,onBusy]);
  useEffect(()=>()=>followup.current?.abort(),[]);

  function open(key: string, tag?: string) {
    if (locked || (!scope && !tag) || (key === selection?.key && tag === selection.locale) ||
        (dirty && !window.confirm(t("Leave this options edition without saving your changes?")))) return;
    followup.current?.abort();
    followup.current = null;
    setChecking(false);
    setReceipt(undefined);
    setDocument("[]");
    setNotice(undefined);
    setConflict(false);
    setLatest(undefined);
    setSelection({key,locale:tag});
    if (!scope && tag) setLanguage(tag);
  }

  async function save() {
    if (locked || !path || !receipt || !values || !dirty || conflict || followup.current) return;
    const controller = new AbortController();
    followup.current = controller;
    setSaving(true);
    setNotice(undefined);
    try {
      const version = String(receipt.page.version)+"."+String(receipt.version);
      const saved = await fetchEdition(path,grouped,controller.signal,{values,version});
      if (controller.signal.aborted) return;
      setReceipt(saved);
      setDocument(writeJSON(saved.values));
      setNotice("Options saved.");
    } catch (error) {
      if (controller.signal.aborted || denied.current?.(error)) return;
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice("Could not save these option values. Check the fields and try again.");
    } finally {
      if (!controller.signal.aborted) {followup.current = null;setSaving(false);}
    }
  }

  async function resetOverride() {
    if (locked || !path || !receipt || !garden || receipt.inherited || Number(receipt.version) < 1 || followup.current) return;
    const controller = new AbortController();
    followup.current = controller;
    setSaving(true);
    setNotice(undefined);
    try {
      const version = String(receipt.page.version)+"."+String(receipt.version);
      const after = await resetEdition(path, version, controller.signal);
      if (controller.signal.aborted) return;
      setReceipt(after);
      setDocument(writeJSON(after.values));
      setConflict(false);
      setLatest(undefined);
      setNotice("Reset to inherited values.");
    } catch (error) {
      if (controller.signal.aborted || denied.current?.(error)) return;
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice("Could not save these option values. Check the fields and try again.");
    } finally {
      if (!controller.signal.aborted) {followup.current = null;setSaving(false);}
    }
  }

  async function review() {
    if (!path || followup.current) return;
    const controller = new AbortController();
    followup.current = controller;
    setChecking(true);
    setNotice(undefined);
    try {
      const saved = await fetchEdition(path,grouped,controller.signal);
      if (!controller.signal.aborted) setLatest(saved);
    } catch (error) {
      if (!controller.signal.aborted && !denied.current?.(error)) setNotice("Could not load option values.");
    } finally {
      if (!controller.signal.aborted) {followup.current = null;setChecking(false);}
    }
  }

  const sameSchema = !!latest && !!receipt && String(latest.page.version) === String(receipt.page.version);
  function useLatest(keep: boolean) {
    if (!latest || (keep && !sameSchema)) return;
    setReceipt(latest);
    if (!keep) setDocument(writeJSON(latest.values));
    setConflict(false);
    setLatest(undefined);
    setNotice(undefined);
  }

  const createOptionPage = async (event: FormEvent) => {
    event.preventDefault();
    if (newPageBusy) return;
    const trimmedTitle = newPageTitle.trim();
    const trimmedKey = newPageKey.trim();
    if (!trimmedTitle) { setNewPageError(t("Enter a title.")); return; }
    if (!optionPageKeyPattern.test(trimmedKey)) { setNewPageError(t("Enter a key of lowercase letters, digits and hyphens.")); return; }
    setNewPageBusy(true); setNewPageError("");
    try {
      await api(`/field-groups/options/${encodeURIComponent(trimmedKey)}`, "PUT", {title: trimmedTitle, fields: []}, 0);
      navigate(deskHref(`types/fields/options/${encodeURIComponent(trimmedKey)}`, {created: 1}), {force: true});
    } catch (error) {
      setNewPageError(error instanceof APIError && (error.status === 412 || error.status === 409)
        ? t("An options page with this key already exists.") : errorText(error));
    } finally {
      setNewPageBusy(false);
    }
  };

  return <div style={{display: "flex", flexDirection: "column", gap: "1rem"}}>
    <PostBox title={t("Options pages")}>
      <section aria-labelledby={catalogHeading}>
        {scope?.locale ? <h4 id={catalogHeading} className="visually-hidden">{t("Options pages")}</h4> :
          scope ? <h3 id={catalogHeading} className="visually-hidden">{t("Options pages")}</h3> : <h2 id={catalogHeading} className="visually-hidden">{t("Options pages")}</h2>}
        {catalogPending && <p role="status">{t("Loading options pages…")}</p>}
        {catalogProblem && <AdminNotice tone="error">
          <p>{t("Could not load options pages.")}</p>
          <button type="button" className="rc-button" onClick={()=>setCatalogRequest({...catalogRequest})}>{t("Retry")}</button>
        </AdminNotice>}
        {!catalogProblem && !catalogPending && catalog?.items.length === 0 && <p className="ps-muted">{t("No options pages are configured.")}</p>}
        {!!catalog?.items.length && <div style={{display: "flex", flexWrap: "wrap", gap: "0.5rem"}}>{catalog.items.map(item=><button key={item.key} type="button"
          className={selection?.key === item.key ? "ps-primary btn btn-primary" : "rc-button"} aria-current={selection?.key === item.key ? "page" : undefined}
          disabled={locked || (!scope && !languageTag)} onClick={()=>open(item.key,languageTag)}>
          {t("Open options page {title}",{title:item.title})}
        </button>)}</div>}
        {catalog?.next && !catalogProblem && <p style={{marginTop: "0.75rem"}}><button type="button" className="rc-button" disabled={catalogPending || locked}
          onClick={()=>setCatalogRequest({after:catalog.next!})}>{t("More options pages")}</button></p>}
        {!scope && canDefine && !creatingPage && <p style={{marginTop: "0.75rem"}}>
          <button type="button" className="rc-button" disabled={locked} onClick={() => { setCreatingPage(true); setNewPageError(""); }}>
            {t("Add options page")}
          </button>
        </p>}
        {!scope && canDefine && creatingPage && <form onSubmit={event => void createOptionPage(event)} noValidate style={{marginTop: "0.9rem", padding: "0.85rem", border: "1px solid var(--rc-border, #dcdcde)", borderRadius: "4px", display: "flex", flexDirection: "column", gap: "0.65rem"}}>
          {newPageError && <AdminNotice tone="error" inline><p>{newPageError}</p></AdminNotice>}
          <div style={{display: "flex", flexWrap: "wrap", gap: "0.75rem"}}>
            <label style={{display: "flex", flexDirection: "column", gap: "0.25rem", flex: "1 1 14rem"}}>{t("Page title")}
              <input className="form-control" value={newPageTitle} maxLength={160} disabled={newPageBusy} required onChange={event => {
                const next = event.target.value;
                setNewPageTitle(next);
                if (!newPageKeyTouched) setNewPageKey(slugifyOptionPageKey(next));
              }}/>
            </label>
            <label style={{display: "flex", flexDirection: "column", gap: "0.25rem", flex: "1 1 12rem"}}>{t("Page key")}
              <input className="form-control" value={newPageKey} maxLength={64} disabled={newPageBusy} required pattern="[a-z][a-z0-9-]{0,63}"
                onChange={event => { setNewPageKeyTouched(true); setNewPageKey(event.target.value); }}/>
              <small className="ps-muted">{t("Lowercase letters, digits and hyphens, starting with a letter.")}</small>
            </label>
          </div>
          <div style={{display: "flex", gap: "0.5rem"}}>
            <button type="submit" className="ps-primary btn btn-primary" disabled={newPageBusy}>{t("Create & add fields")}</button>
            <button type="button" className="rc-button" disabled={newPageBusy} onClick={() => { setCreatingPage(false); setNewPageError(""); }}>{t("Cancel")}</button>
          </div>
        </form>}
      </section>
      {!scope && (!!catalog?.items.length || selection) && <form className="ps-lookup-form" style={{marginTop: "0.9rem", display: "flex", flexWrap: "wrap", alignItems: "flex-end", gap: "0.5rem"}} onSubmit={event=>{event.preventDefault();if (selection && languageTag) open(selection.key,languageTag);}}>
        <label className="ps-locale-field" style={{display: "flex", flexDirection: "column", gap: "0.25rem"}}>{t("Edition locale")}
          <input className="form-control" style={{maxWidth: "10rem"}} value={language} disabled={saving} aria-invalid={!languageTag} aria-describedby={!languageTag ? langHint : undefined}
            onChange={event=>setLanguage(event.target.value)}/>
        </label>
        <button type="submit" className="rc-button" disabled={!selection || !languageTag || languageTag === selection.locale || saving}>{t("Load locale")}</button>
        {!languageTag && <p className="ps-control-note" id={langHint}>{t("Enter a language tag such as en or uk.")}</p>}
      </form>}
    </PostBox>
    {notice && <AdminNotice tone={notice === "Options saved." || notice === "Reset to inherited values." ? "success" : "error"}>{t(notice)}</AdminNotice>}
    {selection && !receipt && !notice && <p role="status">{t("Loading option values…")}</p>}
    {selection && !receipt && !!notice &&
      <div><button type="button" className="rc-button" onClick={()=>{setNotice(undefined);setAttempt(n=>n+1);}}>{t("Retry")}</button></div>}
    {receipt && <PostBox title={receipt.locale ? `${receipt.page.title} (${receipt.locale})` : receipt.page.title}>
      <section aria-label={receipt.page.title}>
        {receipt.locale && <p className="ps-muted">{t("Options for {locale}",{locale:receipt.locale})}</p>}
        {!scope && receipt.inherited && <AdminNotice tone="info"><p>{t("Inherited from {garden}. Saving creates an override for this garden.", {garden: gardenName(receipt.inherited_from_garden_id)})}</p></AdminNotice>}
        <form onSubmit={event=>{event.preventDefault();void save();}}>
          <FieldsEditor key={String(receipt.page.version)+":"+receipt.page.key+":"+receipt.locale+":"+(garden?.garden_id ?? "main")} fields={receipt.page.fields}
            referenceScope={receipt.page.key+":"+receipt.locale}
            document={document} locale={receipt.locale} disabled={locked} update={setDocument}/>
          <FormActions>
            <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || locked || conflict}>{t("Save options")}</button>
            {!scope && garden && !receipt.inherited && Number(receipt.version) > 0 && (
              <button type="button" className="rc-button" disabled={locked || conflict} onClick={()=>void resetOverride()}>{t("Reset to inherited")}</button>
            )}
            {!scope && canDefine && (
              <a className="rc-button" href={deskHref(`types/fields/options/${encodeURIComponent(receipt.page.key)}`)}>{t("Edit fields")}</a>
            )}
          </FormActions>
        </form>
        {conflict && <section aria-label={t("Latest saved options")} style={{marginTop: "1rem"}}>
          <AdminNotice tone="warning">
            <p>{t("These options changed elsewhere. Your edits are still here.")}</p>
            {!latest && <button type="button" className="rc-button" disabled={checking || locked} onClick={()=>void review()}>{t("Review latest saved options")}</button>}
          </AdminNotice>
          {latest && <>
            {scope?.locale ? <h5>{t("Latest saved options")}</h5> : scope ? <h4>{t("Latest saved options")}</h4> : <h3>{t("Latest saved options")}</h3>}
            <p className="ps-muted">{t(sameSchema ? "Saving your edits replaces the latest value set for this locale." :
              "The page fields changed. Use the saved options to continue with the new fields.")}</p>
            <FieldsEditor fields={latest.page.fields}
              referenceScope={"latest:"+latest.page.key+":"+latest.locale} document={writeJSON(latest.values)}
              locale={latest.locale} disabled update={()=>{}}/>
            <FormActions>
              {sameSchema && <button type="button" className="ps-primary btn btn-primary" disabled={locked} onClick={()=>useLatest(true)}>{t("Keep my edits")}</button>}
              <button type="button" className="rc-button" disabled={locked} onClick={()=>useLatest(false)}>{t("Use saved options")}</button>
            </FormActions>
          </>}
        </section>}
      </section>
    </PostBox>}
  </div>;
}
