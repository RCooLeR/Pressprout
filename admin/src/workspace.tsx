import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {Article, ArticleSummary, ContentType, Session} from "./api";
import {ArticleEditor} from "./article";
import {SchemaEditor} from "./schema";
import {Diagnostics} from "./diagnostics";
import {publicationEventFromURL, PublicationEventLink, replacePublicationEventInURL} from "./publication-events";
import {NotFoundReport} from "./not-found-report";
import {Media} from "./media";
import {MediaExpiryReport} from "./media-rights";
import {Trash} from "./trash";
import {Navigation} from "./navigation";
import {TaxonomyManagement} from "./taxonomy-management";
import {MailDesk} from "./mail";
import {DownloadsDesk} from "./downloads";
import {Users} from "./users";
import {EditorialTools} from "./editorial-tools";
import {EditorialQueue} from "./editorial-review";
import {FormSubmissions} from "./form-submissions";
import {EditorialCalendar} from "./editorial-calendar";
import {ContentQualityDesk} from "./content-quality";
import {ContentPromotionDesk} from "./content-promotion";
import {SEODrafts} from "./seo-drafts";
import {clearAccountRecovery} from "./draft-recovery-store";
import {displayedArticleCount, workspaceMessages} from "./workspace-messages";
import type {ArticleRemovalNotice} from "./workspace-messages";
import {DeskLanguageSelect, useDeskLanguage, useMessages} from "./desk-language";
import {Themes} from "./themes";
import {Reading} from "./reading";
import {Network} from "./network";
import {SiteOptions} from "./site-options";
import {AccountFieldExports} from "./account-field-exports";

const brand = <div className="ps-brand">Pressprout</div>;

export function Workspace({session, close}: {session: Session; close: (message?: string) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(workspaceMessages);
  const [view, setView] = useState<"articles" | "types" | "diagnostics" | "not-found" | "media" | "media-rights" | "trash" | "navigation" | "reading" | "taxonomy" | "mail" | "downloads" | "reviews" | "contributions" | "calendar" | "quality" | "packages" | "seo" | "users" | "writing-guides" | "themes" | "network" | "options">(
    () => session.can_operate && publicationEventFromURL() ? "diagnostics" : "articles");
  const [types, setTypes] = useState<ContentType[]>([]);
  const [items, setItems] = useState<ArticleSummary[]>([]);
  const [next, setNext] = useState("");
  const [target, setTarget] = useState("");
  const [translationSource, setTranslationSource] = useState<Article | null>(null);
  const nextDraft = useRef(0);
  const [article, setArticle] = useState<Article | null>();
  const [pending, setPending] = useState(true);
  const listRead = useRef<AbortController | null>(null);
  const [searchText, setSearchText] = useState("");
  const appliedSearch = useRef("");
  const [filtered, setFiltered] = useState(false);
  const [listProblem, setListProblem] = useState<{detail: string; more: boolean}>();
  const [trashRevision, setTrashRevision] = useState(0);
  const [problem, setProblem] = useState<{detail: string; action: "types" | "logout"}>();
  const [notice, setNotice] = useState<{text: ArticleRemovalNotice; eventID?: string}>();
  const [articleProblem, setArticleProblem] = useState("");
  const [articleAttempt, setArticleAttempt] = useState(0);
  const [redirectPath, setRedirectPath] = useState("");
  const [openReview, setOpenReview] = useState(false);
  const [openQuality, setOpenQuality] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [managementBusy, setManagementBusy] = useState(false);
  const canCreate = session.can_edit && (!session.content_id || session.content_id === "00000000-0000-0000-0000-000000000000");

  const typeRead = useRef(0);
  const loadTypes = async () => {
    const request = ++typeRead.current;
    const loaded: ContentType[] = [];
    let after = "";
    try {
      // A type selector must include types beyond the first API page. Keep
      // the old list usable while a schema change triggers a fresh read.
      do {
        const page = await api<{items:ContentType[];next?:string}>("/types?limit=100"+(after?"&after="+encodeURIComponent(after):""));
        if (request !== typeRead.current) return;
        loaded.push(...page.items);
        after = page.next ?? "";
      } while (after);
      setTypes(loaded);
    } catch (error) { if (request === typeRead.current) setProblem({detail: errorText(error), action: "types"}); }
  };
  const loadList = async (after = "") => {
    listRead.current?.abort();
    const request = new AbortController();
    listRead.current = request;
    const query = new URLSearchParams();
    const search = appliedSearch.current;
    if (search) query.set("q", search);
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

  useEffect(() => {
    void loadTypes();
    void loadList();
    return () => listRead.current?.abort();
  }, []);
  useEffect(() => {
    if (session.can_operate && view !== "diagnostics") replacePublicationEventInURL();
  }, [session.can_operate, view]);
  useEffect(() => {
    if (view !== "articles") return;
    let active = true;
    setArticleProblem("");
    if (target.startsWith("new:")) { setArticle(null); return; }
    setArticle(undefined);
    if (!target) return;
    api<Article>(`/content/${target}`).then(result => { if (active) setArticle(result); }, error => {
      if (active) setArticleProblem(errorText(error));
    });
    return () => { active = false; };
  }, [target, view, articleAttempt]);

  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  const mayLeave = () => !managementBusy && (!dirty || window.confirm(t("Leave without saving your changes?")));
  const applySearch = (text: string) => {
    const search = text.trim();
    appliedSearch.current = search;
    setFiltered(!!search);
    void loadList();
  };
  const select = (id: string, source: Article | null = null, redirectPath = "") => {
    if (view === "articles" && id === target) return;
    if (!mayLeave()) return;
    // The editor owns its form state after mounting. Clear the old article in
    // the same render that changes its key, including when creating a sibling.
    setArticle(id.startsWith("new:") ? null : undefined);
    setNotice(undefined);
    setRedirectPath(redirectPath);
    setOpenReview(view === "reviews");
    setOpenQuality(view === "quality");
    setDirty(false); setView("articles"); setTranslationSource(source); setTarget(id);
  };
  const saved = (updated: Article) => {
    setArticle(updated);
    if (appliedSearch.current) {
      void loadList();
      return;
    }
    const {content_id, type_id, locale, title, version, draft_revision, published_revision, visibility, path} = updated;
    const summary = {content_id, type_id, locale, title, version, draft_revision, published_revision, visibility, path};
    setItems(previous => previous.some(item => item.content_id === content_id) ?
      previous.map(item => item.content_id === content_id ? summary : item) : [summary, ...previous]);
  };
  const refreshAfterTrashChange = () => {
    setTrashRevision(previous => previous + 1);
    void loadList();
    // A grant for one article exposes its type only while that article is active.
    if (session.content_id) void loadTypes();
  };
  const trashed = (updated: Article, message: ArticleRemovalNotice, eventID?: string) => {
    setItems(previous => previous.filter(item => item.content_id !== updated.content_id));
    setArticle(previous => previous?.content_id === updated.content_id ? undefined : previous);
    setTarget(previous => previous === target ? "" : previous);
    setNotice({text: message, eventID});
    refreshAfterTrashChange();
  };
  const logout = async () => {
    if (!mayLeave()) return;
    try { await api("/session", "DELETE"); }
    catch (error) {
      if (!(error instanceof APIError && error.status === 401)) {
        setProblem({detail: errorText(error), action: "logout"});
        return;
      }
    }
    try { await clearAccountRecovery(session); close(); }
    catch { close("Signed out. This browser could not clear its local recovery copies."); }
  };
  return <>
    <a href="#main" className="ps-skip">{t("Skip to content")}</a>
    <header className="ps-topbar">{brand}
      <nav aria-label={t("Workspace")}>
        <button className="ps-quiet" type="button" aria-current={view === "articles" ? "page" : undefined} onClick={() => {
          if (view !== "articles") {
            if (!mayLeave()) return;
            if (target.startsWith("new:") && article) {
              // A newly saved draft can still have a temporary editor key.
              setTarget(article.content_id);
            }
            if (target && article) setArticle(undefined);
            setRedirectPath("");
            setView("articles");
            setDirty(false);
          }
          // Another editor may have created or renamed articles while this
          // workspace was on Media. Clicking the active tab only refreshes
          // the list, leaving the editor and any unsaved changes in place.
          void loadList();
        }}>{t("Articles")}</button>
        <button className="ps-quiet" type="button" aria-current={view === "reviews" ? "page" : undefined} onClick={() => {
          if (view !== "reviews" && mayLeave()) { setView("reviews"); setTarget(""); setDirty(false); setNotice(undefined); }
        }}>{t("Reviews")}</button>
        {session.can_review_forms && <button className="ps-quiet" type="button" aria-current={view === "contributions" ? "page" : undefined} onClick={() => {
          if (view !== "contributions" && mayLeave()) {setView("contributions"); setTarget(""); setDirty(false); setNotice(undefined);}
        }}>{t("Contributions")}</button>}
        <button className="ps-quiet" type="button" aria-current={view === "calendar" ? "page" : undefined} onClick={() => {
          if (view !== "calendar" && mayLeave()) {setView("calendar"); setTarget(""); setDirty(false); setNotice(undefined);}
        }}>{t("Calendar")}</button>
        <button className="ps-quiet" type="button" aria-current={view === "quality" ? "page" : undefined} onClick={() => {
          if (view !== "quality" && mayLeave()) {setView("quality"); setTarget(""); setDirty(false); setNotice(undefined);}
        }}>{t("Quality")}</button>
        {session.can_edit && <button className="ps-quiet" type="button" aria-current={view === "seo" ? "page" : undefined} onClick={() => {
          if (view !== "seo" && mayLeave()) {setView("seo"); setTarget(""); setDirty(false); setNotice(undefined);}
        }}>{t("SEO drafts")}</button>}
        {session.can_edit && <button className="ps-quiet" type="button" aria-current={view === "packages" ? "page" : undefined} onClick={() => {
          if (view !== "packages" && mayLeave()) {setView("packages"); setTarget(""); setDirty(false); setNotice(undefined);}
        }}>{t("Content packages")}</button>}
        {session.can_publish && <button className="ps-quiet" type="button" aria-current={view === "trash" ? "page" : undefined} onClick={() => {
          if (view !== "trash" && mayLeave()) { setView("trash"); setTarget(""); setDirty(false); setNotice(undefined); }
        }}>{t("Trash")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "types" ? "page" : undefined} onClick={() => {
          if (view !== "types" && mayLeave()) { setView("types"); setTarget(""); setDirty(false); }
        }}>{t("Content types")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "navigation" ? "page" : undefined} onClick={() => {
          if (view !== "navigation" && mayLeave()) {setView("navigation"); setTarget(""); setDirty(false);}
        }}>{t("Navigation")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "reading" ? "page" : undefined} onClick={() => {
          if (view !== "reading" && mayLeave()) {setView("reading");setTarget("");setDirty(false);setNotice(undefined);}
        }}>{t("Reading settings")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "options" ? "page" : undefined} onClick={() => {
          if (view !== "options" && mayLeave()) {setView("options");setTarget("");setDirty(false);setNotice(undefined);}
        }}>{t("Site options")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "taxonomy" ? "page" : undefined} onClick={() => {
          if (view !== "taxonomy" && mayLeave()) {setView("taxonomy"); setTarget(""); setDirty(false);}
        }}>{t("Categories and tags")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view==="diagnostics"?"page":undefined}
          onClick={()=>{if(view!=="diagnostics" && mayLeave()){setView("diagnostics");setDirty(false);}}}>{t("Diagnostics")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "not-found" ? "page" : undefined} onClick={() => {
          if (view !== "not-found" && mayLeave()) {setView("not-found"); setRedirectPath(""); setDirty(false);}
        }}>{t("404 report")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "media" ? "page" : undefined}
          onClick={() => {if (view !== "media" && mayLeave()) {setView("media"); setDirty(false);}}}>{t("Media")}</button>}
        {!session.can_operate && session.can_review_media_rights && <button className="ps-quiet" type="button" aria-current={view === "media-rights" ? "page" : undefined}
          onClick={() => {if (view !== "media-rights" && mayLeave()) {setView("media-rights"); setDirty(false);}}}>{t("Media rights")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "downloads" ? "page" : undefined}
          onClick={() => {if (view !== "downloads" && mayLeave()) {setView("downloads"); setTarget(""); setDirty(false);}}}>{t("Downloads")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "mail" ? "page" : undefined}
          onClick={() => {if (view !== "mail" && mayLeave()) {setView("mail"); setDirty(false);}}}>{t("Mail")}</button>}
        {session.can_operate && <button className="ps-quiet" type="button" aria-current={view === "users" ? "page" : undefined}
          onClick={() => {if (view !== "users" && mayLeave()) {setView("users");setTarget("");setDirty(false);}}}>{t("Users")}</button>}
        {session.can_manage_writing_guides && <button className="ps-quiet" type="button" aria-current={view === "writing-guides" ? "page" : undefined}
          onClick={() => {if (view !== "writing-guides" && mayLeave()) {setView("writing-guides");setTarget("");setDirty(false);}}}>{t("Writing guides")}</button>}
        {session.can_manage_themes && <button className="ps-quiet" type="button" aria-current={view === "themes" ? "page" : undefined}
          onClick={() => {if (view !== "themes" && mayLeave()) {setView("themes");setTarget("");setDirty(false);setNotice(undefined);}}}>{t("Themes")}</button>}
      </nav>
      {session.can_manage_network && <nav aria-label={t("Network")}><button className="ps-quiet" type="button" aria-current={view === "network" ? "page" : undefined}
        onClick={() => {if (view !== "network" && mayLeave()) {setView("network");setTarget("");setDirty(false);setNotice(undefined);}}}>{t("Network")}</button></nav>}
      <div className="ps-account">
        <span><bdi>{session.username}</bdi></span>
        <DeskLanguageSelect/>
        <div>
          <a href="/api/v1/session/export" download>{t("Export my account")}</a>
          <AccountFieldExports key={`${session.site_id ?? ""}:${session.user_id ?? session.username}`}/>
        </div>
        <button className="ps-quiet" type="button" onClick={() => void logout()}>{t("Sign out")}</button>
      </div>
    </header>
    {problem && <p className="ps-notice ps-global-notice" role="alert">{t(problem.action === "types" ? "Could not load content types." : "Could not sign out.")} <span lang="en">{problem.detail}</span></p>}
    {notice && view === "articles" && <p className="ps-notice ps-success ps-global-notice" role="status"><span>{t(notice.text)}</span>
      {session.can_operate && notice.eventID && <> <PublicationEventLink id={notice.eventID} label={t("View publication event")}/></>}
    </p>}
    {view === "reading" && session.can_operate ? <Reading onDirty={setDirty} onBusy={setManagementBusy}/> :
      view === "options" && session.can_operate ? <SiteOptions onDirty={setDirty} onBusy={setManagementBusy}/> :
      view === "network" && session.can_manage_network ? <Network onDirty={setDirty} onBusy={setManagementBusy}/> :
      view === "themes" && session.can_manage_themes ? <Themes onBusy={setManagementBusy} siteID={session.site_id}/> :
      view === "contributions" && session.can_review_forms ? <FormSubmissions canCreate={canCreate}
        canSetLocale={!session.locale} onOpen={id => {select(id); void loadList();}}/> :
      view !== "articles" ? <div lang="en">{view === "reviews" ? <EditorialQueue open={id => select(id)} /> :
      view === "calendar" ? <EditorialCalendar onOpen={id => select(id)} canEdit={session.can_edit && !session.content_id}
        canPublish={session.can_publish} /> :
      view === "quality" ? <ContentQualityDesk open={id => select(id)} /> :
      view === "seo" ? <SEODrafts types={types} session={session} onOpen={select} onDirty={setDirty} onBusy={setManagementBusy} /> :
      view === "packages" ? <ContentPromotionDesk types={types} onOpen={id => select(id)} /> :
      view === "mail" && session.can_operate ? <MailDesk /> :
      view === "downloads" && session.can_operate ? <DownloadsDesk onDirty={setDirty} onBusy={setManagementBusy}/> :
      view === "users" && session.can_operate ? <Users session={session} onDirty={setDirty} onBusy={setManagementBusy} close={close} /> :
      view === "writing-guides" && session.can_manage_writing_guides ? <EditorialTools>{({WritingGuides}) =>
        <WritingGuides onDirty={setDirty} onBusy={setManagementBusy}/>}</EditorialTools> :
      view === "navigation" ? <Navigation onDirty={setDirty} /> :
      view === "taxonomy" && session.can_operate ? <TaxonomyManagement publicOrigin={session.public_origin} onDirty={setDirty} onBusy={setManagementBusy} /> :
      view === "trash" ? <Trash revision={trashRevision} onRestored={refreshAfterTrashChange} onOpen={select} /> :
      view === "not-found" ? <NotFoundReport canPublish={session.can_publish} onChoose={(id, path) => select(id, null, path)} /> :
      view === "media-rights" ? <main className="ps-main" id="main">
        <MediaExpiryReport onOpen={id => select(id)} canEdit={session.can_edit} canPublish={session.can_publish}/>
      </main> : view === "media" ? <Media session={session} onOpen={id => select(id)} onDirty={setDirty} /> : view === "diagnostics" ? <Diagnostics/> : view === "types" ? <main className="ps-main ps-types" id="main">
      <SchemaEditor types={types} onSaved={() => void loadTypes()} onDirty={setDirty} />
    </main> : null}</div> : <div className="ps-workspace">
      <aside className="ps-sidebar" aria-label={t("Articles")}>
        <div className="ps-section-heading"><h2>{t("Articles")}</h2>
          {canCreate && <button type="button" className="ps-primary" onClick={() => select(`new:${++nextDraft.current}`)}>{t("New article")}</button>}
        </div>
        <form role="search" onSubmit={event => { event.preventDefault(); applySearch(searchText); }}>
          <label>{t("Search drafts")}<input type="search" value={searchText} onChange={event => setSearchText(event.target.value)} /></label>
          <div className="ps-actions">
            <button type="submit">{t("Search")}</button>
            <button type="button" disabled={!filtered && !searchText} onClick={() => { setSearchText(""); applySearch(""); }}>{t("Clear search")}</button>
          </div>
        </form>
        {listProblem && <p role="alert" className="ps-notice">{t(listProblem.more ? "Could not load more articles." : "Could not load articles.")} <span lang="en">{listProblem.detail}</span></p>}
        <ul>{items.map(item => <li key={item.content_id}>
          <button className="ps-list-item" aria-current={article?.content_id === item.content_id ? "true" : undefined} type="button" onClick={() => select(item.content_id)}>
            <strong lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</strong>
            <span>{item.locale} · {t(item.visibility === "public" ? "Published" : item.visibility === "private" ? "Private" : "Draft")}</span>
          </button>
        </li>)}</ul>
        <p className="ps-muted" role="status">
          {items.length ? displayedArticleCount(locale, items.length) : !listProblem &&
            t(pending ? "Loading articles…" : filtered ? "No matching drafts." : "No articles yet.")}
        </p>
        {next && <button type="button" disabled={pending} onClick={() => void loadList(next)}>{t("Load more")}</button>}
      </aside>
      <main className="ps-main" id="main">
        {!target ? <section className="ps-empty"><h1>{t("Publishing desk")}</h1><p>{t("Choose an article to edit its draft or manage its publication.")}</p></section> : articleProblem ?
          <div className="ps-notice"><p role="alert">{t("Could not load the article.")} <span lang="en">{articleProblem}</span></p>
            {redirectPath && <button type="button" onClick={() => setArticleAttempt(value => value + 1)}>{t("Retry article")}</button>}
          </div> : article === undefined ? <p role="status">{t("Loading article…")}</p> :
          <ArticleEditor key={target} initial={article} types={types} session={session} onSaved={saved} onTrashed={trashed} onDirty={setDirty}
            redirectPath={redirectPath} onFinishRedirect={() => setRedirectPath("")} openReview={openReview} openQuality={openQuality}
            translationSource={translationSource} onOpen={select} onTranslate={source=>select(`new:${++nextDraft.current}`,source)} />}
      </main>
    </div>}
  </>;
}
