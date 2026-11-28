import {useEffect, useId, useMemo, useRef, useState} from "react";
import {ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, canonicalJSON, writeJSON} from "./api";
import type {Field, JSONInteger} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {parseFieldValues} from "./field-permissions";
import type {FieldValue} from "./field-permissions";
import {FieldsEditor} from "./fields";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages({
  "Site options":"Параметри сайту",
  "Options pages hold site-wide custom fields for each language. Developers define them with the options command.":"Сторінки параметрів містять загальносайтові додаткові поля для кожної мови. Розробники визначають їх командою options.",
  "Options pages":"Сторінки параметрів",
  "Loading options pages…":"Завантаження сторінок параметрів…",
  "Could not load options pages.":"Не вдалося завантажити сторінки параметрів.",
  "No options pages are configured.":"Сторінки параметрів ще не налаштовано.",
  "More options pages":"Більше сторінок параметрів",
  "Retry":"Спробувати ще раз",
  "Open options page {title}":"Відкрити сторінку параметрів «{title}»",
  "Edition locale":"Мовний код версії",
  "Load locale":"Завантажити мовну версію",
  "Enter a language tag such as en or uk.":"Введіть мовний код, наприклад en або uk.",
  "Options for {locale}":"Параметри для {locale}",
  "Loading option values…":"Завантаження значень параметрів…",
  "Could not load option values.":"Не вдалося завантажити значення параметрів.",
  "Save options":"Зберегти параметри",
  "Options saved.":"Параметри збережено.",
  "Could not save these option values. Check the fields and try again.":"Не вдалося зберегти значення параметрів. Перевірте поля й повторіть спробу.",
  "These options changed elsewhere. Your edits are still here.":"Ці параметри змінено в іншому місці. Ваші правки залишилися.",
  "Review latest saved options":"Переглянути останні збережені параметри",
  "Latest saved options":"Останні збережені параметри",
  "The page fields changed. Use the saved options to continue with the new fields.":"Поля сторінки змінилися. Використайте збережені параметри, щоб продовжити з новими полями.",
  "Saving your edits replaces the latest value set for this locale.":"Збереження правок замінить поточний набір значень для цієї мови.",
  "Keep my edits":"Залишити мої правки",
  "Use saved options":"Використати збережені параметри",
  "Leave this options edition without saving your changes?":"Залишити цю мовну версію параметрів без збереження змін?",
} as const, {pl: {
  "Site options": "Opcje witryny",
  "Keep my edits": "Zachowaj moje zmiany",
  "Retry": "Spróbuj ponownie",
}});

const termMessages = {
  "Field groups":"Групи полів",
  "Loading field groups…":"Завантаження груп полів…",
  "Could not load field groups.":"Не вдалося завантажити групи полів.",
  "No field groups are configured.":"Групи полів ще не налаштовано.",
  "More field groups":"Більше груп полів",
  "Open field group {title}":"Відкрити групу полів «{title}»",
  "Fields for {locale}":"Поля для {locale}",
  "Loading field values…":"Завантаження значень полів…",
  "Could not load field values.":"Не вдалося завантажити значення полів.",
  "Save fields":"Зберегти поля",
  "Fields saved.":"Поля збережено.",
  "Could not save these field values. Check the fields and try again.":"Не вдалося зберегти значення. Перевірте поля й повторіть спробу.",
  "These fields changed elsewhere. Your edits are still here.":"Ці поля змінено в іншому місці. Ваші правки залишилися.",
  "Review latest saved fields":"Переглянути останні збережені поля",
  "Latest saved fields":"Останні збережені поля",
  "The field group changed. Use the saved values to continue with the new fields.":"Група полів змінилася. Використайте збережені значення, щоб продовжити з новими полями.",
  "Use saved fields":"Використати збережені поля",
  "Leave these fields without saving your changes?":"Залишити ці поля без збереження змін?",
  "Private custom fields":"Приватні додаткові поля",
  "These values are saved for this term and locale.":"Ці значення зберігаються для цього терміна й мови.",
  "Private profile fields":"Приватні поля профілю",
  "Fields for {username}":"Поля для {username}",
  "Saving your edits replaces the latest value set for this account.":"Збереження правок замінить поточний набір значень облікового запису.",
} as const;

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
type Edition = {page:Summary & {fields:Field[]}; locale?:string; version:JSONInteger; values:FieldValue[]};
type Notice = keyof typeof messages;
type TermScope = {term_id:string; kind:"category"|"tag"; locale:string};
type EditionProps = {onDirty:(dirty:boolean)=>void; onBusy:(busy:boolean)=>void};
type FieldScope = {
  catalogPath:string;
  editionBase:string;
  locale?:string;
  onDenied?:(error:unknown)=>boolean;
};
const unrestricted:ReadonlySet<string> = new Set();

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

function editionLocale(value: string) {
  try {
    const locale = Intl.getCanonicalLocales(value.trim())[0];
    return locale && locale.length <= 35 ? locale : undefined;
  } catch {
    return undefined;
  }
}

export function SiteOptions(props: EditionProps) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  return <main id="main" className="ps-main ps-site-options" lang={locale}>
    <ScreenHeader title={t("Site options")}>
      <p className="ps-screen-lead">{t("Options pages hold site-wide custom fields for each language. Developers define them with the options command.")}</p>
    </ScreenHeader>
    <div className="ps-site-options-body"><FieldEditions {...props}/></div>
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

function FieldEditions({onDirty,onBusy,scope,disabled}: EditionProps & {scope?:FieldScope; disabled?:boolean}) {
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
  const followup = useRef<AbortController>(null);
  const values = useMemo(()=>parseFieldValues(document),[document]);
  const baseline = useMemo(()=>receipt && canonicalJSON(receipt.values),[receipt]);
  const dirty = baseline !== undefined && !!values && canonicalJSON(values) !== baseline;
  const languageTag = scope ? scope.locale : editionLocale(language);
  const path = selection && (scope?.editionBase ?? "/options") + "/" + encodeURIComponent(selection.key) +
    (selection.locale ? "/" + encodeURIComponent(selection.locale) : "");
  const locked = disabled || saving;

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

  return <>
    <section aria-labelledby={catalogHeading}>
      {scope?.locale ? <h4 id={catalogHeading}>{t("Options pages")}</h4> :
        scope ? <h3 id={catalogHeading}>{t("Options pages")}</h3> : <h2 id={catalogHeading}>{t("Options pages")}</h2>}
      {catalogPending && <p role="status">{t("Loading options pages…")}</p>}
      {catalogProblem && <>
        <p role="alert">{t("Could not load options pages.")}</p>
        <button type="button" onClick={()=>setCatalogRequest({...catalogRequest})}>{t("Retry")}</button>
      </>}
      {!catalogProblem && !catalogPending && catalog?.items.length === 0 && <p>{t("No options pages are configured.")}</p>}
      {!!catalog?.items.length && <ul>{catalog.items.map(item=><li key={item.key}>
        <button type="button" aria-current={selection?.key === item.key ? "page" : undefined}
          disabled={locked || (!scope && !languageTag)} onClick={()=>open(item.key,languageTag)}>
          {t("Open options page {title}",{title:item.title})}
        </button>
      </li>)}</ul>}
      {catalog?.next && !catalogProblem && <button type="button" disabled={catalogPending || locked}
        onClick={()=>setCatalogRequest({after:catalog.next!})}>{t("More options pages")}</button>}
    </section>
    {!scope && (!!catalog?.items.length || selection) && <form className="ps-lookup-form" onSubmit={event=>{event.preventDefault();if (selection && languageTag) open(selection.key,languageTag);}}>
      <label className="ps-locale-field">{t("Edition locale")}
        <input value={language} disabled={saving} aria-invalid={!languageTag} aria-describedby={!languageTag ? langHint : undefined}
          onChange={event=>setLanguage(event.target.value)}/>
      </label>
      <button type="submit" disabled={!selection || !languageTag || languageTag === selection.locale || saving}>{t("Load locale")}</button>
      {!languageTag && <p className="ps-control-note" id={langHint}>{t("Enter a language tag such as en or uk.")}</p>}
    </form>}
    {notice && <p role={notice === "Options saved." ? "status" : "alert"}>{t(notice)}</p>}
    {selection && !receipt && !notice && <p role="status">{t("Loading option values…")}</p>}
    {selection && !receipt && !!notice &&
      <button type="button" onClick={()=>{setNotice(undefined);setAttempt(n=>n+1);}}>{t("Retry")}</button>}
    {receipt && <section aria-label={receipt.page.title}>
      {scope?.locale ? <h4>{receipt.page.title}</h4> : scope ? <h3>{receipt.page.title}</h3> : <h2>{receipt.page.title}</h2>}
      {receipt.locale && <p>{t("Options for {locale}",{locale:receipt.locale})}</p>}
      <form onSubmit={event=>{event.preventDefault();void save();}}>
        <FieldsEditor key={String(receipt.page.version)+":"+receipt.page.key+":"+receipt.locale} fields={receipt.page.fields}
          restricted={unrestricted} restrictedStructure={unrestricted} referenceScope={receipt.page.key+":"+receipt.locale}
          document={document} locale={receipt.locale} disabled={locked} update={setDocument}/>
        <button type="submit" className="ps-primary" disabled={!dirty || locked || conflict}>{t("Save options")}</button>
      </form>
      {conflict && <section aria-label={t("Latest saved options")}>
        <p role="alert">{t("These options changed elsewhere. Your edits are still here.")}</p>
        {!latest ? <button type="button" disabled={checking || locked} onClick={()=>void review()}>{t("Review latest saved options")}</button> : <>
          {scope?.locale ? <h5>{t("Latest saved options")}</h5> : scope ? <h4>{t("Latest saved options")}</h4> : <h3>{t("Latest saved options")}</h3>}
          <p>{t(sameSchema ? "Saving your edits replaces the latest value set for this locale." :
            "The page fields changed. Use the saved options to continue with the new fields.")}</p>
          <FieldsEditor fields={latest.page.fields} restricted={unrestricted} restrictedStructure={unrestricted}
            referenceScope={"latest:"+latest.page.key+":"+latest.locale} document={writeJSON(latest.values)}
            locale={latest.locale} disabled update={()=>{}}/>
          {sameSchema && <button type="button" disabled={locked} onClick={()=>useLatest(true)}>{t("Keep my edits")}</button>}
          <button type="button" disabled={locked} onClick={()=>useLatest(false)}>{t("Use saved options")}</button>
        </>}
      </section>}
    </section>}
  </>;
}
