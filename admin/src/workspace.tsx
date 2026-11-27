import {useEffect, useId, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {Article, ArticleSummary, ContentType, Session} from "./api";
import {ArticleEditor} from "./article";
import {ArticleLibrary} from "./article-library";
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
import {workspaceMessages} from "./workspace-messages";
import type {ArticleRemovalNotice} from "./workspace-messages";
import {DeskLanguageSelect, useDeskLanguage, useMessages} from "./desk-language";
import {Themes} from "./themes";
import {Reading} from "./reading";
import {Network} from "./network";
import {SiteOptions} from "./site-options";
import {AccountFieldExports} from "./account-field-exports";
import {AccountMenu} from "./account-menu";
import {AccountAuthenticator} from "./account-authenticator";
import {Brand} from "./desk-brand";
import {DeskIcon} from "./desk-icons";
import type {DeskIconName} from "./desk-icons";
import {deskShellMessages} from "./desk-shell-messages";
import {DeskThemeToggle} from "./desk-theme";
import {Overview} from "./overview";
import {AegrailGate} from "./aegrail-gate";
import type {OverviewDestination} from "./overview";

type View = "aegrail-gate" | "overview" | "articles" | "types" | "diagnostics" | "not-found" | "media" | "media-rights" | "trash" | "navigation" | "reading" | "taxonomy" | "mail" | "downloads" | "reviews" | "contributions" | "calendar" | "quality" | "packages" | "seo" | "users" | "writing-guides" | "themes" | "network" | "options";
type NavItem = {view: View; label: keyof typeof workspaceMessages; icon: DeskIconName; show: boolean; open: () => void};
type NavGroup = {key: string; label: keyof typeof deskShellMessages; items: NavItem[]};

export function Workspace({session, close}: {session: Session; close: (message?: string, notice?: string) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(workspaceMessages);
  const shell = useMessages(deskShellMessages);
  const navID = useId();
  const menuButton = useRef<HTMLButtonElement>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [view, setView] = useState<View>(
    () => session.can_operate && publicationEventFromURL() ? "diagnostics" : "articles");
  const [types, setTypes] = useState<ContentType[]>([]);
  const [items, setItems] = useState<ArticleSummary[]>([]);
  const [next, setNext] = useState("");
  const [target, setTarget] = useState("");
  const [browsing, setBrowsing] = useState(false);
  const [translationSource, setTranslationSource] = useState<Article | null>(null);
  const nextDraft = useRef(0);
  const [article, setArticle] = useState<Article | null>();
  const [pending, setPending] = useState(true);
  const listRead = useRef<AbortController | null>(null);
  const [searchText, setSearchText] = useState("");
  const [libraryType, setLibraryType] = useState("");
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
  const libraryVisible = !target || browsing;

  useEffect(() => { window.scrollTo(0, 0); }, [view, target, libraryVisible]);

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
    if (view === "articles" && (id === target || article?.content_id === id)) {
      setBrowsing(false);
      return;
    }
    if (!mayLeave()) return;
    // The editor owns its form state after mounting. Clear the old article in
    // the same render that changes its key, including when creating a sibling.
    setArticle(id.startsWith("new:") ? null : undefined);
    setNotice(undefined);
    setRedirectPath(redirectPath);
    setOpenReview(view === "reviews");
    setOpenQuality(view === "quality");
    setBrowsing(false); setDirty(false); setView("articles"); setTranslationSource(source); setTarget(id);
  };
  const saved = (updated: Article) => {
    setArticle(updated);
    if (appliedSearch.current || libraryType) {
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
  // Each destination keeps the state it reset when the desk used a flat tab bar:
  // some views keep the open article so returning to Articles resumes it.
  const leave = (next: View, reset: {target?: boolean; notice?: boolean; redirect?: boolean} = {}) => {
    if (view === next || !mayLeave()) return;
    setView(next);
    if (reset.target) setTarget("");
    if (reset.redirect) setRedirectPath("");
    if (reset.notice) setNotice(undefined);
    setDirty(false);
  };
  const openArticles = () => {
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
    // Browsing the library keeps the current draft mounted until another
    // article is selected and the editor's discard prompt is accepted.
    setBrowsing(true);
    void loadList();
  };
  const groups: NavGroup[] = [
    {key: "content", label: "Content", items: [
      {view: "articles", label: "Articles", icon: "articles", show: true, open: openArticles},
      {view: "taxonomy", label: "Categories and tags", icon: "taxonomy", show: session.can_operate, open: () => leave("taxonomy", {target: true})},
      {view: "media", label: "Media", icon: "media", show: session.can_operate, open: () => leave("media")},
      {view: "media-rights", label: "Media rights", icon: "media", show: !session.can_operate && !!session.can_review_media_rights,
        open: () => leave("media-rights")},
      {view: "downloads", label: "Downloads", icon: "downloads", show: session.can_operate, open: () => leave("downloads", {target: true})},
      {view: "packages", label: "Content packages", icon: "packages", show: session.can_edit, open: () => leave("packages", {target: true, notice: true})},
      {view: "trash", label: "Trash", icon: "trash", show: session.can_publish, open: () => leave("trash", {target: true, notice: true})},
    ]},
    {key: "editorial", label: "Editorial", items: [
      {view: "reviews", label: "Reviews", icon: "reviews", show: true, open: () => leave("reviews", {target: true, notice: true})},
      {view: "contributions", label: "Contributions", icon: "contributions", show: !!session.can_review_forms,
        open: () => leave("contributions", {target: true, notice: true})},
      {view: "calendar", label: "Calendar", icon: "calendar", show: true, open: () => leave("calendar", {target: true, notice: true})},
      {view: "quality", label: "Quality", icon: "quality", show: true, open: () => leave("quality", {target: true, notice: true})},
      {view: "seo", label: "SEO drafts", icon: "seo", show: session.can_edit, open: () => leave("seo", {target: true, notice: true})},
      {view: "writing-guides", label: "Writing guides", icon: "guides", show: !!session.can_manage_writing_guides,
        open: () => leave("writing-guides", {target: true})},
    ]},
    {key: "site", label: "Site", items: [
      {view: "navigation", label: "Navigation", icon: "navigation", show: session.can_operate, open: () => leave("navigation", {target: true})},
      {view: "reading", label: "Reading settings", icon: "reading", show: session.can_operate, open: () => leave("reading", {target: true, notice: true})},
      {view: "options", label: "Site options", icon: "options", show: session.can_operate, open: () => leave("options", {target: true, notice: true})},
      {view: "themes", label: "Themes", icon: "themes", show: !!session.can_manage_themes, open: () => leave("themes", {target: true, notice: true})},
      {view: "not-found", label: "404 report", icon: "redirects", show: session.can_operate, open: () => leave("not-found", {redirect: true})},
    ]},
    {key: "security", label: "Security", items: [ {view: "aegrail-gate", label: "Aegrail Gate", icon: "diagnostics", show: session.can_operate && !!session.aegrail_gate, open: () => leave("aegrail-gate", {target: true})} ]},
    {key: "system", label: "System", items: [
      {view: "types", label: "Content types", icon: "types", show: session.can_operate, open: () => leave("types", {target: true})},
      {view: "users", label: "Users", icon: "users", show: session.can_operate, open: () => leave("users", {target: true})},
      {view: "mail", label: "Mail", icon: "mail", show: session.can_operate, open: () => leave("mail")},
      {view: "diagnostics", label: "Diagnostics", icon: "diagnostics", show: session.can_operate, open: () => leave("diagnostics")},
    ]},
  ];
  const overviewItem: NavItem = {view: "overview", label: "Overview", icon: "overview", show: true, open: () => leave("overview")};
  const openFromOverview = (destination: OverviewDestination) =>
    groups.flatMap(group => group.items).find(item => item.view === destination && item.show)?.open();
  const navButton = (item: NavItem) => <button key={item.view} className="ps-nav-item" type="button"
    aria-current={view === item.view ? "page" : undefined} onClick={() => {
      setMenuOpen(false);
      item.open();
      if (menuOpen) requestAnimationFrame(() => {
        const main = document.getElementById("main");
        if (main) {
          main.tabIndex = -1;
          main.focus({preventScroll: true});
        }
      });
    }}>
    <DeskIcon name={item.icon}/><span>{t(item.label)}</span>
  </button>;
  const publicSite = /^https?:\/\//i.test(session.public_origin) ? session.public_origin : "";
  return <>
    <a href="#main" className="ps-skip">{t("Skip to content")}</a>
    <div className="ps-shell">
      <div className="ps-nav" data-open={menuOpen ? "true" : "false"} onKeyDown={event => {
        if (menuOpen && event.key === "Escape") {
          setMenuOpen(false);
          menuButton.current?.focus();
        }
      }}>
        <div className="ps-nav-head">
          <Brand/>
          <button ref={menuButton} className="ps-icon-button ps-nav-toggle" type="button" aria-label={shell("Menu")} aria-expanded={menuOpen}
            aria-controls={navID} onClick={() => setMenuOpen(open => !open)}>
            <DeskIcon name={menuOpen ? "close" : "menu"}/>
          </button>
        </div>
        <div className="ps-nav-body" id={navID}>
          <nav aria-label={t("Workspace")}>
            {navButton(overviewItem)}
            {groups.map(group => {
              const items = group.items.filter(item => item.show);
              return items.length > 0 && <div key={group.key} className="ps-nav-group" role="group" aria-labelledby={`${navID}-${group.key}`}>
                <span className="ps-nav-label" id={`${navID}-${group.key}`}>{shell(group.label)}</span>
                {items.map(navButton)}
              </div>;
            })}
          </nav>
          {session.can_manage_network && <nav aria-label={t("Network")} className="ps-nav-group">
            {navButton({view: "network", label: "Network", icon: "network", show: true, open: () => leave("network", {target: true, notice: true})})}
          </nav>}
        </div>
      </div>
      <div className="ps-frame">
        <header className="ps-topbar">
          <div className="ps-topbar-tools">
            {publicSite && <a className="ps-link-button ps-view-site" href={publicSite} target="_blank" rel="noopener noreferrer"
              aria-label={shell("View site")} title={shell("View site")}>
              <span>{shell("View site")}</span><DeskIcon name="external" size={15}/>
            </a>}
            <DeskThemeToggle/>
          </div>
          <div className="ps-account">
            <DeskLanguageSelect/>
            <AccountMenu username={session.username}>
              <a href="/api/v1/session/export" download>{t("Export my account")}</a>
              <AccountFieldExports key={`${session.site_id ?? ""}:${session.user_id ?? session.username}`}/>
              <AccountAuthenticator mayLeave={mayLeave}
                onEnabled={() => close("", "Authenticator enabled. Sign in with your password and a new code.")} />
            </AccountMenu>
            <button className="ps-quiet ps-sign-out" type="button" aria-label={t("Sign out")} title={t("Sign out")} onClick={() => void logout()}>
              <DeskIcon name="signOut" size={18}/><span>{t("Sign out")}</span>
            </button>
          </div>
        </header>
    {problem && <p className="ps-notice ps-global-notice" role="alert">{t(problem.action === "types" ? "Could not load content types." : "Could not sign out.")} <span lang="en">{problem.detail}</span></p>}
    {notice && view === "articles" && <p className="ps-notice ps-success ps-global-notice" role="status"><span>{t(notice.text)}</span>
      {session.can_operate && notice.eventID && <> <PublicationEventLink id={notice.eventID} label={t("View publication event")}/></>}
    </p>}
    {view === "overview" ? <Overview session={session} types={types} canCreate={canCreate} onOpenArticle={id => select(id)}
        onNewArticle={() => select(`new:${++nextDraft.current}`)} onNavigate={openFromOverview}/> :
      view === "aegrail-gate" && session.can_operate && session.aegrail_gate ? <AegrailGate/> :
      view === "reading" && session.can_operate ? <Reading onDirty={setDirty} onBusy={setManagementBusy}/> :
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
    </main> : null}</div> : <main className={libraryVisible ? "ps-main ps-articles-workspace" : "ps-main ps-article-edit-workspace"} id="main">
      {libraryVisible && <ArticleLibrary types={types} items={items} currentID={article?.content_id}
        next={next} pending={pending} problem={listProblem} filtered={filtered} searchText={searchText} typeKey={libraryType}
        onText={setSearchText} onSearch={applySearch} onMore={() => void loadList(next)} onOpen={select}
        canEdit={session.can_edit} publicOrigin={session.public_origin} onRefresh={() => void loadList()}
        onTrash={session.can_publish ? () => leave("trash", {target:true}) : undefined}
        onType={key => { setLibraryType(key); void loadList("", key); }}
        onNew={canCreate ? () => select(`new:${++nextDraft.current}`) : undefined}
        onReturn={target ? () => setBrowsing(false) : undefined} />}
      {target && <div hidden={libraryVisible}>
        {articleProblem ?
          <div className="ps-notice"><p role="alert">{t("Could not load the article.")} <span lang="en">{articleProblem}</span></p>
            <button type="button" onClick={() => setBrowsing(true)}>{t("All articles")}</button>{" "}
            <button type="button" onClick={() => setArticleAttempt(value => value + 1)}>{t("Retry article")}</button>
          </div> : article === undefined ? <p role="status">{t("Loading article…")}</p> :
          <ArticleEditor key={target} initial={article} types={types} session={session} onSaved={saved} onTrashed={trashed} onDirty={setDirty}
            onBrowse={() => setBrowsing(true)} onNew={canCreate ? () => select(`new:${++nextDraft.current}`) : undefined}
            redirectPath={redirectPath} onFinishRedirect={() => setRedirectPath("")} openReview={openReview} openQuality={openQuality}
            translationSource={translationSource} onOpen={select} onTranslate={source=>select(`new:${++nextDraft.current}`,source)} />}
      </div>}
    </main>}
      </div>
    </div>
  </>;
}
