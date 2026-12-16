// Live preview of a release with real content: pick a saved article and open a private preview
// link pinned to its draft revision and this release. The public site keeps its current theme.
// The desk's own CSP blocks frames, so the preview opens in a new tab.
import {useEffect, useId, useState} from "react";
import {PreviewGrants} from "../../preview-grants";
import {usePreviewLinks, previewChanges} from "../../use-preview-links";
import type {Article} from "../../api";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import type {ThemeRelease} from "./themes-api";
import {createPreviewLink, findArticles} from "./themes-api";
import {themesMessages} from "./themes-messages";

export function ThemeLivePreview({release, open: initiallyOpen = false}: {release: ThemeRelease; open?: boolean}) {
  const t = useMessages(themesMessages);
  const searchID = useId();
  const [open, setOpen] = useState(initiallyOpen);
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [articles, setArticles] = useState<Article[]>();
  const [problem, setProblem] = useState("");
  const [creating, setCreating] = useState("");
  const [[link], setLinks] = usePreviewLinks<{id: string; title: string; url: string; expires_at: string}>();
  const [linkProblem, setLinkProblem] = useState("");

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setArticles(undefined);
    setProblem("");
    findArticles(query, controller.signal).then(result => {
      if (!controller.signal.aborted) setArticles(result.items ?? []);
    }, error => { if (!controller.signal.aborted) setProblem(errorText(error)); });
    return () => controller.abort();
  }, [open, query]);

  async function preview(article: Article) {
    const controller = new AbortController();
    setCreating(article.content_id);
    setLinkProblem("");
    try {
      const result = await createPreviewLink(article, release, controller.signal);
      previewChanges.dispatchEvent(new Event("created"));
      setLinks([{title: article.title, ...result}]);
    } catch (error) {
      setLinkProblem(errorText(error));
    } finally {
      setCreating("");
    }
  }

  return <details className="ps-theme-live-preview" open={open} onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t("Live preview with an article")}</summary>
    <strong>{t("Version {version}", {version:release.version})}</strong>
    <p className="ps-theme-muted">{t("Create a private preview link for a saved article in this release. The public site keeps its current theme.")}</p>
    <form role="search" className="ps-theme-preview-search" onSubmit={event => { event.preventDefault(); setQuery(search); }}>
      <label htmlFor={searchID}>{t("Search articles")}</label>
      <input id={searchID} type="search" value={search} onChange={event => setSearch(event.target.value)}/>
      <button type="submit" className="rc-button">{t("Search")}</button>
    </form>
    {open && !articles && !problem && <p role="status">{t("Loading articles…")}</p>}
    {problem && <p role="alert">{t("Could not load articles.")} <span lang="en">{problem}</span></p>}
    {articles && !articles.length && <p role="status">{t("No articles match.")}</p>}
    {articles && articles.length > 0 && <ul className="ps-theme-preview-articles">{articles.map(article => <li key={article.content_id}>
      <span><strong>{article.title || t("(no title)")}</strong> <span className="ps-theme-muted" lang={article.locale}>{article.locale}</span></span>
      <button type="button" className="rc-button" disabled={!!creating} aria-label={t("Create a preview link for “{title}”", {title: article.title})}
        onClick={() => void preview(article)}>{t("Create preview link")}</button>
      <PreviewGrants contentID={article.content_id}/>
    </li>)}</ul>}
    {creating && <p role="status">{t("Creating the preview link…")}</p>}
    {linkProblem && <p role="alert">{t("Could not create the preview link.")} <span lang="en">{linkProblem}</span></p>}
    {link && <p className="ps-theme-preview-link" role="status">
      <a href={link.url} target="_blank" rel="noopener noreferrer">{t("Open preview ↗")}</a> {t("for “{title}”", {title: link.title})}
    </p>}
  </details>;
}
