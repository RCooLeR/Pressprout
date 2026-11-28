import {useEffect, useId, useRef, useState} from "react";
import {api, APIError} from "./api";
import type {JSONInteger} from "./api";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "./desk-language";
import {useAdminPatternLabels} from "./desk/admin-pattern-labels";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages({
  "Reading settings":"Налаштування читання",
  "Homepage content":"Вміст головної сторінки",
  "Languages":"Мови",
  "Site profile for {language}":"Профіль сайту для {language}",
  "Site title":"Назва сайту",
  "Tagline":"Слоган",
  "Enter up to {limit} characters.":"Введіть не більше {limit} символів.",
  "Enter text on one line or leave this field empty.":"Введіть текст в один рядок або залиште поле порожнім.",
  "Posts page for {language}":"Сторінка дописів для {language}",
  "Posts per page":"Дописів на сторінці",
  "Syndication feeds":"Стрічки RSS та Atom",
  "Feed items":"Записів у стрічці",
  "Feed content":"Вміст стрічки",
  "Links only":"Лише посилання",
  "Excerpts":"Уривки",
  "Full text":"Повний текст",
  "Enter a whole number from 1 to 100.":"Введіть ціле число від 1 до 100.",
  "Find a published page":"Знайти опубліковану сторінку",
  "No matching published pages.":"Відповідних опублікованих сторінок немає.",
  "Selected Posts page: {title}":"Вибрана сторінка дописів: {title}",
  "No Posts page assigned.":"Сторінку дописів не призначено.",
  "Clear Posts page":"Скасувати призначення сторінки дописів",
  "The saved Posts page is no longer available. Choose another page or clear the selection.":"Збережена сторінка дописів більше недоступна. Виберіть іншу сторінку або скасуйте призначення.",
  "Could not look up the saved Posts page.":"Не вдалося знайти збережену сторінку дописів.",
  "Language tag":"Мовний код",
  "Add language":"Додати мову",
  "Enter a supported language tag, such as en or uk.":"Введіть підтримуваний мовний код, наприклад en або uk.",
  "This language is already configured.":"Цю мову вже налаштовано.",
  "You can configure up to 32 languages.":"Можна налаштувати до 32 мов.",
  "Select a default language":"Вибрати типову мову",
  "{language} as default":"{language} як типова мова",
  "Remove {language}":"Вилучити {language}",
  "Homepage for {language}":"Головна сторінка для {language}",
  "Latest articles":"Останні статті",
  "Published article or page":"Опублікована стаття або сторінка",
  "Find a published article or page":"Знайти опубліковану статтю або сторінку",
  "Search published titles":"Шукати за опублікованими назвами",
  "Search":"Шукати",
  "Show more titles":"Показати більше назв",
  "Loading published titles…":"Завантаження опублікованих назв…",
  "No matching published articles or pages.":"Відповідних опублікованих статей чи сторінок немає.",
  "Choose {title}":"Вибрати «{title}»",
  "Selected homepage: {title}":"Вибрана головна сторінка: {title}",
  "The saved homepage is no longer available. Choose another page or show the latest articles.":"Збережена головна сторінка більше недоступна. Виберіть іншу сторінку або показуйте останні статті.",
  "Could not look up the saved homepage.":"Не вдалося знайти збережену головну сторінку.",
  "Could not load published titles.":"Не вдалося завантажити опубліковані назви.",
  "Loading reading settings…":"Завантаження налаштувань читання…",
  "Could not load reading settings.":"Не вдалося завантажити налаштування читання.",
  "Retry":"Спробувати ще раз",
  "Save reading settings":"Зберегти налаштування читання",
  "Reading settings saved.":"Налаштування читання збережено.",
  "Reset to defaults":"Повернути типові налаштування",
  "Reading settings changed elsewhere. Your edits are still here.":"Налаштування читання змінено в іншому місці. Ваші правки залишилися.",
  "Review saved settings":"Переглянути збережені налаштування",
  "Latest saved settings":"Останні збережені налаштування",
  "Keep my changes":"Залишити мої зміни",
  "Use saved settings":"Використати збережені налаштування",
  "Could not save reading settings. Check that each chosen page is still public.":"Не вдалося зберегти налаштування читання. Перевірте, чи всі вибрані сторінки досі публічні.",
} as const, {pl: {
  "Reading settings": "Ustawienia czytania",
  "Search": "Szukaj",
  "Retry": "Spróbuj ponownie",
}});

const profileFields = [
  {key:"site_title", label:"Site title", limit:120},
  {key:"tagline", label:"Tagline", limit:280},
] as const;
type ProfileField = typeof profileFields[number];
type LocaleHome = Partial<Record<ProfileField["key"], string>> & {locale:string; content_id?:string; posts_page_id?:string};
type Settings = {default_locale:string; locales:LocaleHome[]};
const feedModes = {links:"Links only",excerpt:"Excerpts",full:"Full text"} as const;
type FeedMode = keyof typeof feedModes;
type Draft = Settings & {posts_per_page:string; feed_items:string; feed_content:FeedMode};
type Receipt = Settings & {version:JSONInteger; posts_per_page:number; feed_items?:number; feed_content?:FeedMode};
type Target = {content_id:string; title:string; path:string};
type Targets = {items:Target[]; next?:string};
type PickerKind = "homepage" | "posts-page";
const endpoint = "/site/reading";
const defaults: Draft = {default_locale:"en", locales:[{locale:"en"}], posts_per_page:"20", feed_items:"20", feed_content:"links"};
const localeLimit = 32;
const toDraft = ({default_locale, locales, posts_per_page, feed_items, feed_content}: Receipt): Draft =>
  ({default_locale, locales, posts_per_page:String(posts_per_page ?? defaults.posts_per_page),
    feed_items:String(feed_items ?? defaults.feed_items),feed_content:feed_content ?? defaults.feed_content});
const validCount = (value: string) => /^(?:[1-9][0-9]?|100)$/.test(value);
const fingerprint = (settings: Draft) => JSON.stringify({
  default_locale:settings.default_locale,
  posts_per_page:settings.posts_per_page,
  feed_items:settings.feed_items,
  feed_content:settings.feed_content,
  locales:settings.locales.map(({locale,content_id,posts_page_id,site_title,tagline})=>
    ({locale,content_id,posts_page_id,site_title:site_title ?? "",tagline:tagline ?? ""}))
    .sort((left,right)=>left.locale.localeCompare(right.locale)),
});
const profileLengthValid = (value: string, limit: number) => Array.from(value).length <= limit;
const profileTextValid = (value: string) => value === "" ||
  (/[^\p{White_Space}]/u.test(value) && !/[\p{Cc}\p{Cs}\u2028\u2029\ufffe\uffff]/u.test(value));
const profileChange = (value?: string, prior?: string) => (value ?? "") === (prior ?? "") ? undefined : value ?? "";

function canonicalTag(raw: string) {
  try { return Intl.getCanonicalLocales(raw.trim())[0] ?? ""; }
  catch { return ""; }
}

export function Reading({onDirty,onBusy}: {onDirty:(value:boolean)=>void; onBusy:(value:boolean)=>void}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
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
  const dirty = !!draft && !!saved && fingerprint(draft) !== fingerprint(toDraft(saved));
  const pageSizeValid = !!draft && validCount(draft.posts_per_page);
  const feedSizeValid = !!draft && validCount(draft.feed_items);
  const profilesValid = draft?.locales.every(entry=>profileFields.every(field=>{
    const value = entry[field.key] ?? "";
    return profileLengthValid(value,field.limit) && profileTextValid(value);
  }));
  const complete = draft?.locales.every(entry => entry.content_id !== "");

  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => onBusy(pending), [pending, onBusy]);
  useEffect(() => {
    const controller = new AbortController();
    api<Receipt>(endpoint, "GET", undefined, undefined, controller.signal).then(value=>{
      setSaved(value);
      setDraft(toDraft(value));
    }).catch(()=>{
      if (!controller.signal.aborted) setNotice("Could not load reading settings.");
    });
    return ()=>controller.abort();
  }, [attempt]);

  function add() {
    if (!draft || pending || draft.locales.length >= localeLimit) return;
    const language = canonicalTag(tag);
    if (!language || language.length > 35) {setTagProblem("Enter a supported language tag, such as en or uk."); return;}
    if (draft.locales.some(row=>row.locale.toLowerCase() === language.toLowerCase())) {setTagProblem("This language is already configured."); return;}
    const previous = saved?.locales.find(entry=>entry.locale === language);
    setDraft({...draft, locales:[...draft.locales,{locale:language,site_title:previous?.site_title,tagline:previous?.tagline}]});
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
    if (!draft || !saved || !dirty || !complete || !pageSizeValid || !feedSizeValid || !profilesValid || pending || conflict) return;
    setPending(true);
    setNotice(undefined);
    try {
      const savedLocales = new Map(saved.locales.map(entry=>[entry.locale,entry]));
      const baseline = toDraft(saved);
      const receipt = await api<Receipt>(endpoint,"PUT",{default_locale:draft.default_locale,
        posts_per_page:Number(draft.posts_per_page),
        feed_items:draft.feed_items === baseline.feed_items ? undefined : Number(draft.feed_items),
        feed_content:draft.feed_content === baseline.feed_content ? undefined : draft.feed_content,
        locales:draft.locales.map(({locale,content_id,posts_page_id,site_title,tagline})=>{
          const prior = savedLocales.get(locale);
          return {locale,content_id,
            posts_page_id:posts_page_id === prior?.posts_page_id ? undefined : posts_page_id ?? null,
            site_title:profileChange(site_title,prior?.site_title),tagline:profileChange(tagline,prior?.tagline)};
        })},saved.version);
      setSaved(receipt);
      setDraft(toDraft(receipt));
      setNotice("Reading settings saved.");
    } catch (error) {
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice("Could not save reading settings. Check that each chosen page is still public.");
    } finally {setPending(false);}
  }

  async function review() {
    setPending(true);
    setNotice(undefined);
    try {setLatest(await api<Receipt>(endpoint));}
    catch {setNotice("Could not load reading settings.");}
    finally {setPending(false);}
  }

  function reconcile(useSaved: boolean) {
    if (!latest) return;
    setSaved(latest);
    if (useSaved) setDraft(toDraft(latest));
    else setDraft(previous=>previous && {...previous,locales:previous.locales.map(row=>{
      const baseline = saved?.locales.find(entry=>entry.locale === row.locale);
      const current = latest.locales.find(entry=>entry.locale === row.locale);
      return {...row,site_title:profileChange(row.site_title,baseline?.site_title) ?? current?.site_title,
        tagline:profileChange(row.tagline,baseline?.tagline) ?? current?.tagline};
    })});
    setLatest(undefined);
    setConflict(false);
  }

  const saved_ = notice === "Reading settings saved.";
  return <main id="main" className="ps-main ps-reading" lang={locale}>
    <ScreenHeader title={t("Reading settings")}>
      {notice && <Notice tone={saved_ ? "success" : "error"} dismissLabel={labels.dismiss}
        onDismiss={saved_ ? () => setNotice(undefined) : undefined}>{t(notice)}</Notice>}
    </ScreenHeader>
    {!draft && (!notice ? <p role="status">{t("Loading reading settings…")}</p> :
      <button type="button" className="rc-button" onClick={()=>{setNotice(undefined);setAttempt(value=>value+1);}}>{t("Retry")}</button>)}
    {draft && <form className="ps-reading-form" onSubmit={event=>{event.preventDefault();void save();}}>
      <FormTable>
        <FormTableRow label={t("Posts per page")}
          error={pageSizeValid ? undefined : <span role="status">{t("Enter a whole number from 1 to 100.")}</span>}>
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
            {!feedSizeValid && <p id={feedHelp} role="status">{t("Enter a whole number from 1 to 100.")}</p>}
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
        <FormTableRow group label={t("Select a default language")} disabled={pending} className="ps-reading-default">
          {() => draft.locales.map(row=><label className="ps-checkbox" key={row.locale}>
            <input type="radio" name={radio} value={row.locale} checked={draft.default_locale === row.locale}
              onChange={()=>setDraft({...draft,default_locale:row.locale})}/>
            {t("{language} as default",{language:row.locale})}
          </label>)}
        </FormTableRow>
        <FormTableRow group label={t("Languages")}>
          {() => <div className="ps-reading-locales">
            {draft.locales.map(row=><div className="ps-reading-locale card" key={row.locale}>
              <fieldset className="ps-reading-profile" disabled={pending}>
                <legend>{t("Site profile for {language}",{language:row.locale})}</legend>
                {profileFields.map(field=><ProfileInput key={field.key} field={field} language={row.locale}
                  value={row[field.key] ?? ""} onChange={value=>editLocale(row.locale,{[field.key]:value})}/>)}
              </fieldset>
              <fieldset disabled={pending}>
                <legend>{t("Homepage for {language}",{language:row.locale})}</legend>
                <label>{t("Homepage content")}
                  <select className="form-select" aria-label={t("Homepage content")} value={row.content_id === undefined ? "latest" : "static"}
                    onChange={event=>editLocale(row.locale,{content_id:event.target.value === "latest" ? undefined : ""})}>
                    <option value="latest">{t("Latest articles")}</option>
                    <option value="static">{t("Published article or page")}</option>
                  </select>
                </label>
                {row.content_id !== undefined && <Picker kind="homepage" language={row.locale} selected={row.content_id}
                  choose={target=>editLocale(row.locale,{content_id:target.content_id})}/>}
              </fieldset>
              <fieldset disabled={pending}>
                <legend>{t("Posts page for {language}",{language:row.locale})}</legend>
                <Picker kind="posts-page" language={row.locale} selected={row.posts_page_id}
                  choose={target=>editLocale(row.locale,{posts_page_id:target.content_id})}/>
                {row.posts_page_id && <button type="button" onClick={()=>editLocale(row.locale,{posts_page_id:undefined})}>{t("Clear Posts page")}</button>}
              </fieldset>
              <button type="button" disabled={pending || draft.locales.length <= 1} onClick={()=>remove(row.locale)}>{t("Remove {language}",{language:row.locale})}</button>
            </div>)}
          </div>}
        </FormTableRow>
        <FormTableRow label={t("Language tag")}
          description={draft.locales.length >= localeLimit ? t("You can configure up to 32 languages.") : undefined}
          error={tagProblem ? <span role="alert">{t(tagProblem)}</span> : undefined}>
          {control => <div className="ps-reading-add">
            <input {...control} className="form-control" value={tag} disabled={pending || draft.locales.length >= localeLimit} maxLength={35}
              onChange={event=>{setTag(event.target.value);setTagProblem(undefined);}}
              onKeyDown={event=>{if(event.key === "Enter"){event.preventDefault();add();}}}/>
            <button type="button" disabled={pending || !tag.trim() || draft.locales.length >= localeLimit} onClick={add}>{t("Add language")}</button>
          </div>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty || !complete || !pageSizeValid || !feedSizeValid || !profilesValid || conflict}>{t("Save reading settings")}</button>
        <button type="button" disabled={pending || fingerprint(defaults) === fingerprint(draft)}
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
        {profileFields.map(field=>row[field.key] && <p key={field.key}>{t(field.label)} <bdi lang={row.locale}>{row[field.key]}</bdi></p>)}
        <SavedTarget kind="homepage" language={row.locale} selected={row.content_id}/>
        <SavedTarget kind="posts-page" language={row.locale} selected={row.posts_page_id}/>
      </li>)}</ul>
      <div className="ps-actions">
        <button type="button" onClick={()=>reconcile(false)}>{t("Keep my changes")}</button>
        <button type="button" onClick={()=>reconcile(true)}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
  </main>;
}

function ProfileInput({field,language,value,onChange}: {field:ProfileField;language:string;value:string;onChange:(value:string)=>void}) {
  const t = useMessages(messages);
  const help = useId();
  const lengthValid = profileLengthValid(value,field.limit);
  const textValid = profileTextValid(value);
  const valid = lengthValid && textValid;
  return <div className="ps-reading-profile-field">
    <label>{t(field.label)}
      <input className="form-control" type="text" value={value} lang={language} aria-invalid={!valid} aria-describedby={help}
        onChange={event=>onChange(event.target.value)}/>
    </label>
    <p id={help} role={valid ? undefined : "status"}>{lengthValid && !textValid ?
      t("Enter text on one line or leave this field empty.") : t("Enter up to {limit} characters.",{limit:String(field.limit)})}</p>
  </div>;
}

function targetURL(language: string, kind: PickerKind, params: Record<string,string>) {
  const query = new URLSearchParams({locale:language,...params});
  if (kind === "posts-page") query.set("kind",kind);
  return `${endpoint}/targets?${query}`;
}

function SavedTarget({kind,language,selected}: {kind:PickerKind;language:string;selected?:string}) {
  const t = useMessages(messages);
  const home = kind === "homepage";
  const [value,setValue] = useState<{id:string;target?:Target;failed?:boolean}>();
  useEffect(()=>{
    if (!selected) return;
    const controller = new AbortController();
    api<Targets>(targetURL(language,kind,{content_id:selected}),"GET",undefined,undefined,controller.signal).then(result=>{
      setValue({id:selected,target:result.items[0]});
    }).catch(()=>{
      if (!controller.signal.aborted) setValue({id:selected,failed:true});
    });
    return ()=>controller.abort();
  },[kind,language,selected]);
  if (selected === undefined) return <p>{t(home ? "Latest articles" : "No Posts page assigned.")}</p>;
  if (!selected || value?.id !== selected) return null;
  if (value.failed) return <p role="status">{t(home ? "Could not look up the saved homepage." : "Could not look up the saved Posts page.")}</p>;
  if (!value.target) return <p role="status">{t(home ? "The saved homepage is no longer available. Choose another page or show the latest articles." :
    "The saved Posts page is no longer available. Choose another page or clear the selection.")}</p>;
  return <p>{t(home ? "Selected homepage: {title}" : "Selected Posts page: {title}",{title:value.target.title})} <bdi>{value.target.path}</bdi></p>;
}

function Picker({kind,language,selected,choose}: {kind:PickerKind;language:string;selected?:string;choose:(target:Target)=>void}) {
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
      const page = await api<Targets>(targetURL(language,kind,{...(query ? {q:query} : {}),...(after ? {after} : {})}),
        "GET",undefined,undefined,controller.signal);
      if (!controller.signal.aborted) setResults(previous=>after && previous ? {...page,items:[...previous.items,...page.items]} : page);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }

  return <>
    <SavedTarget kind={kind} language={language} selected={selected}/>
    <details open={open} onToggle={event=>{
      const expanded=event.currentTarget.open;
      setOpen(expanded);
      if (expanded && !results && !pending && !failed) void load("");
    }}>
      <summary>{t(kind === "homepage" ? "Find a published article or page" : "Find a published page")}</summary>
      <label>{t("Search published titles")}<input className="form-control" value={term} lang={language} maxLength={256} onChange={event=>setTerm(event.target.value)}
        onKeyDown={event=>{if(event.key === "Enter"){event.preventDefault();void load(term.trim());}}}/></label>
      <button type="button" disabled={pending} onClick={()=>void load(term.trim())}>{t("Search")}</button>
      {pending && <p role="status">{t("Loading published titles…")}</p>}
      {failed && <p role="alert">{t("Could not load published titles.")}</p>}
      {results && (results.items.length ? <ul>{results.items.map(target=><li key={target.content_id}>
        <span lang={language}>{target.title}</span> <bdi>{target.path}</bdi>{" "}
        <button type="button" disabled={selected === target.content_id}
          aria-label={t("Choose {title}",{title:target.title})}
          onClick={()=>{choose(target);setOpen(false);}}>{t("Choose {title}",{title:target.title})}</button>
      </li>)}</ul> : <p role="status">{t(kind === "homepage" ? "No matching published articles or pages." : "No matching published pages.")}</p>)}
      {results?.next && <button type="button" disabled={pending} onClick={()=>void load(applied,results.next)}>{t("Show more titles")}</button>}
    </details>
  </>;
}
