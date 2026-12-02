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

export function LocaleSelector({article, canTranslate, canReadSiteLanguages, disabled, onOpen, onTranslate}: {
  article: Article;
  /** The reader may create translations in other languages. */
  canTranslate: boolean;
  canReadSiteLanguages: boolean;
  disabled: boolean;
  onOpen: (id: string) => void;
  onTranslate: (locale?: string) => void;
}) {
  const e = useMessages(editorMessages);
  const selectID = useId();
  const {locale: deskLocale} = useDeskLanguage();
  const [siblings, setSiblings] = useState<ArticleSummary[]>([]);
  const [siteLocales, setSiteLocales] = useState<string[]>();
  useEffect(() => {
    const request = new AbortController();
    setSiblings([]);
    api<{items?: unknown}>(`/content/${article.content_id}/translations`, "GET", undefined, undefined, request.signal).then(page => {
      const items = Array.isArray(page?.items) ? page.items as ArticleSummary[] : [];
      if (!request.signal.aborted) setSiblings(items.filter(item => item && typeof item.content_id === "string" && typeof item.locale === "string"
        && item.content_id !== article.content_id));
    }, () => { /* Keep this edition available; the Language box can still list translations. */ });
    return () => request.abort();
  }, [article.content_id, article.version]);
  useEffect(() => {
    if (!canTranslate || !canReadSiteLanguages) { setSiteLocales(undefined); return; }
    const request = new AbortController();
    loadSiteLanguages(request.signal).then(languages => { if (!request.signal.aborted) setSiteLocales(languages.locales); },
      () => { if (!request.signal.aborted) setSiteLocales(undefined); });
    return () => request.abort();
  }, [canTranslate, canReadSiteLanguages]);

  const languageName = (tag: string) => {
    try { return new Intl.DisplayNames([deskLocale], {type: "language"}).of(tag) ?? tag; } catch { return tag; }
  };
  const taken = new Set([article.locale, ...siblings.map(item => item.locale)].map(tag => tag.toLowerCase()));
  const missing = canTranslate && siteLocales ? siteLocales.filter(tag => !taken.has(tag.toLowerCase())) : [];
  const genericAdd = canTranslate && !siteLocales;
  if (!siblings.length && !missing.length && !genericAdd) return null;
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
    </select>
  </div>;
}
