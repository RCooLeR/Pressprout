import {useEffect, useId, useMemo, useState} from "react";
import {api, APIError} from "./api";
import type {JSONInteger} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {focusCounter, focusDocument, wordTokenizer} from "./seo-focus-values";
import {SEOReadabilityPanel} from "./seo-readability";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages({
  "SEO focus phrases": "Ключові фрази для пошуку",
  "Primary phrase": "Основна фраза",
  "Related phrase {number}": "Пов’язана фраза {number}",
  "Focus group": "Група ключових фраз",
  "Add related phrase": "Додати пов’язану фразу",
  "Remove related phrase {number}": "Вилучити пов’язану фразу {number}",
  "Variant {number}": "Варіант {number}",
  "Add variant": "Додати варіант",
  "Remove variant {number}": "Вилучити варіант {number}",
  "Save focus phrases": "Зберегти ключові фрази",
  "Focus phrases saved.": "Ключові фрази збережено.",
  "Could not load focus phrases.": "Не вдалося завантажити ключові фрази.",
  "Retry loading focus phrases": "Спробувати завантажити ключові фрази ще раз",
  "Loading focus phrases…": "Завантаження ключових фраз…",
  "Could not save focus phrases.": "Не вдалося зберегти ключові фрази.",
  "Someone else saved focus phrases. Your edits are still here.": "Хтось інший зберіг ключові фрази. Ваші правки залишилися.",
  "Review latest saved phrases": "Переглянути останні збережені фрази",
  "Latest saved phrases": "Останні збережені фрази",
  "No saved phrases.": "Збережених фраз немає.",
  "Keep my phrases": "Залишити мої фрази",
  "Use saved phrases": "Використати збережені фрази",
  "Enter a primary phrase before adding variants.": "Введіть основну фразу перед додаванням варіантів.",
  "Enter a primary phrase before adding related phrases.": "Введіть основну фразу перед додаванням пов’язаних фраз.",
  "Enter a related phrase or remove its group.": "Введіть пов’язану фразу або вилучіть її групу.",
  "Use a distinct focus phrase for each group.": "Введіть окрему ключову фразу для кожної групи.",
  "Use distinct phrases with words, no control characters, and at most 256 UTF-8 bytes each.": "Введіть різні фрази зі словами, без керівних символів і довжиною до 256 байтів UTF-8 кожна.",
  "Add the word forms or synonyms you want to count. Analysis uses your current draft.": "Додайте словоформи чи синоніми, які слід підрахувати. Аналіз використовує вашу поточну чернетку.",
  "Focus phrase matches": "Збіги ключових фраз",
  "Enter a focus phrase to see matches in this draft.": "Введіть ключову фразу, щоб побачити збіги в цій чернетці.",
  "No focus phrase has been set for this article.": "Для цього матеріалу ще не задано ключової фрази.",
  "Article title": "Заголовок матеріалу",
  "Slug": "Ідентифікатор в адресі",
  "Search title override": "Власний заголовок для пошуку",
  "Search title (uses article title)": "Заголовок для пошуку (із заголовка матеріалу)",
  "Search description override": "Власний опис для пошуку",
  "No article override. The site default is outside this analysis.": "Матеріал не має власного опису. Аналіз не враховує типовий опис сайту.",
  "Headings": "Заголовки розділів",
  "Body text": "Текст матеріалу",
  "Body and metadata counts are unavailable until the draft JSON is valid.": "Щоб підрахувати збіги в тексті й метаданих, виправте JSON чернетки.",
} as const, {pl: {
  "Slug": "Identyfikator w adresie",
}});

type Draft = {title:string; slug:string; body:string; locale:string};
type Focus = {version:JSONInteger; phrases:string[]; related?:string[][]};
type FocusInputs = {phrases:string[]; related:string[][]};
const emptyInputs: FocusInputs = {phrases:[""], related:[]};
const toInputs = (focus: Focus): FocusInputs => ({
  phrases:focus.phrases.length ? focus.phrases : emptyInputs.phrases,
  related:focus.related ?? [],
});
const trimGroup = (group: string[]) => group.map(value => value.trim()).filter(Boolean);
const utf8 = new TextEncoder();
const maxRelatedGroups = 32;
const inlineRelatedGroups = 5;

const validFocus = (value: unknown): value is Focus => {
  const focus = value as Partial<Focus> | null;
  const strings = (list: unknown) => Array.isArray(list) && list.every(item => typeof item === "string");
  return !!focus && typeof focus === "object" && strings(focus.phrases) &&
    (focus.related === undefined || (Array.isArray(focus.related) && focus.related.every(strings)));
};

/** The article's saved focus phrases and the edits in progress, shared by the phrase editor and the SEO checks. */
export function useSEOFocus(articleID?: string) {
  const [saved, setSaved] = useState<Focus>();
  const [local, setLocal] = useState(emptyInputs);
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState<keyof typeof messages>();
  const [conflict, setConflict] = useState(false);
  const [latest, setLatest] = useState<Focus>();
  const [attempt, setAttempt] = useState(0);
  const endpoint = articleID ? `/content/${articleID}/seo-focus` : "";
  useEffect(() => {
    if (!endpoint) return;
    const controller = new AbortController();
    api<unknown>(endpoint, "GET", undefined, undefined, controller.signal).then(value => {
      if (controller.signal.aborted) return;
      if (!validFocus(value)) throw new Error("Invalid focus phrases.");
      setSaved(value);
      setLocal(toInputs(value));
    }).catch(() => {
      if (!controller.signal.aborted) setNotice("Could not load focus phrases.");
    }).finally(() => {
      if (!controller.signal.aborted) setPending(false);
    });
    return () => controller.abort();
  }, [endpoint, attempt]);
  const retry = () => { setNotice(undefined); setPending(true); setAttempt(value => value + 1); };
  return {endpoint, saved, setSaved, local, setLocal, pending, setPending, notice, setNotice, conflict, setConflict, latest, setLatest, retry};
}

export type SEOFocusState = ReturnType<typeof useSEOFocus>;

/** The phrases the checks count: the primary phrase and its variants, as typed. */
export const primaryPhrases = (focus: SEOFocusState) => focus.local.phrases.map(phrase => phrase.trim()).filter(Boolean);

export function SEOFocusPanel({focus, draft, editable}: {focus:SEOFocusState; draft:Draft; editable:boolean}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const help = useId();
  const validation = useId();
  const [open, setOpen] = useState(false);
  const [readabilityOpen, setReadabilityOpen] = useState(false);
  const [selectedGroup, setSelectedGroup] = useState(-1);
  const {endpoint, saved, setSaved, local, setLocal, pending, setPending, notice, setNotice, conflict, setConflict, latest, setLatest} = focus;
  const {words, phraseKey} = useMemo(() => wordTokenizer(draft.locale), [draft.locale]);
  const analyzeDraft = open || readabilityOpen;
  const doc = useMemo(() => analyzeDraft ? focusDocument(draft.body) : undefined, [analyzeDraft, draft.body]);
  const bodyWords = useMemo(() => open && doc ? [doc.headings.map(words), doc.body.map(words)] : undefined, [open, doc, words]);
  const selectGroup = local.related.length > inlineRelatedGroups;
  const activeGroup = Math.min(selectedGroup, local.related.length-1);
  const visibleGroups = useMemo(() => {
    if (selectGroup) return [{index:activeGroup, phrases:activeGroup < 0 ? local.phrases : local.related[activeGroup]}];
    return [{index:-1, phrases:local.phrases}, ...local.related.map((phrases, index) => ({index, phrases}))];
  }, [selectGroup, activeGroup, local]);
  const analyses = useMemo(() => open ? visibleGroups.map(({index, phrases}) => {
    const analysis = focusCounter(phrases, words);
    return {index, analysis, bodyCounts:bodyWords?.map(analysis.tokens)};
  }) : [], [open, visibleGroups, words, bodyWords]);
  const payload = {phrases:trimGroup(local.phrases), related:local.related.map(trimGroup)};
  const invalidGroup = (group: string[]) => {
    const normalized = trimGroup(group).map(phraseKey);
    return normalized.some(value => !/[\p{L}\p{N}]/u.test(value)) || new Set(normalized).size !== normalized.length ||
      group.some(value => /\p{Cc}/u.test(value) || utf8.encode(value.trim()).length > 256);
  };
  const heads = [local.phrases, ...local.related].map(group => phraseKey(group[0].trim())).filter(Boolean);
  const invalid = !local.phrases[0].trim() && payload.phrases.length ? "Enter a primary phrase before adding variants." :
    !local.phrases[0].trim() && local.related.length ? "Enter a primary phrase before adding related phrases." :
    local.related.some(group => !group[0].trim()) ? "Enter a related phrase or remove its group." :
    [local.phrases, ...local.related].some(invalidGroup) ?
      "Use distinct phrases with words, no control characters, and at most 256 UTF-8 bytes each." :
    new Set(heads).size !== heads.length ? "Use a distinct focus phrase for each group." : undefined;
  const changed = !!saved && JSON.stringify(payload) !== JSON.stringify({phrases:saved.phrases, related:saved.related ?? []});
  const loadError = notice === "Could not load focus phrases.";

  async function reviewLatest() {
    setPending(true);
    setNotice(undefined);
    try {
      const value = await api<unknown>(endpoint);
      if (!validFocus(value)) throw new Error("Invalid focus phrases.");
      setLatest(value);
    }
    catch { setNotice("Could not load focus phrases."); }
    finally { setPending(false); }
  }

  async function save() {
    if (!saved || !editable || pending || conflict || invalid || !changed) return;
    setPending(true);
    setNotice(undefined);
    try {
      const updated = await api<Focus>(endpoint, "PUT", payload, saved.version);
      setSaved(updated);
      setLocal(toInputs(updated));
      setNotice("Focus phrases saved.");
    } catch (error) {
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) setConflict(true);
      else setNotice("Could not save focus phrases.");
    } finally { setPending(false); }
  }

  function reconcile(keep: boolean) {
    if (!latest) return;
    setSaved(latest);
    if (!keep) {
      setLocal(toInputs(latest));
      setSelectedGroup(active => Math.min(active, (latest.related?.length ?? 0)-1));
    }
    setLatest(undefined);
    setConflict(false);
    setNotice(undefined);
  }

  const toolLocked = !editable || pending;
  const number = new Intl.NumberFormat(locale);
  const groupLabel = (index: number) => index < 0 ? t("Primary phrase") : t("Related phrase {number}", {number:number.format(index+1)});
  function updateGroup(index: number, update: (group: string[]) => string[]) {
    setLocal(previous => index < 0 ? {...previous, phrases:update(previous.phrases)} :
      {...previous, related:previous.related.map((group, at) => at === index ? update(group) : group)});
  }
  function groupInputs(phrases: string[], groupIndex: number) {
    return phrases.map((phrase, index) => <div key={index} className="ps-focus-input-row">
        <label><span className={index ? undefined : "visually-hidden"}>{index ? t("Variant {number}", {number:number.format(index)}) : groupLabel(groupIndex)}</span>
          <input lang={draft.locale} aria-describedby={invalid && editable ? `${help} ${validation}` : help} value={phrase} disabled={toolLocked}
            onChange={event => {
              const value = event.target.value;
              updateGroup(groupIndex, group => group.map((current, at) => at === index ? value : current));
            }}/>
        </label>
        {index === 0 && editable && addVariant(phrases,groupIndex)}
        {index > 0 && editable && <button type="button" className="ps-focus-remove" disabled={pending}
          aria-label={t("Remove variant {number}", {number:number.format(index)})}
          title={t("Remove variant {number}", {number:number.format(index)})}
          onClick={() => updateGroup(groupIndex, group => group.filter((_, at) => at !== index))}><span aria-hidden="true">×</span></button>}
    </div>);
  }
  function addVariant(group: string[], groupIndex: number) {
    return <button type="button" disabled={pending || group.length >= 6}
      onClick={() => updateGroup(groupIndex, previous => [...previous, ""])}>{t("Add variant")}</button>;
  }
  function addRelated() {
    setSelectedGroup(local.related.length);
    setLocal(previous => ({...previous, related:[...previous.related, [""]]}));
  }
  function removeRelated(index: number) {
    setSelectedGroup(active => Math.min(active > index ? active-1 : active, local.related.length-2));
    setLocal(previous => ({...previous, related:previous.related.filter((_, at) => at !== index)}));
  }
  function groupMetrics(index:number, phrases:string[]) {
    const result=analyses.find(item=>item.index===index);
    if (!result || !phrases[0].trim()) return <p className="ps-seo-empty" role="status">{t(editable ? "Enter a focus phrase to see matches in this draft." : "No focus phrase has been set for this article.")}</p>;
    const {analysis,bodyCounts}=result;
    return <>
          <dl className="ps-focus-metrics" aria-label={groupLabel(index)}>
            <div><dt>{t("Article title")}</dt><dd>{number.format(analysis.text([draft.title]))}</dd></div>
            <div><dt>{t("Slug")}</dt><dd>{number.format(analysis.text([draft.slug]))}</dd></div>
            {doc && bodyCounts && <>
              <div><dt>{t(doc.titleOverride ? "Search title override" : "Search title (uses article title)")}</dt>
                <dd>{number.format(analysis.text([doc.titleOverride || draft.title]))}</dd></div>
              <div><dt>{t("Search description override")}</dt>
                <dd>{doc.descriptionOverride ? number.format(analysis.text([doc.descriptionOverride])) : "—"}</dd></div>
              <div><dt>{t("Headings")}</dt><dd>{number.format(bodyCounts[0])}</dd></div>
              <div><dt>{t("Body text")}</dt><dd>{number.format(bodyCounts[1])}</dd></div>
            </>}
          </dl>
    </>;
  }
  const primary = saved ? local.phrases[0].trim() : "";
  return <><details className="ps-focus-panel" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary><span>{t("SEO focus phrases")}</span>{primary && <bdi className="ps-focus-chip" lang={draft.locale}>{primary}</bdi>}</summary>
    {!saved && !loadError && <p role="status">{t("Loading focus phrases…")}</p>}
    {notice && <p role={notice === "Focus phrases saved." ? "status" : "alert"}>{t(notice)}</p>}
    {!saved && loadError && <button type="button" disabled={pending} onClick={focus.retry}>{t("Retry loading focus phrases")}</button>}
    {saved && <>
      <form className="ps-focus-form" onSubmit={event => {event.preventDefault();void save();}}>
        <p id={help} className="ps-muted">{t("Add the word forms or synonyms you want to count. Analysis uses your current draft.")}</p>
        {selectGroup && <label>{t("Focus group")}
          <select lang={draft.locale} value={activeGroup} onChange={event => setSelectedGroup(Number(event.target.value))}>
            {[local.phrases, ...local.related].map((group, at) => <option key={at} value={at-1}>
              {group[0].trim() ? `${groupLabel(at-1)} · ${group[0].trim()}` : groupLabel(at-1)}
            </option>)}
          </select>
        </label>}
        <section aria-label={t("Focus phrase matches")} className="ps-focus-groups">
          {visibleGroups.map(({index,phrases}) => <div key={index} className="ps-focus-group" role="group" aria-label={groupLabel(index)}>
            <div className="ps-focus-group-heading">
              <h4>{groupLabel(index)}</h4>
              {index >= 0 && editable && <button type="button" className="ps-focus-remove" disabled={pending}
                aria-label={t("Remove related phrase {number}",{number:number.format(index+1)})}
                title={t("Remove related phrase {number}",{number:number.format(index+1)})}
                onClick={()=>removeRelated(index)}><span aria-hidden="true">×</span></button>}
            </div>
            {groupInputs(phrases,index)}
            {groupMetrics(index,phrases)}
          </div>)}
        </section>
        {visibleGroups.some(group=>group.phrases[0].trim()) && <>
          {doc && !doc.descriptionOverride && <p className="ps-focus-note">{t("No article override. The site default is outside this analysis.")}</p>}
          {!doc && <p role="status">{t("Body and metadata counts are unavailable until the draft JSON is valid.")}</p>}
        </>}
        {invalid && editable && <p id={validation} role="status">{t(invalid)}</p>}
        {editable && <div className="ps-actions ps-focus-actions">
          <button type="button" disabled={pending || local.related.length >= maxRelatedGroups}
            onClick={addRelated}>{t("Add related phrase")}</button>
          <button type="submit" className="ps-primary" disabled={pending || conflict || !!invalid || !changed}>{t("Save focus phrases")}</button>
        </div>}
      </form>
      {conflict && <div>
        <p role="alert">{t("Someone else saved focus phrases. Your edits are still here.")}</p>
        {!latest ? <button type="button" disabled={pending} onClick={() => void reviewLatest()}>{t("Review latest saved phrases")}</button> : <>
          <h3>{t("Latest saved phrases")}</h3>
          {latest.phrases.length ? <ol lang={draft.locale}>{latest.phrases.map(phrase => <li key={phrase}>{phrase}</li>)}</ol> : <p>{t("No saved phrases.")}</p>}
          {latest.related?.map((group, index) => <div key={index}>
            <h4>{groupLabel(index)}</h4>
            <ol lang={draft.locale}>{group.map(phrase => <li key={phrase}>{phrase}</li>)}</ol>
          </div>)}
          <div className="ps-actions">
            <button type="button" onClick={() => reconcile(true)}>{t("Keep my phrases")}</button>
            <button type="button" onClick={() => reconcile(false)}>{t("Use saved phrases")}</button>
          </div>
        </>}
      </div>}

    </>}
  </details>
  <SEOReadabilityPanel open={readabilityOpen} setOpen={setReadabilityOpen} doc={doc} articleLocale={draft.locale}/>
  </>;
}
