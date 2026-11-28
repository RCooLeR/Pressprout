import {createContext, useContext, useEffect, useRef, useState} from "react";
import {api, errorText} from "../../api";
import type {Article, ArticleSummary, ContentType, Session} from "../../api";
import {ArticleEditor} from "../../article";
import {ArticleLibrary} from "../../article-library";
import {useMessages} from "../../desk-language";
import {PublicationEventLink} from "../../publication-events";
import {workspaceMessages} from "../../workspace-messages";
import type {ArticleRemovalNotice} from "../../workspace-messages";
import type {DeskArticles} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";

// The article desk: the library (/admin/articles, with ?type= and ?s=), the editor
// (/admin/articles/<id>) and new drafts (/admin/articles/new). It lives for the whole session so
// a draft stays mounted while the reader browses the library or visits screens that keep it
// (DeskScreen.keepsArticle), and other screens open articles through DeskArticles.open.

export const articlesScreen = "articles";
const articlesPath = "articles";

/** The article an address opens: an id, "new", or undefined for the library. */
export function articleRoute(path: string): string | undefined {
  if (!path.startsWith(articlesPath + "/")) return undefined;
  const rest = decodeURIComponent(path.slice(articlesPath.length + 1));
  return rest || undefined;
}

export function articleHref(id: string) {
  return deskHref(id.startsWith("new:") ? `${articlesPath}/new` : `${articlesPath}/${encodeURIComponent(id)}`);
}

interface PendingOpen {id: string; source: Article | null; redirectPath: string; from: string}

export interface ArticleDesk extends DeskArticles {
  /** Starts a new draft that translates the given article. */
  translate: (source: Article) => void;
  /** Moves within the article desk that keep the open draft on screen need no leave prompt. */
  keepsWork: (to: DeskLocation) => boolean;
  view: ArticleDeskView;
}

interface ArticleDeskView {
  session: Session;
  types: ContentType[];
  items: ArticleSummary[];
  next: string;
  pending: boolean;
  listProblem?: {detail: string; more: boolean};
  filtered: boolean;
  searchText: string;
  libraryType: string;
  libraryVisible: boolean;
  target: string;
  article: Article | null | undefined;
  articleProblem: string;
  notice?: {text: ArticleRemovalNotice; eventID?: string};
  redirectPath: string;
  openReview: boolean;
  openQuality: boolean;
  translationSource: Article | null;
  canCreate: boolean;
  setSearchText: (value: string) => void;
  applySearch: (value: string) => void;
  setType: (key: string) => void;
  loadMore: () => void;
  refresh: () => void;
  saved: (article: Article) => void;
  trashed: (article: Article, message: ArticleRemovalNotice, eventID?: string) => void;
  retryArticle: () => void;
  finishRedirect: () => void;
  setDirty: (dirty: boolean) => void;
  /** Back from the editor to the library, which keeps its list and filters. */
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
  const canCreate = session.can_edit && (!session.content_id || session.content_id === "00000000-0000-0000-0000-000000000000");
  const [items, setItems] = useState<ArticleSummary[]>([]);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [listProblem, setListProblem] = useState<{detail: string; more: boolean}>();
  const [searchText, setSearchText] = useState("");
  const [libraryType, setLibraryType] = useState("");
  const appliedSearch = useRef("");
  const [filtered, setFiltered] = useState(false);
  const listRead = useRef<AbortController | null>(null);
  const [target, setTarget] = useState("");
  const [article, setArticle] = useState<Article | null>();
  const [articleProblem, setArticleProblem] = useState("");
  const [articleAttempt, setArticleAttempt] = useState(0);
  const [notice, setNotice] = useState<{text: ArticleRemovalNotice; eventID?: string}>();
  const [redirectPath, setRedirectPath] = useState("");
  const [openReview, setOpenReview] = useState(false);
  const [openQuality, setOpenQuality] = useState(false);
  const [translationSource, setTranslationSource] = useState<Article | null>(null);
  const [trashRevision, setTrashRevision] = useState(0);
  const nextDraft = useRef(0);
  const pendingOpen = useRef<PendingOpen | null>(null);
  // Going from the editor back to its library keeps the list as it was, unless its filters change.
  const quietBrowse = useRef(false);
  const listedWith = useRef<string | null>(null);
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
      const wanted = routeTarget === "new" ?
        opening?.id.startsWith("new:") ? opening.id : target.startsWith("new:") ? target : canCreate ? `new:${++nextDraft.current}` : "" :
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
        setOpenReview(from === "reviews");
        setOpenQuality(from === "quality");
        setTranslationSource(opening?.id === wanted ? opening.source : null);
        setTarget(wanted);
      }
    }
  }

  const loadList = async (after = "", typeKey = libraryType) => {
    listRead.current?.abort();
    const request = new AbortController();
    listRead.current = request;
    const query = new URLSearchParams();
    const search = appliedSearch.current;
    if (search) query.set("q", search);
    if (typeKey) query.set("type_key", typeKey);
    if (after) query.set("after", after);
    setPending(true);
    setListProblem(undefined);
    if (!after) {
      setItems([]);
      setNext("");
    }
    try {
      const result = await api<{items: ArticleSummary[]; next?: string}>(`/content${query.size ? `?${query}` : ""}`,
        "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      setItems(previous => after ? [...previous, ...(result.items ?? []).filter(row => !previous.some(item => item.content_id === row.content_id))] : result.items ?? []);
      setNext(result.next ?? "");
    } catch (error) { if (!request.signal.aborted) setListProblem({detail: errorText(error), more: !!after}); }
    finally { if (!request.signal.aborted) setPending(false); }
  };

  // Every visit to the library reads the list again, with the filters its address carries.
  useEffect(() => {
    if (!onArticles || routeTarget !== undefined) return;
    const search = (location.query.get("s") ?? "").trim();
    const typeKey = location.query.get("type") ?? "";
    const filters = `${typeKey}
${search}`;
    const quiet = quietBrowse.current;
    quietBrowse.current = false;
    if (quiet && listedWith.current === filters) return;
    listedWith.current = filters;
    appliedSearch.current = search;
    setFiltered(!!search);
    setSearchText(search);
    setLibraryType(typeKey);
    void loadList("", typeKey);
  }, [location.key, onArticles, routeTarget]);
  useEffect(() => () => listRead.current?.abort(), []);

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

  const libraryHref = (filters: {type?: string; s?: string}) => deskHref(articlesPath, {type: filters.type ?? libraryType, s: filters.s ?? appliedSearch.current});
  const open = (id: string, options: {redirectPath?: string; source?: Article | null} = {}) => {
    pendingOpen.current = {id, source: options.source ?? null, redirectPath: options.redirectPath ?? "", from: screenID.current};
    if (!navigate(articleHref(id))) pendingOpen.current = null;
  };
  const newDraft = () => `new:${++nextDraft.current}`;
  const create = canCreate ? () => open(newDraft()) : undefined;
  const changed = () => {
    setTrashRevision(previous => previous + 1);
    void loadList();
    // A grant for one article exposes its type only while that article is active.
    if (session.content_id) reloadTypes();
  };
  const saved = (updated: Article) => {
    setArticle(updated);
    if (target.startsWith("new:") && articleRoute(location.path) === "new") navigate(articleHref(updated.content_id), {replace: true, force: true});
    if (appliedSearch.current || libraryType) {
      void loadList();
      return;
    }
    const {content_id, type_id, locale, title, version, draft_revision, published_revision, visibility, path} = updated;
    const summary = {content_id, type_id, locale, title, version, draft_revision, published_revision, visibility, path};
    setItems(previous => previous.some(item => item.content_id === content_id) ?
      previous.map(item => item.content_id === content_id ? summary : item) : [summary, ...previous]);
  };
  const trashed = (updated: Article, message: ArticleRemovalNotice, eventID?: string) => {
    setItems(previous => previous.filter(item => item.content_id !== updated.content_id));
    setArticle(previous => previous?.content_id === updated.content_id ? undefined : previous);
    setTarget("");
    setNotice({text: message, eventID});
    if (routeTarget !== undefined) navigate(libraryHref({}), {replace: true, force: true});
    changed();
  };
  const keepsWork = (to: DeskLocation) => {
    const destination = articleRoute(to.path);
    if (destination === undefined) return true;
    const wanted = destination === "new" ? pendingOpen.current?.id ?? (target.startsWith("new:") ? target : "") : destination;
    return wanted !== "" && target !== "" && (wanted === target || article?.content_id === wanted);
  };
  return {
    open,
    create,
    translate: source => open(newDraft(), {source}),
    changed,
    trashRevision,
    keepsWork,
    view: {
      session, types, items, next, pending, listProblem, filtered, searchText, libraryType,
      libraryVisible: !routeTarget || !target, target, article, articleProblem, notice, redirectPath, openReview, openQuality,
      translationSource, canCreate, setSearchText,
      applySearch: text => { navigate(libraryHref({s: text.trim()})); },
      setType: key => { navigate(libraryHref({type: key})); },
      loadMore: () => void loadList(next),
      browse: () => {
        quietBrowse.current = true;
        if (!navigate(libraryHref({}))) quietBrowse.current = false;
      },
      refresh: () => void loadList(),
      saved, trashed,
      retryArticle: () => setArticleAttempt(value => value + 1),
      finishRedirect: () => setRedirectPath(""),
      setDirty,
    },
  };
}

export const ArticleDeskContext = createContext<ArticleDesk | null>(null);

/** The Articles screen: the library, and the editor of the open draft below it while browsing. */
export function ArticlesScreen() {
  const desk = useContext(ArticleDeskContext);
  const t = useMessages(workspaceMessages);
  if (!desk) return null;
  const view = desk.view;
  const {session, target, article, libraryVisible} = view;
  return <>
    {view.notice && <p className="ps-notice ps-success ps-global-notice" role="status"><span>{t(view.notice.text)}</span>
      {session.can_operate && view.notice.eventID && <> <PublicationEventLink id={view.notice.eventID} label={t("View publication event")}/></>}
    </p>}
    <main className={libraryVisible ? "ps-main ps-articles-workspace" : "ps-main ps-article-edit-workspace"} id="main">
      {libraryVisible && <ArticleLibrary types={view.types} items={view.items} currentID={article?.content_id}
        next={view.next} pending={view.pending} problem={view.listProblem} filtered={view.filtered} searchText={view.searchText}
        typeKey={view.libraryType} onText={view.setSearchText} onSearch={view.applySearch} onMore={view.loadMore}
        onOpen={id => desk.open(id)} canEdit={session.can_edit} publicOrigin={session.public_origin} onRefresh={view.refresh}
        onTrash={session.can_publish ? () => { navigate(deskHref("trash")); } : undefined}
        onType={view.setType} onNew={desk.create}
        onReturn={target ? () => { navigate(articleHref(target.startsWith("new:") && article ? article.content_id : target)); } : undefined} />}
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
            onOpen={id => desk.open(id)} onTranslate={source => desk.translate(source)} />}
      </div>}
    </main>
  </>;
}
