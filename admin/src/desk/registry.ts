import type {ReactNode} from "react";
import type {Article, ContentType, GardenSummary, Session} from "../api";
import type {DeskIconName} from "../desk-icons";
import {moduleOn} from "./modules";
import type {ModuleID} from "./modules";
import {deskHref} from "./router";
import type {DeskLocation} from "./router";

// The screen registry. Each feature module describes its screens and the menu entries that open
// them with defineDeskFeature, and src/desk/features.ts lists the modules, one line each. The
// workspace resolves the address to a screen, checks the reader's capabilities, builds the menu
// and renders the screen with a DeskScreenContext.

/** A message by catalog and English key, translated when the menu or title is drawn. */
export interface DeskMessage {
  catalog: Readonly<Record<string, string>>;
  key: string;
  /** Placeholder values, such as an operator's label in "All {label}". */
  values?: Readonly<Record<string, string | number>>;
}

export function deskMessage<C extends Readonly<Record<string, string>>>(catalog: C, key: Extract<keyof C, string>,
  values?: Readonly<Record<string, string | number>>): DeskMessage {
  return values ? {catalog, key, values} : {catalog, key};
}

/** What every screen may use from the workspace around it. */
export interface DeskScreenContext {
  session: Session;
  location: DeskLocation;
  /** The active garden selected in the top-left switcher (undefined when "All gardens" or single-garden). */
  activeGarden?: GardenSummary;
  /** The active garden key from ?garden= ("", "all", or "<key>"). */
  gardenKey?: string;
  /** The path after the screen's own path for screens that match a prefix ("<id>" of articles/<id>). */
  rest: string;
  types: ContentType[];
  /** False while the initial /types request is still in flight. */
  typesLoaded?: boolean;
  reloadTypes: () => void;
  /** Unsaved changes on the screen: leaving asks first. */
  setDirty: (dirty: boolean) => void;
  /** A request in flight that must finish before the reader leaves. */
  setBusy: (busy: boolean) => void;
  articles: DeskArticles;
  /** Opens another screen by id, through the leave guard. */
  openScreen: (screen: string) => void;
  /** Ends the session: back to sign-in with an optional problem or notice. */
  close: (message?: string, notice?: string) => void;
  /** Reads the session again, as after a module change, so screens and menus follow it. */
  refreshSession: () => Promise<void>;
}

/** The article desk as other screens see it. */
export interface DeskArticles {
  open: (id: string, options?: {redirectPath?: string; source?: Article | null}) => void;
  /** Starts a new draft; undefined when the reader may not create articles. */
  create?: (typeKey?: string) => void;
  /** Articles were restored or removed elsewhere: refresh the list and the type grants. */
  changed: () => void;
  /** Increases when articles move to or from Trash. */
  trashRevision: number;
}

export interface DeskScreen {
  /** Unique id, also the screen's data-screen value and the key menu entries point at. */
  id: string;
  /** Address under /admin/, without slashes at either end. */
  path: string;
  /** Further paths that open this screen; "" makes it the desk's index. */
  aliases?: string[];
  /** Also opens for every path below its own (articles/<id>). */
  prefix?: boolean;
  /** Takes over the index when the query asks for it (legacy links such as ?publication_event=). */
  claimsIndex?: (query: URLSearchParams, session: Session) => boolean;
  title: DeskMessage;
  /** The capability check; a hidden screen is neither in the menu nor reachable by address. */
  visible: (session: Session) => boolean;
  /** The built-in module the screen belongs to: while it is off the screen is hidden like one the reader may not see. */
  module?: ModuleID;
  /** A reader's own screen, such as Profile: every account has it, so the index opens it only when nothing else is left. */
  personal?: boolean;
  /** Keeps the open article for "Return to editor" when the reader comes back to Articles. */
  keepsArticle?: boolean;
  /** Screens not translated yet render in English with lang="en". */
  untranslated?: boolean;
  render: (context: DeskScreenContext) => ReactNode;
}

/** The fixed top-level sections, and the runtime ones built per content type ("type:<key>") and per admin extension that declares a section ("ext:<owner ID>"). */
export type DeskSectionId = "overview" | "analytics" | "articles" | "media" | "editorial" | "forms" | "announcements" | "downloads" | "appearance" | "types" | "seo" | "ai" | "users" | "tools" | "settings" | "security" | "network" | `type:${string}` | `ext:${string}`;

export interface DeskMenuSectionDefinition {
  id: DeskSectionId;
  label: DeskMessage;
  icon: DeskIconName;
  /** Position in the menu, as in WordPress: 2 overview, 5 articles, 10 media, 70 users, 80 settings. */
  order: number;
}

export interface DeskMenuEntry {
  section: DeskSectionId;
  /** The screen the entry opens; its title is the label unless one is given. */
  screen: string;
  label?: DeskMessage;
  /** Position within the section. */
  order: number;
  /** Another address than the screen's own path, such as articles/new. */
  path?: string;
  /** A query for the address, such as {type: "book"}. */
  query?: Readonly<Record<string, string>>;
  /** Current only on its exact address, never as the fallback for its screen (per-type entries). */
  exact?: boolean;
  /** A further condition than the screen's capability check. */
  visible?: (session: Session, context: {canCreate: boolean}) => boolean;
  /** Counts the entry shows; the menu keeps them hidden at zero. */
  count?: (session: Session) => number | undefined;
}

/** What a feature may read when it builds menu entries at runtime. */
export interface DeskMenuContext {
  canCreate: boolean;
  /** The content types the reader may see, as the workspace loaded them. */
  types?: readonly ContentType[];
}

export interface DeskFeature {
  /** The feature's name, as in its branch feature/desk-<key>. */
  key: string;
  /** The built-in module every screen of the feature belongs to (a screen can name its own). */
  module?: ModuleID;
  screens: DeskScreen[];
  menu: DeskMenuEntry[];
  /** Sections and entries built from runtime data, such as one section per content type. */
  runtimeMenu?: (session: Session, context: DeskMenuContext) => {sections: DeskMenuSectionDefinition[]; entries: DeskMenuEntry[]};
}

export function defineDeskFeature(feature: DeskFeature): DeskFeature {
  const screens = feature.screens.map(screen => {
    const module = screen.module ?? feature.module;
    if (!module) return screen;
    const visible = screen.visible;
    return {...screen, module, visible: (session: Session) => moduleOn(session, module) && visible(session)};
  });
  return {...feature, screens};
}

export interface ResolvedScreen {
  screen: DeskScreen | undefined;
  rest: string;
}

/** The screen an address opens, before capability checks. */
export function resolveDeskScreen(features: readonly DeskFeature[], location: Pick<DeskLocation, "path" | "query">, session: Session): ResolvedScreen {
  const screens = features.flatMap(feature => feature.screens);
  if (location.path === "") {
    const claimed = screens.find(screen => screen.claimsIndex?.(location.query, session));
    if (claimed) return {screen: claimed, rest: ""};
  }
  for (const screen of screens) {
    if (screen.path === location.path || screen.aliases?.includes(location.path)) return {screen, rest: ""};
  }
  for (const screen of screens) {
    if (screen.prefix && location.path.startsWith(screen.path + "/")) return {screen, rest: location.path.slice(screen.path.length + 1)};
  }
  return {screen: undefined, rest: ""};
}

export interface DeskMenuItemModel {
  key: string;
  label: DeskMessage;
  href: string;
  screen: string;
  current: boolean;
  count?: number;
}

export interface DeskMenuSectionModel {
  id: DeskSectionId;
  label: DeskMessage;
  icon: DeskIconName;
  href: string;
  current: boolean;
  items: DeskMenuItemModel[];
}

/** The screen the index opens for a reader who cannot open the index screen itself: the first one in their menu. */
export function landingScreen(features: readonly DeskFeature[], sections: readonly DeskMenuSectionDefinition[], session: Session): DeskScreen | undefined {
  const screens = new Map(features.flatMap(feature => feature.screens).map(screen => [screen.id, screen]));
  const offered = buildDeskMenu(features, sections, session, {href: deskHref("")}, {canCreate: false})
    .flatMap(section => section.items.map(item => screens.get(item.screen)));
  return offered.find(screen => screen && !screen.personal) ?? offered[0];
}

/** The menu for this reader: visible entries only, sections in order, empty sections left out. */
export function buildDeskMenu(features: readonly DeskFeature[], sections: readonly DeskMenuSectionDefinition[], session: Session,
  current: {screen?: string; href: string}, context: DeskMenuContext): DeskMenuSectionModel[] {
  const screens = new Map(features.flatMap(feature => feature.screens).map(screen => [screen.id, screen]));
  const runtime = features.flatMap(feature => feature.runtimeMenu ? [feature.runtimeMenu(session, context)] : []);
  const entries = [...features.flatMap(feature => feature.menu), ...runtime.flatMap(menu => menu.entries)];
  const allSections = [...sections, ...runtime.flatMap(menu => menu.sections)];
  const models: (DeskMenuSectionModel & {exact: Set<DeskMenuItemModel>})[] = [];
  for (const section of allSections.sort((left, right) => left.order - right.order)) {
    const exact = new Set<DeskMenuItemModel>();
    const items = entries.filter(entry => entry.section === section.id)
      .sort((left, right) => left.order - right.order)
      .flatMap(entry => {
        const screen = screens.get(entry.screen);
        if (!screen || !screen.visible(session) || (entry.visible && !entry.visible(session, context))) return [];
        const href = deskHref(entry.path ?? screen.path, entry.query);
        const count = entry.count?.(session);
        const item: DeskMenuItemModel = {key: `${entry.screen}:${entry.path ?? ""}:${new URLSearchParams(entry.query).toString()}`,
          label: entry.label ?? screen.title, href, screen: screen.id, current: false};
        if (count) item.count = count;
        if (entry.exact) exact.add(item);
        return [item];
      });
    if (items.length) models.push({id: section.id, label: section.label, icon: section.icon, href: items[0].href, current: false, items, exact});
  }
  // The entry for the address wins anywhere in the menu, the one naming most of its query first
  // (Add new over All articles, a type's own list over All articles, also while searching it);
  // else the screen's entry, never a per-type one.
  const all = models.flatMap(section => section.items.map(item => ({section, item})));
  const address = new URL(current.href, "http://desk.invalid");
  const specificity = (href: string) => {
    const target = new URL(href, address);
    if (target.pathname !== address.pathname) return -1;
    let named = 0;
    for (const [name, value] of target.searchParams) {
      if (address.searchParams.get(name) !== value) return -1;
      named++;
    }
    return named;
  };
  const ranked = all.map(entry => ({...entry, rank: specificity(entry.item.href)})).filter(entry => entry.rank >= 0)
    .sort((left, right) => right.rank - left.rank);
  const match = ranked[0] ??
    all.find(({section, item}) => !section.exact.has(item) && item.screen === current.screen && item.href === deskHref(screens.get(item.screen)?.path ?? "")) ??
    all.find(({section, item}) => !section.exact.has(item) && item.screen === current.screen);
  if (match) match.item.current = match.section.current = true;
  return models.map(({exact: _exact, ...section}) => section);
}
