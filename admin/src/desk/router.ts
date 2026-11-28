import {useSyncExternalStore} from "react";

// Every desk screen has an address under /admin/, so a reload, a bookmark or a shared link
// opens the same screen with the same filters. navigate() moves between them without a page
// load and asks the leave guard first, so unsaved work is never dropped silently.
export const deskBase = "/admin/";

export interface DeskLocation {
  /** The path after /admin/ without a trailing slash: "", "media", "articles/<id>". */
  path: string;
  query: URLSearchParams;
  /** pathname + search, as pushed to history. */
  href: string;
  /** Increases on every navigation, also to the current address (a menu entry clicked again). */
  key: number;
}

type LeaveGuard = (from: DeskLocation, to: DeskLocation) => boolean;
type Listener = () => void;

const listeners = new Set<Listener>();
let guard: LeaveGuard | null = null;
let key = 0;
let snapshot: DeskLocation | null = null;

function locate(url: URL, at: number): DeskLocation {
  const inside = url.pathname.startsWith(deskBase) ? url.pathname.slice(deskBase.length) : "";
  return {path: inside.replace(/\/+$/, ""), query: new URLSearchParams(url.search), href: url.pathname + url.search, key: at};
}

function read(): DeskLocation {
  const url = new URL(window.location.href);
  if (!snapshot || snapshot.href !== url.pathname + url.search) snapshot = locate(url, key);
  return snapshot;
}

function notify() {
  key += 1;
  snapshot = locate(new URL(window.location.href), key);
  for (const listener of listeners) listener();
}

let watched = false;
function watchHistory() {
  if (watched) return;
  watched = true;
  let previous = window.location.pathname + window.location.search;
  window.addEventListener("popstate", () => {
    const next = locate(new URL(window.location.href), key + 1);
    const from = snapshot ?? locate(new URL(previous, window.location.origin), key);
    if (guard && next.href !== from.href && !guard(from, next)) {
      // The browser has already moved; put the address back on the screen still shown.
      window.history.pushState(window.history.state, "", from.href);
      return;
    }
    previous = next.href;
    notify();
  });
}

function subscribe(listener: Listener) {
  watchHistory();
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function useDeskLocation(): DeskLocation {
  return useSyncExternalStore(subscribe, read);
}

/** The address of a desk path with a query; empty values are left out. */
export function deskHref(path: string, query?: Readonly<Record<string, string | number | null | undefined>> | URLSearchParams): string {
  const params = query instanceof URLSearchParams ? new URLSearchParams(query) : new URLSearchParams();
  if (query && !(query instanceof URLSearchParams)) {
    for (const [name, value] of Object.entries(query)) if (value !== undefined && value !== null && value !== "") params.set(name, String(value));
  }
  const search = params.toString();
  return deskBase + path.replace(/^\/+/, "") + (search ? `?${search}` : "");
}

/**
 * The guard decides whether the reader may leave the current screen, usually by asking about
 * unsaved changes. One guard at a time; the returned function removes it.
 */
export function setLeaveGuard(next: LeaveGuard): () => void {
  guard = next;
  return () => { if (guard === next) guard = null; };
}

/**
 * Opens a desk address. Returns false when the leave guard kept the current screen. `replace`
 * rewrites the current history entry (filters typed into a list); `force` skips the guard for
 * moves that keep the current work on screen.
 */
export function navigate(to: string, options: {replace?: boolean; force?: boolean} = {}): boolean {
  const url = new URL(to, window.location.href);
  if (url.origin !== window.location.origin || !isDeskAddress(url)) {
    window.location.assign(url.href);
    return true;
  }
  const from = read();
  const next = locate(url, key + 1);
  if (!options.force && guard && next.href !== from.href && !guard(from, next)) return false;
  const replace = options.replace || next.href === from.href;
  window.history[replace ? "replaceState" : "pushState"](window.history.state, "", url.pathname + url.search + url.hash);
  notify();
  return true;
}

/** Desk screens, not the bundle, its chunks, the social images or the licence notices. */
export function isDeskAddress(url: URL): boolean {
  if (!url.pathname.startsWith(deskBase) && url.pathname !== "/admin") return false;
  const path = url.pathname.slice(deskBase.length);
  return !/^(?:chunks|social)\//.test(path) && !/\.[a-z0-9]+$/i.test(path);
}

/**
 * Plain left clicks on links to desk addresses become navigate() calls, so menus, list views,
 * pagination and row actions can be ordinary links that also open in a new tab.
 */
export function interceptDeskLinks(root: Document = document): () => void {
  const onClick = (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const anchor = event.target instanceof Element ? event.target.closest("a[href]") : null;
    if (!(anchor instanceof HTMLAnchorElement) || anchor.hasAttribute("download")) return;
    if (anchor.target && anchor.target !== "_self") return;
    const url = new URL(anchor.href, window.location.href);
    if (url.origin !== window.location.origin || !isDeskAddress(url)) return;
    // A link to the current address with only a fragment stays a jump within the page.
    if (url.hash && url.pathname + url.search === window.location.pathname + window.location.search) return;
    event.preventDefault();
    navigate(url.href);
  };
  root.addEventListener("click", onClick);
  return () => root.removeEventListener("click", onClick);
}
