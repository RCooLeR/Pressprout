import type {ReactNode} from "react";
import type {Article, ContentType, Session} from "../api";
import type {DeskIconName} from "../desk-icons";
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
}

export function deskMessage<C extends Readonly<Record<string, string>>>(catalog: C, key: Extract<keyof C, string>): DeskMessage {
  return {catalog, key};
}

/** What every screen may use from the workspace around it. */
export interface DeskScreenContext {
  session: Session;
  location: DeskLocation;
  /** The path after the screen's own path for screens that match a prefix ("<id>" of articles/<id>). */
  rest: string;
  types: ContentType[];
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
}

/** The article desk as other screens see it. */
export interface DeskArticles {
  open: (id: string, options?: {redirectPath?: string; source?: Article | null}) => void;
  /** Starts a new draft; undefined when the reader may not create articles. */
  create?: () => void;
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
  /** Keeps the open article for "Return to editor" when the reader comes back to Articles. */
  keepsArticle?: boolean;
  /** Screens not translated yet render in English with lang="en". */
  untranslated?: boolean;
  render: (context: DeskScreenContext) => ReactNode;
}

export type DeskSectionId = "overview" | "articles" | "media" | "editorial" | "downloads" | "appearance" | "users" | "tools" | "settings" | "types" | "security" | "network";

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
  /** A further condition than the screen's capability check. */
  visible?: (session: Session, context: {canCreate: boolean}) => boolean;
  /** Counts the entry shows; the menu keeps them hidden at zero. */
  count?: (session: Session) => number | undefined;
}

export interface DeskFeature {
  /** The feature's name, as in its branch feature/desk-<key>. */
  key: string;
  screens: DeskScreen[];
  menu: DeskMenuEntry[];
}

export function defineDeskFeature(feature: DeskFeature): DeskFeature {
  return feature;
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

/** The menu for this reader: visible entries only, sections in order, empty sections left out. */
export function buildDeskMenu(features: readonly DeskFeature[], sections: readonly DeskMenuSectionDefinition[], session: Session,
  current: {screen?: string; href: string}, context: {canCreate: boolean}): DeskMenuSectionModel[] {
  const screens = new Map(features.flatMap(feature => feature.screens).map(screen => [screen.id, screen]));
  const entries = features.flatMap(feature => feature.menu);
  const models: DeskMenuSectionModel[] = [];
  for (const section of [...sections].sort((left, right) => left.order - right.order)) {
    const items = entries.filter(entry => entry.section === section.id)
      .sort((left, right) => left.order - right.order)
      .flatMap(entry => {
        const screen = screens.get(entry.screen);
        if (!screen || !screen.visible(session) || (entry.visible && !entry.visible(session, context))) return [];
        const href = deskHref(entry.path ?? screen.path);
        const count = entry.count?.(session);
        const item: DeskMenuItemModel = {key: `${entry.screen}:${entry.path ?? ""}`, label: entry.label ?? screen.title, href, screen: screen.id, current: false};
        if (count) item.count = count;
        return [item];
      });
    if (!items.length) continue;
    // The entry for the exact address wins (Add new over All articles); else the screen's entry.
    const exact = items.find(item => item.href === current.href) ??
      items.find(item => item.screen === current.screen && item.href === deskHref(screens.get(item.screen)?.path ?? ""));
    const match = exact ?? items.find(item => item.screen === current.screen);
    if (match) match.current = true;
    models.push({id: section.id, label: section.label, icon: section.icon, href: items[0].href, current: !!match, items});
  }
  return models;
}
