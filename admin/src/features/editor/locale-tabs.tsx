import {useEffect, useState} from "react";
import type {MouseEvent} from "react";
import {api} from "../../api";
import type {Article, ArticleSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {loadSiteLanguages} from "../taxonomies/term-api";
import {editorMessages} from "./editor-messages";

// One tab per language edition of the article, above the title: the edition being edited, the
// other translations the reader may open, and for those who may translate, a tab per site
// language without an edition ("+ Polski"), or one "Add translation" tab when the site's
// languages are not readable (they are an operator setting).

type EditionState = "Published" | "Private" | "Draft";

function editionState(summary: Pick<ArticleSummary, "visibility" | "published_revision">): EditionState {
  if (!summary.published_revision) return "Draft";
  return summary.visibility === "private" ? "Private" : "Published";
}

export function LocaleTabs({article, canTranslate, canReadSiteLanguages, disabled, onOpen, onTranslate}: {
  article: Article;
  /** The reader may create translations in other languages. */
  canTranslate: boolean;
  canReadSiteLanguages: boolean;
  disabled: boolean;
  onOpen: (id: string) => void;
  onTranslate: (locale?: string) => void;
}) {
  const e = useMessages(editorMessages);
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
    }, () => { /* The tabs then show only this edition; the Language box can still list translations. */ });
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
  const open = (id: string) => (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    onOpen(id);
  };
  return <nav className="ps-locale-tabs" aria-label={e("Article languages")}>
    <a className="ps-locale-tab is-current" aria-current="page" href={deskHref(`articles/${encodeURIComponent(article.content_id)}`)}
      onClick={event => event.preventDefault()}>
      <b>{languageName(article.locale)}</b><span>{e("Editing · {state}", {state: e(editionState(article))})}</span>
    </a>
    {siblings.map(item => <a key={item.content_id} className="ps-locale-tab" href={deskHref(`articles/${encodeURIComponent(item.content_id)}`)}
      onClick={open(item.content_id)} title={item.title || undefined}>
      <b>{languageName(item.locale)}</b><span>{e(editionState(item))}</span>
    </a>)}
    {missing.map(tag => <button key={tag} type="button" className="ps-locale-tab is-missing" disabled={disabled} onClick={() => onTranslate(tag)}>
      <b>+ {languageName(tag)}</b><span>{e("Add translation")}</span>
    </button>)}
    {genericAdd && <button type="button" className="ps-locale-tab is-missing" disabled={disabled} onClick={() => onTranslate()}>
      <b>+</b><span>{e("Add translation")}</span>
    </button>}
  </nav>;
}
