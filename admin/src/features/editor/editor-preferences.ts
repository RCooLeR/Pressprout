// The signed-in account's edit screen preferences, kept on the server (GET/PUT
// /session/preferences/editor) so they follow the account between browsers, as WordPress keeps
// box order, closed and hidden boxes per user: a box layout per content type ("default" for types
// without their own) and the classic or block editor last chosen per article. One store serves the
// page: it loads once per account, applies changes at once and saves them shortly after, replaying
// them on a newer version when another window saved first. Values this browser kept before
// (localStorage) move to the server on the first load and are then removed. When the server cannot
// be reached, changes last for the page only.
import {useEffect, useSyncExternalStore} from "react";
import {api, APIError} from "../../api";

export type EditorChoice = "classic" | "block";
export interface BoxLayout {order?: string[]; collapsed?: string[]; opened?: string[]; hidden?: string[]}
export interface EditorPreferences {
  boxes?: Record<string, BoxLayout>;
  editors?: {content_id: string; editor: EditorChoice}[];
}
interface Status {version: number; preferences: EditorPreferences}
export interface PreferencesState {status: "idle" | "loading" | "ready" | "offline"; preferences: EditorPreferences}

/** Browser keys the desk used before the server kept these preferences. */
export const legacyBoxesKey = "pressprout.desk.editor.boxes";
export const legacyModeKey = "pressprout.desk.editor.mode";
export const defaultLayoutKey = "default";
/** Boxes that start collapsed in the layout the desk always had; a saved layout without them had them open. */
const legacyCollapsedByDefault = ["tools", "field-data"];
const boxID = /^[a-z0-9][a-z0-9:_-]{0,127}$/;
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const maxBoxes = 128, maxLayouts = 256, maxChoices = 200, saveDelay = 400;

let account = "";
let version = 0;
let state: PreferencesState = {status: "idle", preferences: {}};
let pending: ((preferences: EditorPreferences) => EditorPreferences)[] = [];
let timer: number | undefined;
let saving: Promise<void> | undefined;
const listeners = new Set<() => void>();

function publish(next: PreferencesState) {
  state = next;
  for (const listener of listeners) listener();
}

const list = (value: unknown, limit = maxBoxes) => Array.isArray(value)
  ? [...new Set(value.filter((item): item is string => typeof item === "string" && boxID.test(item)))].slice(0, limit) : [];

function cleanLayout(value: unknown): BoxLayout {
  const record = typeof value === "object" && value !== null ? value as Record<string, unknown> : {};
  const layout: BoxLayout = {};
  for (const key of ["order", "collapsed", "opened", "hidden"] as const) {
    const items = list(record[key]);
    if (items.length) layout[key] = items;
  }
  return layout;
}

/** Keeps a document within the server's limits, so a desk bug cannot make every save fail. */
export function cleanPreferences(value: EditorPreferences): EditorPreferences {
  const result: EditorPreferences = {};
  const boxes = Object.entries(value.boxes ?? {}).filter(([key]) => key === defaultLayoutKey || uuid.test(key)).slice(0, maxLayouts);
  if (boxes.length) result.boxes = Object.fromEntries(boxes.map(([key, layout]) => [key, cleanLayout(layout)]));
  const seen = new Set<string>();
  const editors = (value.editors ?? []).filter(choice => uuid.test(choice.content_id) && (choice.editor === "classic" || choice.editor === "block") &&
    !seen.has(choice.content_id) && seen.add(choice.content_id)).slice(0, maxChoices);
  if (editors.length) result.editors = editors;
  return result;
}

/** What this browser kept before; undefined when there is nothing to move. */
export function legacyPreferences(storage: Pick<Storage, "getItem"> | undefined = safeStorage()): EditorPreferences | undefined {
  if (!storage) return undefined;
  const result: EditorPreferences = {};
  try {
    const stored: unknown = JSON.parse(storage.getItem(legacyBoxesKey) ?? "null");
    if (typeof stored === "object" && stored !== null) {
      const layout = cleanLayout(stored);
      const opened = legacyCollapsedByDefault.filter(id => !layout.collapsed?.includes(id));
      if (opened.length) layout.opened = opened;
      result.boxes = {[defaultLayoutKey]: layout};
    }
  } catch { /* An unreadable layout is not moved. */ }
  try {
    const stored: unknown = JSON.parse(storage.getItem(legacyModeKey) ?? "[]");
    const editors = Array.isArray(stored) ? stored.filter((entry): entry is [string, EditorChoice] => Array.isArray(entry) &&
      typeof entry[0] === "string" && uuid.test(entry[0].toLowerCase()) && (entry[1] === "classic" || entry[1] === "block"))
      .map(([id, editor]) => ({content_id: id.toLowerCase(), editor})) : [];
    if (editors.length) result.editors = editors;
  } catch { /* Unreadable choices are not moved. */ }
  return result.boxes || result.editors ? cleanPreferences(result) : undefined;
}

function safeStorage(): Storage | undefined {
  try { return window.localStorage; } catch { return undefined; }
}

function clearLegacy() {
  const storage = safeStorage();
  try { storage?.removeItem(legacyBoxesKey); storage?.removeItem(legacyModeKey); } catch { /* Nothing else depends on them. */ }
}

const read = (signal?: AbortSignal) => api<Status>("/session/preferences/editor", "GET", undefined, undefined, signal);
const write = (preferences: EditorPreferences, expected: number) => api<Status>("/session/preferences/editor", "PUT", preferences, expected);

function validStatus(value: unknown): value is Status {
  const status = value as Status | null;
  return typeof status?.version === "number" && typeof status.preferences === "object" && status.preferences !== null;
}

async function load(owner: string) {
  try {
    const status = await read();
    if (owner !== account) return;
    if (!validStatus(status)) throw new Error("Invalid editor preferences.");
    version = status.version;
    let preferences = cleanPreferences(status.preferences);
    const legacy = version === 0 ? legacyPreferences() : undefined;
    if (legacy) {
      preferences = legacy;
      try {
        const saved = await write(legacy, 0);
        if (owner !== account) return;
        version = saved.version;
        clearLegacy();
      } catch (error) {
        // Another window may have moved them first; read what it saved.
        if (!(error instanceof APIError && error.status === 412)) throw error;
        const latest = await read();
        if (owner !== account) return;
        version = latest.version;
        preferences = cleanPreferences(latest.preferences);
        clearLegacy();
      }
    }
    // Changes made while loading still apply.
    const queued = pending;
    publish({status: "ready", preferences: queued.reduce((current, change) => change(current), preferences)});
    if (queued.length) schedule();
  } catch {
    if (owner === account) publish({...state, status: "offline"});
  }
}

/** Starts loading the account's preferences once; a different account starts afresh. */
export function useEditorPreferences(owner: string): PreferencesState {
  useEffect(() => {
    if (!owner || owner === account) return;
    account = owner; version = 0; pending = [];
    window.clearTimeout(timer);
    publish({status: "loading", preferences: {}});
    void load(owner);
  }, [owner]);
  return useSyncExternalStore(subscribe, () => state);
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** Applies a change now and saves it shortly after (only when the server is reachable). */
export function updateEditorPreferences(change: (preferences: EditorPreferences) => EditorPreferences) {
  publish({...state, preferences: cleanPreferences(change(state.preferences))});
  if (state.status === "offline" || !account) return;
  pending.push(change);
  if (state.status === "ready") schedule();
}

function schedule() {
  window.clearTimeout(timer);
  timer = window.setTimeout(() => { void flush(); }, saveDelay);
}

async function flush() {
  if (saving) { await saving; }
  if (!pending.length || state.status !== "ready") return;
  const owner = account;
  const changes = pending;
  pending = [];
  saving = (async () => {
    let base = state.preferences;
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        const saved = await write(cleanPreferences(base), version);
        if (owner === account) version = saved.version;
        return;
      } catch (error) {
        if (owner !== account) return;
        if (!(error instanceof APIError && error.status === 412)) break;
        // Another window saved first: start from its document and replay these changes.
        const latest = await read().catch(() => undefined);
        if (!latest || !validStatus(latest) || owner !== account) break;
        version = latest.version;
        base = changes.reduce((current, change) => change(current), cleanPreferences(latest.preferences));
        publish({...state, preferences: pending.reduce((current, change) => change(current), base)});
      }
    }
    // The page keeps the layout; the next change tries again.
    if (owner === account) pending = [...changes, ...pending];
  })();
  try { await saving; } finally { saving = undefined; }
}

/** Saves queued changes now, for tests and before leaving. */
export function flushEditorPreferences() {
  window.clearTimeout(timer);
  return flush();
}

/** The editor this account last chose for an article, once the preferences are loaded. */
export function rememberedEditor(preferences: EditorPreferences, articleID: string): EditorChoice | undefined {
  const id = articleID.toLowerCase();
  return id ? preferences.editors?.find(choice => choice.content_id === id)?.editor : undefined;
}

export function rememberEditor(articleID: string, editor: EditorChoice) {
  const id = articleID.toLowerCase();
  if (!uuid.test(id)) return;
  updateEditorPreferences(preferences => ({...preferences,
    editors: [{content_id: id, editor}, ...(preferences.editors ?? []).filter(choice => choice.content_id !== id)].slice(0, maxChoices)}));
}

/** The account key the store is loaded for: its site and user, else its name. */
export function preferencesAccount(session: {site_id?: string; user_id?: string; username: string}) {
  return session.user_id ? `${session.site_id ?? ""}:${session.user_id}` : session.username;
}
