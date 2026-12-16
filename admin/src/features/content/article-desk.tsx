import {createContext, useContext, useEffect, useRef, useState} from "react";
import {api, errorText, can} from "../../api";
import type {Article, ContentType, Session} from "../../api";
import {ArticleEditor} from "../../article";
import {useMessages} from "../../desk-language";
import {PublicationEventLink} from "../../publication-events";
import {workspaceMessages} from "../../workspace-messages";
import type {ArticleRemovalNotice} from "../../workspace-messages";
import type {DeskArticles} from "../../desk/registry";
import {deskHref, navigate, useDeskLocation} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {ContentList} from "./library/content-list";

// The article desk: the list (/admin/articles with its filters, see library/library-query.ts), the
// editor (/admin/articles/<id>) and new drafts (/admin/articles/new). It lives for the whole
// session so a draft stays mounted while the reader browses the list or visits screens that keep
// it (DeskScreen.keepsArticle), and other screens open articles through DeskArticles.open. The
// list keeps its own rows; the desk tells it when articles changed (listRevision).

export const articlesScreen = "articles";
const articlesPath = "articles";

/** The article an address opens: an id, "new", or undefined for the library. */
export function articleRoute(path: string): string | undefined {
  if (!path.startsWith(articlesPath + "/")) return undefined;
  const rest = decodeURIComponent(path.slice(articlesPath.length + 1));
  return rest || undefined;
}

/** The type key a new draft started with ("new:<n>:<type key>"), or "". */
export function draftType(id: string) {
  return id.startsWith("new:") ? id.split(":")[2] ?? "" : "";
}

export function articleHref(id: string) {
  return id.startsWith("new:") ? deskHref(`${articlesPath}/new`, {type: draftType(id)}) : deskHref(`${articlesPath}/${encodeURIComponent(id)}`);
}

/** An open new draft serves an address for a new draft when no type is asked for, or the same type. */
function servesNewDraft(id: string, article: Article | null | undefined, query: URLSearchParams) {
  const type = query.get("type") ?? "";
  return article === null && id.startsWith("new:") && (!type || draftType(id) === type);
}

interface PendingOpen {id: string; source: Article | null; locale?: string; redirectPath: string; from: string}

export interface ArticleDesk extends DeskArticles {
  /** Starts a new draft that translates the given article, into the given language when known. */
  translate: (source: Article, locale?: string) => void;
  /** Moves within the article desk that keep the open draft on screen need no leave prompt. */
  keepsWork: (to: DeskLocation) => boolean;
  view: ArticleDeskView;
}

interface ArticleDeskView {
  session: Session;
  types: ContentType[];
  libraryVisible: boolean;
  target: string;
  article: Article | null | undefined;
  articleProblem: string;
  notice?: {text: ArticleRemovalNotice; eventID?: string};
  redirectPath: string;
  openReview: boolean;
  openQuality: boolean;
  translationSource: Article | null;
  /** The language the new translation starts in. */
  translationLocale?: string;
  canCreate: boolean;
  /** Increases whenever an article was saved, moved or restored. */
  listRevision: number;
  /** True once after "All articles" in the editor: the list may stay as it was. */
  consumeQuiet: () => boolean;
  saved: (article: Article) => void;
  trashed: (article: Article, message: ArticleRemovalNotice, eventID?: string) => void;
  retryArticle: () => void;
  finishRedirect: () => void;
  setDirty: (dirty: boolean) => void;
  /** Back from the editor to the list, which keeps its page and filters. */
  browse: () => void;
}

export function useArticleDesk({session, types, reloadTypes, location, screen, setDirty}: {
  session: Session;
  types: ContentType[];
  reloadTypes: () => void;
  location: DeskLocation;
  /** The screen the address opens and whether it keeps the open article. */
  screen: {id: string; keepsArticle: boolean};
  setDirty: (dirty: boolean) => void;
}): ArticleDesk {
  const onArticles = screen.id === articlesScreen;
  const routeTarget = onArticles ? articleRoute(location.path) : undefined;
  const canCreate = can(session, "content");
  const [listRevision, setListRevision] = useState(0);
  const [target, setTarget] = useState("");
  const [article, setArticle] = useState<Article | null>();
  const [articleProblem, setArticleProblem] = useState("");
  const [articleAttempt, setArticleAttempt] = useState(0);
  const [notice, setNotice] = useState<{text: ArticleRemovalNotice; eventID?: string}>();
  const [redirectPath, setRedirectPath] = useState("");
  const [openReview, setOpenReview] = useState(false);
  const [openQuality, setOpenQuality] = useState(false);
  const [translationSource, setTranslationSource] = useState<Article | null>(null);
  const [translationLocale, setTranslationLocale] = useState<string>();
  const [trashRevision, setTrashRevision] = useState(0);
  const nextDraft = useRef(0);
  // A new draft's key carries the type it starts with, so "Add new Book" opens a Book draft.
  const newDraft = (type = "") => `new:${++nextDraft.current}${/^[a-z0-9_-]+$/i.test(type) ? `:${type}` : ""}`;
  const pendingOpen = useRef<PendingOpen | null>(null);
  // Going from the editor back to the list keeps it as it was, unless articles changed meanwhile.
  const quietBrowse = useRef(false);
  // The list's last address, so the editor's "All articles" returns to the same page and filters.
  const libraryAddress = useRef(deskHref(articlesPath));
  if (onArticles && routeTarget === undefined) libraryAddress.current = location.href;
  const screenID = useRef(screen.id);
  screenID.current = screen.id;

  // Apply each new address while rendering, so the editor never shows one frame of the previous
  // article under the new address. Only state changes happen here; requests run in effects.
  const [seen, setSeen] = useState({key: -1, screen: ""});
  if (seen.key !== location.key) {
    const previous = seen.key < 0 ? "" : seen.screen;
    setSeen({key: location.key, screen: screen.id});
    const opening = pendingOpen.current;
    pendingOpen.current = null;
    if (!onArticles) {
      if (previous !== screen.id) {
        if (!screen.keepsArticle) {
          setTarget("");
          setNotice(undefined);
        }
        setRedirectPath("");
        setDirty(false);
      }
    } else if (routeTarget === undefined) {
      if (previous !== articlesScreen) {
        setDirty(false);
        // Coming back to the library: a saved new draft takes its real key, and the article
        // reloads so the editor shows the current version.
        if (target.startsWith("new:") && article) setTarget(article.content_id);
        if (target && article) setArticle(undefined);
        setRedirectPath("");
      }
    } else {
      const requestedType = location.query.get("type") ?? "";
      const wanted = routeTarget === "new" ?
        opening?.id.startsWith("new:") ? opening.id : servesNewDraft(target, article, location.query) ? target : canCreate ? newDraft(requestedType) : "" :
        routeTarget;
      // The loaded article counts only while it is still the open one (a saved new draft).
      const same = wanted !== "" && target !== "" && (wanted === target || article?.content_id === wanted);
      if (previous !== articlesScreen) setDirty(false);
      if (wanted && !same) {
        setDirty(false);
        setArticle(wanted.startsWith("new:") ? null : undefined);
        setNotice(undefined);
        setRedirectPath(opening?.id === wanted ? opening.redirectPath : "");
        const from = opening?.id === wanted ? opening.from : previous;
        setOpenReview(from === "reviews" || location.query.has("review"));
        setOpenQuality(from === "quality");
        setTranslationSource(opening?.id === wanted ? opening.source : null);
        setTranslationLocale(opening?.id === wanted ? opening.locale : undefined);
        setTarget(wanted);
      } else if (same && opening?.id === wanted) {
        // The open article chosen again (a 404 redirect destination kept across screens): it stays
        // loaded, and the redirect path it was opened with still applies.
        setRedirectPath(opening.redirectPath);
      }
    }
  }

  // An address for a new draft cannot be honoured without the right to create one.
  useEffect(() => {
    if (onArticles && routeTarget === "new" && !canCreate && !target.startsWith("new:")) navigate(deskHref(articlesPath), {replace: true, force: true});
  }, [onArticles, routeTarget, canCreate, target]);

  useEffect(() => {
    if (!onArticles) return;
    let active = true;
    setArticleProblem("");
    if (target.startsWith("new:")) { setArticle(null); return; }
    setArticle(undefined);
    if (!target) return;
    api<Article>(`/content/${target}`).then(result => { if (active) setArticle(result); }, error => {
      if (active) setArticleProblem(errorText(error));
    });
    return () => { active = false; };
  }, [target, onArticles, articleAttempt]);

  const open = (id: string, options: {redirectPath?: string; source?: Article | null; locale?: string} = {}) => {
    pendingOpen.current = {id, source: options.source ?? null, locale: options.locale, redirectPath: options.redirectPath ?? "", from: screenID.current};
    if (!navigate(articleHref(id))) pendingOpen.current = null;
  };
  const create = canCreate ? (typeKey?: string) => open(newDraft(typeKey)) : undefined;
  const changed = () => {
    setTrashRevision(previous => previous + 1);
    setListRevision(previous => previous + 1);
  };
  // The editor stays mounted behind the list. Only its own saves may change the selection.
  const active = useRef({target, onArticles, routeTarget});
  if (active.current.target !== target || active.current.onArticles !== onArticles) active.current = {target, onArticles, routeTarget};
  const editor = active.current;
  editor.routeTarget = routeTarget;
  const saved = (updated: Article) => {
    setListRevision(previous => previous + 1);
    if (editor !== active.current) return;
    setArticle(updated);
    if (target.startsWith("new:") && editor.routeTarget === "new") navigate(articleHref(updated.content_id), {replace: true, force: true});
  };
  const trashed = (updated: Article, message: ArticleRemovalNotice, eventID?: string) => {
    setArticle(previous => previous?.content_id === updated.content_id ? undefined : previous);
    setTarget("");
    setNotice({text: message, eventID});
    if (routeTarget !== undefined) navigate(libraryAddress.current, {replace: true, force: true});
    changed();
  };
  const keepsWork = (to: DeskLocation) => {
    const destination = articleRoute(to.path);
    if (destination === undefined) return true;
    const wanted = destination === "new" ? pendingOpen.current?.id ?? (servesNewDraft(target, article, to.query) ? target : "") : destination;
    return wanted !== "" && target !== "" && (wanted === target || article?.content_id === wanted);
  };
  return {
    open,
    create,
    translate: (source, locale) => open(newDraft(), {source, locale}),
    changed,
    trashRevision,
    keepsWork,
    view: {
      session, types,
      libraryVisible: !routeTarget || !target, target, article, articleProblem, notice, redirectPath, openReview, openQuality,
      translationSource, translationLocale, canCreate, listRevision,
      consumeQuiet: () => {
        const quiet = quietBrowse.current;
        quietBrowse.current = false;
        return quiet;
      },
      browse: () => {
        quietBrowse.current = true;
        if (!navigate(libraryAddress.current)) quietBrowse.current = false;
      },
      saved, trashed,
      retryArticle: () => setArticleAttempt(value => value + 1),
      finishRedirect: () => setRedirectPath(""),
      setDirty,
    },
  };
}

export const ArticleDeskContext = createContext<ArticleDesk | null>(null);

/** The Articles screen: the list, and the editor of the open draft kept mounted behind it. */
export function ArticlesScreen() {
  const desk = useContext(ArticleDeskContext);
  const t = useMessages(workspaceMessages);
  const location = useDeskLocation();
  if (!desk) return null;
  const view = desk.view;
  const {session, target, article, libraryVisible} = view;
  return <>
    {view.notice && <p className="ps-notice ps-success ps-global-notice" role="status"><span>{t(view.notice.text)}</span>
      {can(session, "settings") && view.notice.eventID && <> <PublicationEventLink id={view.notice.eventID} label={t("View publication event")}/></>}
    </p>}
    <main className={libraryVisible ? "ps-main ps-articles-workspace" : "ps-main ps-article-edit-workspace"} id="main">
      <div className="ps-library-pane" hidden={!libraryVisible}>
        <ContentList mode="articles" session={session} types={view.types} location={location} active={libraryVisible}
          revision={view.listRevision} articleHref={articleHref} currentID={article?.content_id} quietReturn={view.consumeQuiet}
          onNew={desk.create} onChanged={desk.changed} onOpen={id => desk.open(id)}
          onReturn={target ? () => { navigate(articleHref(target.startsWith("new:") && article ? article.content_id : target)); } : undefined}/>
      </div>
      {target && <div hidden={libraryVisible}>
        {view.articleProblem ?
          <div className="ps-notice"><p role="alert">{t("Could not load the article.")} <span lang="en">{view.articleProblem}</span></p>
            <button type="button" onClick={() => { navigate(deskHref(articlesPath)); }}>{t("All articles")}</button>{" "}
            <button type="button" onClick={view.retryArticle}>{t("Retry article")}</button>
          </div> : article === undefined ? <p role="status">{t("Loading article…")}</p> :
          <ArticleEditor key={target} initial={article} types={view.types} session={session} onSaved={view.saved} onTrashed={view.trashed}
            onDirty={view.setDirty} onBrowse={view.browse}
            onNew={desk.create} redirectPath={view.redirectPath} onFinishRedirect={view.finishRedirect}
            openReview={view.openReview} openQuality={view.openQuality} translationSource={view.translationSource}
            translationLocale={view.translationLocale} initialTypeKey={draftType(target)}
            onOpen={id => desk.open(id)} onTranslate={(source, locale) => desk.translate(source, locale)} />}
      </div>}
    </main>
  </>;
}
