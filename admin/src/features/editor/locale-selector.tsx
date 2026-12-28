import {useEffect, useId, useState} from "react";
import {api} from "../../api";
import type {Article, ArticleSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {loadSiteLanguages} from "../taxonomies/term-api";
import {editorMessages} from "./editor-messages";

// Keep edition navigation compact even when an article has every supported language.
// Missing editions remain separate choices and follow the existing translation permission.

type EditionState = "Published" | "Private" | "Draft";

function editionState(summary: Pick<ArticleSummary, "visibility" | "published_revision">): EditionState {
  if (!summary.published_revision) return "Draft";
  return summary.visibility === "private" ? "Private" : "Published";
}

interface TranslationGroup {
  siblings: ArticleSummary[];
  trashed: string[];
  taken: Set<string>;
}

export function useTranslationGroup(article: Article | null) {
  const id = article?.content_id;
  const locale = article?.locale;
  const key = JSON.stringify([id, article?.version, locale]);
  const [result, setResult] = useState<{key: string; group: TranslationGroup | null}>();
  useEffect(() => {
    if (!id || !locale) return;
    const request = new AbortController();
    async function discover() {
      const siblings: ArticleSummary[] = [];
      const cursors = new Set<string>();
      const trashed: string[] = [];
      let query = "";
      do {
        const page = await api<{items: ArticleSummary[]; next?: string; trashed_locales?: string[]}>(
          `/content/${id}/translations${query}`, "GET", undefined, undefined, request.signal);
        if (!Array.isArray(page.items)) throw new Error("Invalid translations");
        siblings.push(...page.items.filter(item => item.content_id !== id));
        if (page.trashed_locales) trashed.push(...page.trashed_locales);
        if (!page.next) break;
        if (cursors.has(page.next)) throw new Error("Repeated translations cursor");
        cursors.add(page.next);
        query = "?after=" + encodeURIComponent(page.next);
      } while (!request.signal.aborted);
      const taken = new Set([locale!, ...trashed, ...siblings.map(item => item.locale)].map(tag => tag.toLowerCase()));
      return {siblings, trashed, taken};
    }
    discover().then(group => {
      if (!request.signal.aborted) setResult({key, group});
    }, () => { if (!request.signal.aborted) setResult({key, group:null}); });
    return () => request.abort();
  }, [key, id, locale]);
  return result?.key === key ? result.group : undefined;
}

export function LocaleSelector({article, group, canTranslate, canReadSiteLanguages, gardenKey, disabled, onOpen, onTranslate}: {
  article: Article;
  group: TranslationGroup | null | undefined;
  /** The reader may create translations in other languages. */
  canTranslate: boolean;
  canReadSiteLanguages: boolean;
  /** The article's garden when it is not the main one: a garden has languages of its own. */
  gardenKey?: string;
  disabled: boolean;
  onOpen: (id: string) => void;
  onTranslate: (locale?: string) => void;
}) {
  const e = useMessages(editorMessages);
  const selectID = useId();
  const {locale: deskLocale} = useDeskLanguage();
  const [siteLocales, setSiteLocales] = useState<string[]>();
  useEffect(() => {
    if (!canTranslate || !canReadSiteLanguages) { setSiteLocales(undefined); return; }
    const request = new AbortController();
    loadSiteLanguages(request.signal, gardenKey).then(languages => { if (!request.signal.aborted) setSiteLocales(languages.locales); },
      () => { if (!request.signal.aborted) setSiteLocales(undefined); });
    return () => request.abort();
  }, [canTranslate, canReadSiteLanguages, gardenKey]);

  const languageName = (tag: string) => {
    try { return new Intl.DisplayNames([deskLocale], {type: "language"}).of(tag) ?? tag; } catch { return tag; }
  };
  if (!group) return null;
  const {siblings, taken, trashed} = group;
  const missing = canTranslate && siteLocales ? siteLocales.filter(tag => !taken.has(tag.toLowerCase())) : [];
  const genericAdd = canTranslate && !siteLocales;
  if (!siblings.length && !missing.length && !genericAdd && !trashed.length) return null;
  const collator = new Intl.Collator(deskLocale);
  const editions = [...siblings].sort((a, b) => collator.compare(languageName(a.locale), languageName(b.locale)));
  const additions = [...missing].sort((a, b) => collator.compare(languageName(a), languageName(b)));
  return <div className="ps-locale-selector">
    <label htmlFor={selectID}>{e("Article languages")}</label>
    <select id={selectID} value={`edition:${article.content_id}`} onChange={event => {
      const value = event.target.value;
      const selected = siblings.find(item => value === `edition:${item.content_id}`);
      if (selected) onOpen(selected.content_id);
      else if (!disabled && genericAdd && value === "new") onTranslate();
      else if (!disabled) {
        const locale = missing.find(tag => value === `new:${tag}`);
        if (locale) onTranslate(locale);
      }
    }}>
      <optgroup label={e("Article languages")}>
        <option value={`edition:${article.content_id}`}>
          {languageName(article.locale)} — {e("Editing · {state}", {state: e(editionState(article))})}
        </option>
        {editions.map(item => <option key={item.content_id} value={`edition:${item.content_id}`}>
          {languageName(item.locale)} — {e(editionState(item))}
        </option>)}
      </optgroup>
      {!!additions.length && <optgroup label={e("Add translation")} disabled={disabled}>
        {additions.map(tag => <option key={tag} value={`new:${tag}`}>+ {languageName(tag)}</option>)}
      </optgroup>}
      {genericAdd && <option value="new" disabled={disabled}>+ {e("Add translation")}</option>}
      {trashed.map(tag => <option key={tag} disabled value={`trashed:${tag}`}>
        {languageName(tag)} — {e("Restore from Trash")}
      </option>)}
    </select>
  </div>;
}
