import {useEffect, useRef, useState} from "react";
import {AdminLayout, Notice} from "@rcooler/react-admin";
import type {AdminMenuSection} from "@rcooler/react-admin";
import {api, APIError, errorText, can, readsTypes} from "./api";
import type {ContentType, Session} from "./api";
import {clearAccountRecovery} from "./draft-recovery-store";
import {workspaceMessages} from "./workspace-messages";
import {DeskLanguageSelect, deskTitle, translateMessage, useDeskLanguage, useMessages} from "./desk-language";
import {replacePublicationEventInURL} from "./publication-events";
import {AccountFieldExports} from "./account-field-exports";
import {AccountMenu} from "./account-menu";
import {AccountAuthenticator} from "./account-authenticator";
import {Brand} from "./desk-brand";
import {DeskIcon} from "./desk-icons";
import type {DeskIconName} from "./desk-icons";
import {CommandPalette} from "./desk/command-palette";
import type {PaletteCommand} from "./desk/command-palette";
import {deskShellMessages} from "./desk-shell-messages";
import {DeskThemeToggle} from "./desk-theme";
import {deskFeatures as coreDeskFeatures} from "./desk/features";
import {useExtensionFeatures} from "./admin-extension-runtime";
import {useMenuFlyouts} from "./desk/menu-flyouts";
import {deskMenuSections} from "./desk/menu-sections";
import {buildDeskMenu, landingScreen, resolveDeskScreen} from "./desk/registry";
import type {DeskMessage, DeskScreenContext} from "./desk/registry";
import {deskHref, interceptDeskLinks, navigate, setLeaveGuard, useDeskLocation} from "./desk/router";
import type {DeskLocation} from "./desk/router";
import {GardenSwitcher, resolveActiveGarden, withGardenParam} from "./desk/garden-switcher";
import {UnavailableScreen} from "./desk/unavailable-screen";
import {ArticleDeskContext, articlesScreen, useArticleDesk} from "./features/content/article-desk";
import {SiteLocalesProvider} from "./hooks/use-site-locales";

// The desk shell: the admin layout with its top bar and menu, and the screen the address opens.
// Screens and menu entries come from the feature modules listed in desk/features.ts.

const foldKey = "pressprout.desk.menu-folded";

function submenuIcon(href: string, fallback: DeskIconName): DeskIconName {
  if (/\/new(\?|$)/.test(href)) return "plus";
  if (/\/taxonomies\/category/.test(href)) return "folder";
  if (/\/taxonomies\/tag/.test(href)) return "tag";
  if (/\/packages(\?|$)/.test(href)) return "packages";
  if (/\/trash(\?|$)/.test(href)) return "trash";
  if (/\/pages\/tree/.test(href)) return "pageTree";
  if (/\/pages\/sections/.test(href)) return "sections";
  if (/\/media\/rights/.test(href)) return "lock";
  if (/\/pending-comments(\?|$)/.test(href)) return "reviews";
  if (/\/reviews(\?|$)/.test(href)) return "reviews";
  if (/\/contributions(\?|$)/.test(href)) return "contributions";
  if (/\/tools\/forms(\?|$)/.test(href)) return "list";
  if (/\/calendar(\?|$)/.test(href)) return "calendar";
  if (/\/quality(\?|$)/.test(href)) return "quality";
  if (/\/writing-guides(\?|$)/.test(href)) return "guides";
  if (/\/downloads\/logs/.test(href)) return "list";
  if (/\/themes\/customize/.test(href)) return "palette";
  if (/\/themes\/design/.test(href)) return "layout";
  if (/\/menus(\?|$)/.test(href)) return "navigation";
  if (/\/users\/roles/.test(href)) return "shield";
  if (/\/profile(\?|$)/.test(href)) return "users";
  if (/\/integration-keys/.test(href)) return "key";
  if (/\/tools\/import/.test(href)) return "fileImport";
  if (/\/tools\/export/.test(href)) return "fileExport";
  if (/\/tools\/mail/.test(href)) return "mail";
  if (/\/tools\/queue/.test(href)) return "list";
  if (/\/tools\/webhooks/.test(href)) return "plug";
  if (/\/tools\/audit/.test(href)) return "list";
  if (/\/remote-mcp/.test(href)) return "plug";
  if (/\/tools\/redirects/.test(href)) return "redirects";
  if (/\/agents\/requests/.test(href)) return "inbox";
  if (/\/agents(\?|$)/.test(href)) return "bot";
  if (/\/tools\/404|\/not-found/.test(href)) return "alertTriangle";
  if (/\/tools\/backups/.test(href)) return "backup";
  if (/\/tools\/diagnostics/.test(href)) return "diagnostics";
  if (/\/settings\/announcements/.test(href)) return "announcements";
  if (/\/settings\/modules/.test(href)) return "plug";
  if (/\/settings\/gardens/.test(href)) return "network";
  if (/\/settings\/agents/.test(href)) return "bot";
  if (/\/settings\/search/.test(href)) return "search";
  if (/\/settings\/permalinks/.test(href)) return "redirects";
  if (/\/settings\//.test(href)) return "sliders";
  if (/\/analytics\/consent/.test(href)) return "shield";
  if (/\/analytics\//.test(href)) return "analytics";
  if (/\/articles(\?|$)/.test(href)) return "articles";
  if (/\/seo\//.test(href)) return "seo";
  if (/\/types\/fields/.test(href)) return "list";
  if (/\/types\/tools/.test(href)) return "fileExport";
  if (/\/security\/aegrail-gate/.test(href)) return "shield";
  if (/\/security\/login/.test(href)) return "lock";
  if (/\/security\//.test(href)) return "security";
  return fallback;
}

function storedFold() {
  try { return localStorage.getItem(foldKey) === "true"; }
  catch { return false; }
}

export function Workspace({session, close, refreshSession}: {session: Session; close: (message?: string, notice?: string) => void;
  /** Reads the session again, as after a module change, so screens and menus follow it. */
  refreshSession?: () => Promise<void>}) {
  const {locale} = useDeskLanguage();
  const deskFeatures=[...coreDeskFeatures,...useExtensionFeatures(session)];
  const t = useMessages(workspaceMessages);
  const shell = useMessages(deskShellMessages);
  const location = useDeskLocation();
  const [types, setTypes] = useState<ContentType[]>([]);
  const [typesLoaded, setTypesLoaded] = useState(!readsTypes(session));
  const [problem, setProblem] = useState<{detail: string; action: "types" | "logout"}>();
  const [dirty, setDirty] = useState(false);
  const [managementBusy, setManagementBusy] = useState(false);
  const [folded, setFolded] = useState(storedFold);

  const screenAt = (at: Pick<DeskLocation, "path" | "query">) => {
    const {screen, rest} = resolveDeskScreen(deskFeatures, at, session);
    if (screen?.visible(session)) return {screen, rest};
    return {screen: at.path === "" ? landingScreen(deskFeatures, deskMenuSections, session) : undefined, rest};
  };
  const {screen, rest} = screenAt(location);

  const typeRead = useRef(0);
  const typesReadable = readsTypes(session);
  const loadTypes = async () => {
    if (!typesReadable) { setTypesLoaded(true); return; }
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
      setTypesLoaded(true);
    } catch (error) {
      if (request === typeRead.current) {
        setProblem({detail: errorText(error), action: "types"});
        setTypesLoaded(true);
      }
    }
  };
  useEffect(() => { void loadTypes(); }, [typesReadable]);

  const articles = useArticleDesk({session, types, typesLoaded, reloadTypes: () => void loadTypes(), location,
    screen: {id: screen?.id ?? "", keepsArticle: !!screen?.keepsArticle}, setDirty});

  const mayLeave = () => !managementBusy && (!dirty || window.confirm(t("Leave without saving your changes?")));
  const guard = useRef<(from: DeskLocation, to: DeskLocation) => boolean>(() => true);
  guard.current = (from, to) => {
    if (screenAt(from).screen?.id === articlesScreen && screenAt(to).screen?.id === articlesScreen && articles.keepsWork(to)) return true;
    return mayLeave();
  };
  useEffect(() => setLeaveGuard((from, to) => guard.current(from, to)), []);
  useEffect(() => interceptDeskLinks(), []);

  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  // A screen that took over the index, through its query (an old publication event link) or for a
  // reader without Articles, moves to its own address, so the address keeps naming the screen shown.
  useEffect(() => {
    if (location.path === "" && screen && screen.id !== articlesScreen) navigate(deskHref(screen.path, location.query), {replace: true, force: true});
  }, [location.key, screen?.id]);
  useEffect(() => {
    if (can(session, "settings") && screen?.id !== "diagnostics") replacePublicationEventInURL();
  }, [can(session, "settings"), screen?.id]);
  useEffect(() => { window.scrollTo(0, 0); }, [location.path]);
  // After a menu entry opens a screen, focus moves to the screen: a screen reader announces it
  // and a folded menu's flyout closes instead of covering the screen.
  useEffect(() => {
    // The phone panel hands focus back to its button as it closes after an entry was chosen.
    if (!(document.activeElement instanceof HTMLElement) || !document.activeElement.closest("nav.rc-admin-menu, .rc-admin-bar-menu")) return;
    const main = document.getElementById("main");
    if (!main) return;
    if (!main.hasAttribute("tabindex")) main.tabIndex = -1;
    main.focus({preventScroll: true});
  }, [location.key]);

  const translate = (message: DeskMessage) => translateMessage(locale, message.catalog, message.key, message.values);
  useEffect(() => {
    const desk = deskTitle(locale);
    document.title = screen ? `${translate(screen.title)} ‹ ${desk}` : desk;
  }, [screen?.id, locale]);

  const logout = async () => {
    if (!mayLeave()) return;
    try { await api("/session", "DELETE"); }
    catch (error) {
      // An expired session is not a confirmed sign-out. Keep this account's recovery copies.
      if (error instanceof APIError && error.status === 401) close();
      else setProblem({detail: errorText(error), action: "logout"});
      return;
    }
    try { await clearAccountRecovery(session); close(); }
    catch { close("Signed out. This browser could not clear its local recovery copies."); }
  };

  useMenuFlyouts();
  const gardenState = resolveActiveGarden(session, location.query);
  const menuHref = (href: string) => withGardenParam(href, gardenState.gardenKey);
  const menu = buildDeskMenu(deskFeatures, deskMenuSections, session, {screen: screen?.id, href: location.href},
    {canCreate: !!articles.create, types});
  const paletteCommands: PaletteCommand[] = [];
  const sections: AdminMenuSection[] = menu.map(section => {
    const sectionLabel = translate(section.label);
    // A section with one entry of the same name is a single link, like Users or Downloads.
    const single = section.items.length === 1 && section.items[0].label.key === section.label.key;
    if (single) {
      paletteCommands.push({key: section.id, label: sectionLabel, section: sectionLabel, href: menuHref(section.href), icon: section.icon});
    } else {
      for (const item of section.items) {
        paletteCommands.push({
          key: `${section.id}:${item.key}`,
          label: translate(item.label),
          section: sectionLabel,
          href: menuHref(item.href),
          icon: submenuIcon(item.href, section.icon),
        });
      }
    }
    return {
      key: section.id,
      label: sectionLabel,
      href: menuHref(section.href),
      icon: <DeskIcon name={section.icon}/>,
      current: single ? section.items[0].current : undefined,
      items: single ? [] : section.items.map(item => {
        const itemLabel = translate(item.label);
        const itemIcon = submenuIcon(item.href, section.icon);
        return {
          key: item.key,
          label: <span className="ps-submenu-item"><DeskIcon name={itemIcon} size={14}/><span>{itemLabel}</span></span>,
          href: menuHref(item.href),
          current: item.current,
          count: item.count,
        };
      }),
    };
  });

  const context: DeskScreenContext = {
    session, location, activeGarden: gardenState.activeGarden, gardenKey: gardenState.gardenKey, rest, types, typesLoaded, reloadTypes: () => void loadTypes(), setDirty, setBusy: setManagementBusy, articles, close,
    refreshSession: refreshSession ?? (async () => {}),
    openScreen: id => {
      const target = deskFeatures.flatMap(feature => feature.screens).find(candidate => candidate.id === id);
      if (target?.visible(session)) navigate(menuHref(deskHref(target.path)));
    },
  };
  const publicOrigin = /^https?:\/\//i.test(session.public_origin) ? session.public_origin.replace(/\/+$/, "") : "";
  const activeGardenPath = gardenState.activeGarden && !gardenState.activeGarden.main && gardenState.activeGarden.full_address && gardenState.activeGarden.full_address !== "/"
    ? `${gardenState.activeGarden.full_address}${session.site_languages?.trailing_slash !== false ? "/" : ""}`
    : "";
  const publicSite = publicOrigin ? `${publicOrigin}${activeGardenPath}` : "";
  const bar = <div className="ps-topbar">
    <a className="ps-bar-brand" href={menuHref(deskHref(""))}><Brand/></a>
    <GardenSwitcher session={session} location={location}/>
    <div className="ps-topbar-tools">
      {publicSite && <a className="ps-link-button ps-view-site" href={publicSite} target="_blank" rel="noopener noreferrer"
        aria-label={shell("View site")} title={shell("View site")}>
        <DeskIcon name="external" size={15}/><span>{shell("View site")}</span>
      </a>}
      <CommandPalette commands={paletteCommands}/>
    </div>
    <div className="ps-account">
      <DeskThemeToggle/>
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
  </div>;

  return <>
    <a href="#main" className="ps-skip">{t("Skip to content")}</a>
    <AdminLayout bar={bar} menuButtonLabel={shell("Menu")} closeMenuLabel={shell("Close menu")}
      menu={{label: t("Workspace"), sections, folded, foldLabel: shell("Collapse menu"), unfoldLabel: shell("Expand menu"),
        onFoldedChange: value => {
          setFolded(value);
          try { localStorage.setItem(foldKey, String(value)); } catch { /* The choice holds for this page. */ }
        }}}>
      {problem && <p className="ps-notice ps-global-notice" role="alert">{t(problem.action === "types" ? "Could not load content types." : "Could not sign out.")} <span lang="en">{problem.detail}</span></p>}
      {session.totp_enrollment_required && <Notice tone="warning" className="ps-global-notice">
        <p>{t("Two-factor authentication is required for your role. Set up an authenticator app in Account Security.")}{" "}
          <a href={`${deskHref("profile")}#profile-security`}>{t("Open Account Security")}</a></p>
      </Notice>}
      <SiteLocalesProvider locales={session.site_languages?.locales}>
        <ArticleDeskContext.Provider value={articles}>
          <div className="ps-screen" data-screen={screen?.id ?? "unavailable"} lang={screen?.untranslated ? "en" : undefined}>
            {screen ? screen.render(context) : <UnavailableScreen home={screenAt({path: "", query: new URLSearchParams()}).screen}/>}
          </div>
        </ArticleDeskContext.Provider>
      </SiteLocalesProvider>
    </AdminLayout>
  </>;
}
