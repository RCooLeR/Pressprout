import {useEffect, useId, useRef, useState} from "react";
import {api, APIError} from "../../api";
import type {GardenSummary, Session} from "../../api";
import type {ReadingReceipt as Receipt} from "./settings-api";
import {profileFields} from "./settings-api";
import {gardensMessages} from "./gardens-messages";
import {validAddressCode} from "./permalinks";
import {settingsMessages} from "./settings-messages";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {defineMessages, languageName} from "../../desk-language-packs";

const messages = defineMessages("features/settings/reading", [
  "Reading settings",
  "Homepage content",
  "Languages",
  "Site titles and taglines are in General settings.",
  "Posts page for {language}",
  "Posts per page",
  "Syndication feeds",
  "Feed items",
  "Feed content",
  "Links only",
  "Excerpts",
  "Full text",
  "Enter a whole number from 1 to 500.",
  "Find a published page",
  "No matching published pages.",
  "Selected Posts page: {title}",
  "No Posts page assigned.",
  "Clear Posts page",
  "Choose different pages for the homepage and the Posts page, or clear the Posts page.",
  "The saved Posts page is no longer available. Choose another page or clear the selection.",
  "Could not look up the saved Posts page.",
  "Language tag",
  "Add language",
  "Enter a supported language tag, such as en or uk.",
  "This language is already configured.",
  "You can configure up to {limit} languages.",
  "Select a default language",
  "{language} as default",
  "Remove {language}",
  "Homepage for {language}",
  "Latest articles",
  "Published article or page",
  "Find a published article or page",
  "Search published titles",
  "Search",
  "Show more titles",
  "Loading published titles…",
  "No matching published articles or pages.",
  "Choose {title}",
  "Selected homepage: {title}",
  "The saved homepage is no longer available. Choose another page or show the latest articles.",
  "Could not look up the saved homepage.",
  "Could not load published titles.",
  "Loading reading settings…",
  "Could not load reading settings.",
  "Retry",
  "Save reading settings",
  "Reading settings saved.",
  "Reset to defaults",
  "Reading settings changed elsewhere. Your edits are still here.",
  "Review saved settings",
  "Latest saved settings",
  "This language changed elsewhere. Keeping your edits will retain it. Remove it again to confirm deletion.",
  "Keep my changes",
  "Use saved settings",
  "Could not save reading settings. Check that each chosen page is still public.",
  "The default language is served at /. Every other language is served at /<code>/.",
  "Served at {path}",
  "URL address code",
  "Optional short URL prefix instead of /{locale}/. The full tag and former codes redirect (308).",
  "Use lowercase letters, digits, and single hyphens (1 to 32 characters).",
  "This address code is already used by another language.",
  "Former codes redirecting here: {codes}",
]);

// Site titles and taglines share this resource but belong to General settings: a PUT without
// site_title or tagline keeps them, so this screen never sends them.
type LocaleHome = {locale:string; address_code?:string; former_address_codes?:string[]; content_id?:string; posts_page_id?:string};
type Settings = {default_locale:string; locales:LocaleHome[]};
const feedModes = {links:"Links only",excerpt:"Excerpts",full:"Full text"} as const;
type FeedMode = keyof typeof feedModes;
type Draft = Settings & {posts_per_page:string; feed_items:string; feed_content:FeedMode};

type Target = {content_id:string; title:string; path:string};
type Targets = {items:Target[]; next?:string};
type PickerKind = "homepage" | "posts-page";
const endpoint = "/site/reading";
const defaults: Draft = {default_locale:"en", locales:[{locale:"en"}], posts_per_page:"20", feed_items:"20", feed_content:"links"};
const defaultLocaleLimit = 64;
const samePage = (row: LocaleHome) => !!row.content_id && row.content_id === row.posts_page_id;
const cleanCode = (code?: string) => (code ?? "").trim().toLowerCase() || undefined;
const toDraft = ({default_locale, locales, posts_per_page, feed_items, feed_content}: Receipt): Draft =>
  ({default_locale, locales:locales.map(({locale,address_code,former_address_codes,content_id,posts_page_id})=>({
      locale,
      address_code: locale === default_locale ? undefined : cleanCode(address_code),
      former_address_codes: former_address_codes?.length ? [...former_address_codes] : undefined,
      content_id,
      posts_page_id,
    })),
    posts_per_page:String(posts_per_page ?? defaults.posts_per_page),
    feed_items:String(feed_items ?? defaults.feed_items),feed_content:feed_content ?? defaults.feed_content});
const validCount = (value: string) => {
  if (!/^\d+$/.test(value)) return false;
  const n = Number(value);
  return n >= 1 && n <= 500;
};
const fingerprint = (settings: Draft) => JSON.stringify({
  default_locale:settings.default_locale,
  posts_per_page:settings.posts_per_page,
  feed_items:settings.feed_items,
  feed_content:settings.feed_content,
  locales:settings.locales.map(({locale,address_code,content_id,posts_page_id})=>({
      locale,
      address_code: locale === settings.default_locale ? undefined : cleanCode(address_code),
      content_id,
      posts_page_id,
    }))
    .sort((left,right)=>left.locale.localeCompare(right.locale)),
});

function codeProblem(draft: Draft, row: LocaleHome): "Use lowercase letters, digits, and single hyphens (1 to 32 characters)." | "This address code is already used by another language." | undefined {
  if (row.locale === draft.default_locale) return undefined;
  const code = cleanCode(row.address_code);
  if (!code) return undefined;
  if (!validAddressCode(code)) return "Use lowercase letters, digits, and single hyphens (1 to 32 characters).";
  for (const other of draft.locales) {
    if (other.locale === row.locale) continue;
    if (other.locale.toLowerCase() === code || cleanCode(other.address_code) === code) {
      return "This address code is already used by another language.";
    }
  }
  return undefined;
}

function mergeReading(draft: Draft, saved: Receipt, latest: Receipt) {
  const before = toDraft(saved), merged = toDraft(latest);
  for (const key of ["default_locale","posts_per_page","feed_items"] as const) {
    if (draft[key] !== before[key]) merged[key] = draft[key];
  }
  if (draft.feed_content !== before.feed_content) merged.feed_content = draft.feed_content;
  const retained = new Set<string>();
  for (const row of saved.locales) {
    if (draft.locales.some(entry=>entry.locale === row.locale)) continue;
    const remote = latest.locales.find(entry=>entry.locale === row.locale);
    if (!remote) continue;
    if (remote.content_id !== row.content_id || remote.posts_page_id !== row.posts_page_id ||
        cleanCode(remote.address_code) !== cleanCode(row.address_code) ||
        remote.site_title !== row.site_title || remote.tagline !== row.tagline ||
        (latest.default_locale === row.locale && saved.default_locale !== row.locale)) {
      retained.add(row.locale);
    } else {
      merged.locales = merged.locales.filter(entry=>entry.locale !== row.locale);
    }
  }
  for (const row of draft.locales) {
    const prior = before.locales.find(entry=>entry.locale === row.locale);
    const remote = merged.locales.find(entry=>entry.locale === row.locale);
    if (!remote) {
      if (!prior || row.content_id !== prior.content_id || row.posts_page_id !== prior.posts_page_id ||
          cleanCode(row.address_code) !== cleanCode(prior.address_code) ||
          merged.default_locale === row.locale) merged.locales.push(row);
      continue;
    }
    for (const key of ["address_code","content_id","posts_page_id"] as const) {
      if (row[key] !== prior?.[key]) remote[key] = row[key];
    }
  }
  return {merged, retained};
}

function canonicalTag(raw: string) {
  try { return Intl.getCanonicalLocales(raw.trim())[0] ?? ""; }
  catch { return ""; }
}

export function Reading({session,garden,onDirty,onBusy,refreshSession}: {session?: Session; garden?: GardenSummary; onDirty:(value:boolean)=>void; onBusy:(value:boolean)=>void; refreshSession?: () => Promise<void>}) {
  const t = useMessages(messages);
  const localeLimit = session?.limits?.max_site_locales ?? defaultLocaleLimit;
  const tg = useMessages(gardensMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const gardenKey = garden && !garden.main ? garden.key : "";
  const readingEndpoint = gardenKey ? `${endpoint}?garden=${encodeURIComponent(gardenKey)}` : endpoint;
  const radio = useId();
  const feedHelp = useId();
  const [saved, setSaved] = useState<Receipt>();
  const [draft, setDraft] = useState<Draft>();
  const [tag, setTag] = useState("");
  const [tagProblem, setTagProblem] = useState<keyof typeof messages>();
  const [notice, setNotice] = useState<keyof typeof messages>();
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [latest, setLatest] = useState<Receipt>();
  const actionController = useRef<AbortController | undefined>(undefined);
  const reviewDraft = draft && saved && latest ? mergeReading(draft,saved,latest) : undefined;
  const profileLabel = useMessages(settingsMessages);
  const dirty = !!draft && !!saved && fingerprint(draft) !== fingerprint(toDraft(saved));
  const pageSizeValid = !!draft && validCount(draft.posts_per_page);
  const feedSizeValid = !!draft && validCount(draft.feed_items);
  const complete = draft && draft.locales.length <= localeLimit &&
    draft.locales.every(entry => entry.content_id !== "" && !samePage(entry) && !codeProblem(draft, entry));

  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => onBusy(pending), [pending, onBusy]);
  useEffect(() => {
    actionController.current?.abort();
    const controller = new AbortController();
    setPending(false);
    setNotice(undefined);
    setTag("");
    setTagProblem(undefined);
    setSaved(undefined);
    setDraft(undefined);
    setConflict(false);
    setLatest(undefined);
    api<Receipt>(readingEndpoint, "GET", undefined, undefined, controller.signal).then(value=>{
      setSaved(value);
      setDraft(toDraft(value));
    }).catch(()=>{
      if (!controller.signal.aborted) setNotice("Could not load reading settings.");
    });
    return ()=>{ controller.abort(); actionController.current?.abort(); };
  }, [attempt, readingEndpoint]);

  function add() {
    if (!draft || pending || draft.locales.length >= localeLimit) return;
    const language = canonicalTag(tag);
    if (!language || language.length > 35) {setTagProblem("Enter a supported language tag, such as en or uk."); return;}
    if (draft.locales.some(row=>row.locale.toLowerCase() === language.toLowerCase())) {setTagProblem("This language is already configured."); return;}
    setDraft({...draft, locales:[...draft.locales,{locale:language}]});
    setTag("");
    setTagProblem(undefined);
  }

  function remove(language: string) {
    if (!draft || draft.locales.length <= 1) return;
    const locales = draft.locales.filter(row=>row.locale !== language);
    setDraft({...draft,default_locale:draft.default_locale === language ? locales[0].locale : draft.default_locale, locales});
  }

  function editLocale(language: string, updates: Partial<LocaleHome>) {
    setDraft(previous=>previous && {...previous,locales:previous.locales.map(entry=>
      entry.locale === language ? {...entry,...updates} : entry)});
  }

  async function save() {
    if (!draft || !saved || !dirty || !complete || !pageSizeValid || !feedSizeValid || pending || conflict) return;
    actionController.current?.abort();
    const controller = new AbortController();
    actionController.current = controller;
    setPending(true);
    setNotice(undefined);
    try {
      const savedLocales = new Map(saved.locales.map(entry=>[entry.locale,entry]));
      const baseline = toDraft(saved);
      const receipt = await api<Receipt>(readingEndpoint,"PUT",{default_locale:draft.default_locale,
        posts_per_page:Number(draft.posts_per_page),
        feed_items:draft.feed_items === baseline.feed_items ? undefined : Number(draft.feed_items),
        feed_content:draft.feed_content === baseline.feed_content ? undefined : draft.feed_content,
        locales:draft.locales.map(({locale,address_code,content_id,posts_page_id})=>{
          const prior = savedLocales.get(locale);
          const nextCode = locale === draft.default_locale ? "" : (cleanCode(address_code) ?? "");
          const priorCode = cleanCode(prior?.address_code) ?? "";
          return {
            locale,
            address_code: nextCode === priorCode ? undefined : nextCode,
            content_id,
            posts_page_id:posts_page_id === prior?.posts_page_id ? undefined : posts_page_id ?? null,
          };
        })},saved.version,controller.signal);
      if (controller.signal.aborted) return;
      setSaved(receipt);
      setDraft(toDraft(receipt));
      setNotice("Reading settings saved.");
      await refreshSession?.().catch(() => {});
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice("Could not save reading settings. Check that each chosen page is still public.");
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  async function review() {
    actionController.current?.abort();
    const controller = new AbortController();
    actionController.current = controller;
    setPending(true);
    setNotice(undefined);
    try {
      const value = await api<Receipt>(readingEndpoint,"GET",undefined,undefined,controller.signal);
      if (!controller.signal.aborted) setLatest(value);
    } catch {
      if (!controller.signal.aborted) setNotice("Could not load reading settings.");
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  function reconcile(useSaved: boolean) {
    if (!latest || !reviewDraft) return;
    setSaved(latest);
    setDraft(useSaved ? toDraft(latest) : reviewDraft.merged);
    setLatest(undefined);
    setConflict(false);
  }

  const saved_ = notice === "Reading settings saved.";
  return <main id="main" className="ps-main ps-reading" lang={locale}>
    <ScreenHeader title={t("Reading settings")}>
      {notice && <Notice tone={saved_ ? "success" : "error"} dismissLabel={labels.dismiss}
        onDismiss={saved_ ? () => setNotice(undefined) : undefined}>{t(notice)}</Notice>}
    </ScreenHeader>
    {garden && !garden.main && <Notice tone="info">{tg("Viewing Reading settings for garden: {name}", {name: garden.name})}</Notice>}
    {!draft && (!notice ? <p role="status">{t("Loading reading settings…")}</p> :
      <button type="button" className="rc-button" onClick={()=>{setNotice(undefined);setAttempt(value=>value+1);}}>{t("Retry")}</button>)}
    {draft && <form className="ps-reading-form" onSubmit={event=>{event.preventDefault();void save();}}>
      <FormTable>
        <FormTableRow label={t("Posts per page")}
          error={pageSizeValid ? undefined : <span role="status">{t("Enter a whole number from 1 to 500.")}</span>}>
          {control => <input {...control} className="form-control ps-reading-number" type="text" inputMode="numeric" value={draft.posts_per_page}
            disabled={pending} onChange={event=>setDraft({...draft,posts_per_page:event.target.value})}/>}
        </FormTableRow>
        <FormTableRow group label={t("Syndication feeds")} disabled={pending}>
          {() => <div className="ps-reading-feeds">
            <label>{t("Feed items")}
              <input className="form-control ps-reading-number" type="text" inputMode="numeric" value={draft.feed_items} aria-invalid={!feedSizeValid}
                aria-describedby={feedSizeValid ? undefined : feedHelp}
                onChange={event=>setDraft({...draft,feed_items:event.target.value})}/>
            </label>
            {!feedSizeValid && <p id={feedHelp} role="status">{t("Enter a whole number from 1 to 500.")}</p>}
            <label>{t("Feed content")}
              <select className="form-select" aria-label={t("Feed content")} value={draft.feed_content}
                onChange={event=>{
                  const value = event.target.value;
                  if (Object.hasOwn(feedModes,value)) setDraft({...draft,feed_content:value as FeedMode});
                }}>
                <option value="links">{t(feedModes.links)}</option>
                <option value="excerpt">{t(feedModes.excerpt)}</option>
                <option value="full">{t(feedModes.full)}</option>
              </select>
            </label>
          </div>}
        </FormTableRow>
        <FormTableRow group label={t("Select a default language")} disabled={pending} className="ps-reading-default"
          description={t("The default language is served at /. Every other language is served at /<code>/.")}>
          {() => draft.locales.map(row=><label className="ps-checkbox" key={row.locale}>
            <input type="radio" name={radio} value={row.locale} checked={draft.default_locale === row.locale}
              onChange={()=>setDraft({...draft,default_locale:row.locale,locales:draft.locales.map(entry=>
                entry.locale === row.locale ? {...entry,address_code:undefined} : entry)})}/>
            {t("{language} as default",{language:row.locale})}
          </label>)}
        </FormTableRow>
        <FormTableRow group label={t("Languages")}
          description={<a href={deskHref("settings/languages")}>{profileLabel("Manage languages, URL codes, and site titles in Languages settings.")}</a>}>
          {() => <div className="ps-reading-locales">
            {draft.locales.map(row=>{
              const codeErr = codeProblem(draft, row);
              const gardenBase = garden && !garden.main && garden.full_address ? garden.full_address.replace(/\/+$/, "") : "";
              const served = row.locale === draft.default_locale
                ? (gardenBase ? `${gardenBase}/` : "/")
                : `${gardenBase}/${cleanCode(row.address_code) || row.locale}/`;
              return <div className="ps-reading-locale card" key={row.locale}>
              <p className="ps-reading-locale-name"><strong lang={row.locale}>{languageName(row.locale)}</strong> <code>{row.locale}</code>
                <br/><span className="ps-muted">{t("Served at {path}",{path:served})}</span></p>
              {row.locale !== draft.default_locale && <div className="ps-reading-address-code">
                <label>{t("URL address code")}
                  <input className="form-control" value={row.address_code ?? ""} placeholder={row.locale} maxLength={32} spellCheck={false}
                    disabled={pending} aria-invalid={!!codeErr}
                    onChange={event=>editLocale(row.locale,{address_code:event.target.value.trim().toLowerCase() || undefined})}/>
                </label>
                <p className="ps-muted">{t("Optional short URL prefix instead of /{locale}/. The full tag and former codes redirect (308).",{locale:row.locale})}</p>
                {codeErr && <p role="alert">{t(codeErr)}</p>}
                {!!row.former_address_codes?.length && <p className="ps-muted">{t("Former codes redirecting here: {codes}",{codes:row.former_address_codes.map(c=>`/${c}/`).join(", ")})}</p>}
              </div>}
              <fieldset disabled={pending}>
                <legend>{t("Homepage for {language}",{language:row.locale})}</legend>
                <label>{t("Homepage content")}
                  <select className="form-select" aria-label={t("Homepage content")} value={row.content_id === undefined ? "latest" : "static"}
                    onChange={event=>editLocale(row.locale,{content_id:event.target.value === "latest" ? undefined : ""})}>
                    <option value="latest">{t("Latest articles")}</option>
                    <option value="static">{t("Published article or page")}</option>
                  </select>
                </label>
                {row.content_id !== undefined && <Picker kind="homepage" gardenKey={gardenKey} language={row.locale} selected={row.content_id}
                  choose={target=>editLocale(row.locale,{content_id:target.content_id})}/>}
              </fieldset>
              <fieldset disabled={pending}>
                <legend>{t("Posts page for {language}",{language:row.locale})}</legend>
                <Picker kind="posts-page" gardenKey={gardenKey} language={row.locale} selected={row.posts_page_id}
                  choose={target=>editLocale(row.locale,{posts_page_id:target.content_id})}/>
                {samePage(row) && <p role="alert">{t("Choose different pages for the homepage and the Posts page, or clear the Posts page.")}</p>}
                {row.posts_page_id && <button type="button" className="rc-button" onClick={()=>editLocale(row.locale,{posts_page_id:undefined})}>{t("Clear Posts page")}</button>}
              </fieldset>
              <div><button type="button" className="rc-button" disabled={pending || draft.locales.length <= 1} onClick={()=>remove(row.locale)}>{t("Remove {language}",{language:row.locale})}</button></div>
            </div>;
            })}
          </div>}
        </FormTableRow>
        <FormTableRow label={t("Language tag")}
          description={draft.locales.length >= localeLimit ? t("You can configure up to {limit} languages.", {limit: localeLimit}) : undefined}
          error={tagProblem ? <span role="alert">{t(tagProblem)}</span> : undefined}>
          {control => <div className="ps-reading-add">
            <input {...control} className="form-control" value={tag} disabled={pending || draft.locales.length >= localeLimit} maxLength={35}
              onChange={event=>{setTag(event.target.value);setTagProblem(undefined);}}
              onKeyDown={event=>{if(event.key === "Enter"){event.preventDefault();add();}}}/>
            <button type="button" className="rc-button" disabled={pending || !tag.trim() || draft.locales.length >= localeLimit} onClick={add}>{t("Add language")}</button>
          </div>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty || !complete || !pageSizeValid || !feedSizeValid || conflict}>{t("Save reading settings")}</button>
        <button type="button" className="rc-button" disabled={pending || fingerprint(defaults) === fingerprint(draft)}
          onClick={()=>setDraft(defaults)}>{t("Reset to defaults")}</button>
      </FormActions>
    </form>}
    {conflict && <Notice tone="warning">
      <p>{t("Reading settings changed elsewhere. Your edits are still here.")}</p>
      {!latest && <button type="button" className="rc-button" disabled={pending} onClick={()=>void review()}>{t("Review saved settings")}</button>}
    </Notice>}
    {conflict && latest && <PostBox title={t("Latest saved settings")} className="ps-reading-latest">
      <p>{t("Posts per page")} {latest.posts_per_page ?? defaults.posts_per_page}</p>
      <p>{t("Feed items")} {latest.feed_items ?? defaults.feed_items} · {t(feedModes[latest.feed_content ?? defaults.feed_content])}</p>
      <ul>{latest.locales.map(row=><li key={row.locale}>
        {row.locale === latest.default_locale ? t("{language} as default",{language:row.locale}) : row.locale}
        {profileFields.map(field=>row[field.key] && <p key={field.key}>{profileLabel(field.label)} <bdi lang={row.locale}>{row[field.key]}</bdi></p>)}
        {reviewDraft?.retained.has(row.locale) && <p role="alert">{t("This language changed elsewhere. Keeping your edits will retain it. Remove it again to confirm deletion.")}</p>}
        <SavedTarget kind="homepage" gardenKey={gardenKey} language={row.locale} selected={row.content_id}/>
        <SavedTarget kind="posts-page" gardenKey={gardenKey} language={row.locale} selected={row.posts_page_id}/>
      </li>)}</ul>
      <div className="ps-actions">
        <button type="button" className="ps-primary btn btn-primary" onClick={()=>reconcile(false)}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={()=>reconcile(true)}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}

function targetURL(language: string, kind: PickerKind, params: Record<string,string>, gardenKey = "") {
  const query = new URLSearchParams({locale:language,...params});
  if (kind === "posts-page") query.set("kind",kind);
  if (gardenKey) query.set("garden",gardenKey);
  return `${endpoint}/targets?${query}`;
}

function SavedTarget({kind,gardenKey = "",language,selected}: {kind:PickerKind;gardenKey?:string;language:string;selected?:string}) {
  const t = useMessages(messages);
  const home = kind === "homepage";
  const [value,setValue] = useState<{id:string;gardenKey:string;target?:Target;failed?:boolean}>();
  useEffect(()=>{
    if (!selected) return;
    const controller = new AbortController();
    api<Targets>(targetURL(language,kind,{content_id:selected},gardenKey),"GET",undefined,undefined,controller.signal).then(result=>{
      setValue({id:selected,gardenKey,target:result.items[0]});
    }).catch(()=>{
      if (!controller.signal.aborted) setValue({id:selected,gardenKey,failed:true});
    });
    return ()=>controller.abort();
  },[kind,gardenKey,language,selected]);
  if (selected === undefined) return <p>{t(home ? "Latest articles" : "No Posts page assigned.")}</p>;
  if (!selected || value?.id !== selected || value?.gardenKey !== gardenKey) return null;
  if (value.failed) return <p role="status">{t(home ? "Could not look up the saved homepage." : "Could not look up the saved Posts page.")}</p>;
  if (!value.target) return <p role="status">{t(home ? "The saved homepage is no longer available. Choose another page or show the latest articles." :
    "The saved Posts page is no longer available. Choose another page or clear the selection.")}</p>;
  return <p>{t(home ? "Selected homepage: {title}" : "Selected Posts page: {title}",{title:value.target.title})} <bdi>{value.target.path}</bdi></p>;
}

function Picker({kind,gardenKey = "",language,selected,choose}: {kind:PickerKind;gardenKey?:string;language:string;selected?:string;choose:(target:Target)=>void}) {
  const t = useMessages(messages);
  const [open,setOpen] = useState(false);
  const [term,setTerm] = useState("");
  const [applied,setApplied] = useState("");
  const [results,setResults] = useState<Targets>();
  const [pending,setPending] = useState(false);
  const [failed,setFailed] = useState(false);
  const active = useRef<AbortController | undefined>(undefined);
  useEffect(()=>()=>active.current?.abort(),[]);

  async function load(query: string, after?: string) {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    setFailed(false);
    if (!after) {setResults(undefined);setApplied(query);}
    try {
      const page = await api<Targets>(targetURL(language,kind,{...(query ? {q:query} : {}),...(after ? {after} : {})},gardenKey),
        "GET",undefined,undefined,controller.signal);
      if (!controller.signal.aborted) setResults(previous=>after && previous ? {...page,items:[...previous.items,...page.items]} : page);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  return <>
    <SavedTarget kind={kind} gardenKey={gardenKey} language={language} selected={selected}/>
    <details open={open} onToggle={event=>{
      const expanded=event.currentTarget.open;
      setOpen(expanded);
      if (expanded && !results && !pending && !failed) void load("");
    }}>
      <summary>{t(kind === "homepage" ? "Find a published article or page" : "Find a published page")}</summary>
      <div style={{display: "flex", gap: "0.5rem", alignItems: "flex-end", flexWrap: "wrap", marginTop: "0.5rem"}}>
        <label style={{flex: "1 1 12rem"}}>{t("Search published titles")}<input className="form-control" value={term} lang={language} maxLength={256} onChange={event=>setTerm(event.target.value)}
          onKeyDown={event=>{if(event.key === "Enter"){event.preventDefault();void load(term.trim());}}}/></label>
        <button type="button" className="rc-button" disabled={pending} onClick={()=>void load(term.trim())}>{t("Search")}</button>
      </div>
      {pending && <p role="status">{t("Loading published titles…")}</p>}
      {failed && <p role="alert">{t("Could not load published titles.")}</p>}
      {results && (results.items.length ? <ul className="ps-reading-results">{results.items.map(target=><li key={target.content_id}>
        <span lang={language}>{target.title}</span> <bdi className="ps-muted">{target.path}</bdi>{" "}
        <button type="button" className="rc-button" disabled={selected === target.content_id}
          aria-label={t("Choose {title}",{title:target.title})}
          onClick={()=>{choose(target);setOpen(false);}}>{t("Choose {title}",{title:target.title})}</button>
      </li>)}</ul> : <p role="status">{t(kind === "homepage" ? "No matching published articles or pages." : "No matching published pages.")}</p>)}
      {results?.next && <button type="button" className="rc-button" disabled={pending} onClick={()=>void load(applied,results.next)}>{t("Show more titles")}</button>}
    </details>
  </>;
}
