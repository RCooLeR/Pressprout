import {useEffect, useMemo, useRef, useState} from "react";
import type {RefObject} from "react";
import {api, APIError} from "../../../api";

// Editing presence for one open article: this tab joins the article's presence, renews it with
// heartbeats, reports where the editor is (a place path, never a value), holds the place the
// editor types in, and follows the live channel for other editors, their places and every saved
// revision. Places use the same keys as the "Keep my edits" merge: title, slug, block:<id>,
// value:<occurrence id>, and article for exclusive editing.

export type PresenceKind = "desk" | "key" | "agent";
export interface PresenceEditor {
  presence_id: string; actor_id: string; name: string; kind: PresenceKind;
  client?: string; focus?: string; saved_revision?: number;
}
export interface PresenceLock {path: string; presence_id: string; actor_id: string; taken_from?: string}
export interface SavedActor {actor_id: string; name: string; kind?: PresenceKind; client?: string}
export interface SavedEvent {revision: number; version: number; actor: SavedActor}

export type TakeoverResult = "taken" | "expired" | "forbidden" | "failed";

export interface EditingPresence {
  /** This tab's presence once joined. */
  self?: string;
  editors: PresenceEditor[];
  locks: PresenceLock[];
  exclusive: boolean;
  /** False while the live channel is unavailable. */
  available: boolean;
  /** The hold on a place when another tab has it. */
  heldByOther: (path: string) => {lock: PresenceLock; editor?: PresenceEditor} | undefined;
  /** Other tabs whose editor is in a place. */
  focusedBy: (path: string) => PresenceEditor[];
  takeOver: (path: string) => Promise<TakeoverResult>;
  /** With exclusive editing: the editor of another account who holds the article. */
  exclusiveHolder?: PresenceEditor;
  /** With exclusive editing: whether this tab holds the article. */
  holdsArticle: boolean;
}

export const articlePath = "article";
const renewAfter = 15_000;
const idleAfter = 10 * 60_000;

/** The place of an element: the nearest marked presence scope around it. */
export function presencePathAt(target: EventTarget | null): string | undefined {
  return target instanceof Element ? target.closest<HTMLElement>("[data-presence-path]")?.dataset.presencePath : undefined;
}

export function useEditingPresence({contentID, userID, canLock, root, onSaved, onChanged, onTaken}: {
  contentID?: string; userID?: string; canLock: boolean; root: RefObject<HTMLElement | null>;
  onSaved: (event: SavedEvent) => void; onChanged: () => void;
  onTaken: (path: string, by: PresenceEditor | undefined) => void;
}): EditingPresence {
  const [self, setSelf] = useState<string>();
  const [live, setLive] = useState<{editors: PresenceEditor[]; locks: PresenceLock[]; exclusive: boolean}>({editors: [], locks: [], exclusive: false});
  const [available, setAvailable] = useState(true);
  const handlers = useRef({onSaved, onChanged, onTaken});
  handlers.current = {onSaved, onChanged, onTaken};
  const allowed = useRef(canLock);
  allowed.current = canLock;
  const selfRef = useRef<string | undefined>(undefined);
  const focus = useRef<string | undefined>(undefined);
  const held = useRef(new Map<string, number>());
  const liveRef = useRef(live);
  liveRef.current = live;
  const activity = useRef(Date.now());
  const base = contentID ? `/content/${encodeURIComponent(contentID)}` : "";

  const rejoin = useRef<(() => Promise<boolean>) | undefined>(undefined);
  const take = async (path: string, takeOver: boolean): Promise<TakeoverResult> => {
    const id = selfRef.current;
    if (!id || !base) return "failed";
    held.current.set(path, Date.now());
    try {
      await api(`${base}/presence/${id}/locks/${encodeURIComponent(path)}`, "PUT", takeOver ? {take_over: true} : undefined);
      // A tab holds one place besides the article; the server released the others.
      if (path !== articlePath) for (const other of [...held.current.keys()]) if (other !== path && other !== articlePath) held.current.delete(other);
      return "taken";
    } catch (error) {
      held.current.delete(path);
      if (takeOver && error instanceof APIError) {
        if (error.status === 403) return "forbidden";
        if (error.status === 404) {
          if (selfRef.current === id) await rejoin.current?.();
          return "expired";
        }
      }
      return "failed";
    }
  };
  const release = (path: string) => {
    const id = selfRef.current;
    held.current.delete(path);
    if (id && base) void api(`${base}/presence/${id}/locks/${encodeURIComponent(path)}`, "DELETE").catch(() => undefined);
  };
  const takeRef = useRef(take);
  takeRef.current = take;
  const releaseRef = useRef(release);
  releaseRef.current = release;

  // Join, heartbeat and leave. Exclusive editing renews the article hold with the heartbeat while
  // the editor was active in the last ten minutes.
  useEffect(() => {
    if (!base) return;
    let stopped = false;
    let timer: number | undefined;
    let interval = renewAfter;
    const leave = (id: string) => {
      void fetch(`/api/v1${base}/presence/${id}`, {method: "DELETE", credentials: "same-origin", keepalive: true}).catch(() => undefined);
    };
    // False when this desk cannot join (no access, or a server without presence): stop trying.
    const requestJoin = async () => {
      try {
        const joined = await api<{presence_id?: unknown; heartbeat_seconds?: unknown}>(`${base}/presence`, "POST");
        if (typeof joined?.presence_id !== "string" || !/^[0-9a-f-]{36}$/.test(joined.presence_id)) {
          setAvailable(false);
          return false;
        }
        if (stopped) {
          leave(joined.presence_id);
          return true;
        }
        const seconds = Number(joined.heartbeat_seconds);
        interval = (Number.isFinite(seconds) ? Math.min(Math.max(5, seconds), 60) : 15) * 1000;
        held.current.clear();
        selfRef.current = joined.presence_id;
        setSelf(joined.presence_id);
        return true;
      } catch (error) {
        if (!stopped) setAvailable(false);
        return !(error instanceof APIError && error.status >= 400 && error.status < 500);
      }
    };
    // An expired heartbeat and an explicit takeover can race to replace the same presence.
    let joining: Promise<boolean> | undefined;
    const join = () => joining ??= requestJoin().finally(() => { joining = undefined; });
    rejoin.current = join;
    const renewArticle = async () => {
      const state = liveRef.current, id = selfRef.current;
      if (!state.exclusive || !allowed.current || !id) return;
      const lock = state.locks.find(candidate => candidate.path === articlePath);
      if (Date.now() - activity.current > idleAfter) {
        if (lock?.presence_id === id) releaseRef.current(articlePath);
        return;
      }
      if (!lock || lock.presence_id === id) await takeRef.current(articlePath, false);
    };
    const beat = async () => {
      const id = selfRef.current;
      if (!id) {
        if (!await join()) return;
      } else {
        try {
          await api(`${base}/presence/${id}`, "PUT", {focus: focus.current ?? null});
        } catch (error) {
          if (!stopped && selfRef.current === id && error instanceof APIError && error.status === 404) {
            selfRef.current = undefined;
            if (!await join()) return;
          }
        }
        await renewArticle();
      }
      if (!stopped) timer = window.setTimeout(() => void beat(), interval);
    };
    void beat();
    const hide = () => {
      const id = selfRef.current;
      selfRef.current = undefined;
      if (id) leave(id);
    };
    const show = (event: PageTransitionEvent) => {
      if (event.persisted && !stopped) {
        window.clearTimeout(timer);
        void beat();
      }
    };
    window.addEventListener("pagehide", hide);
    window.addEventListener("pageshow", show);
    return () => {
      stopped = true;
      rejoin.current = undefined;
      window.clearTimeout(timer);
      window.removeEventListener("pagehide", hide);
      window.removeEventListener("pageshow", show);
      hide();
      setSelf(undefined);
      setLive({editors: [], locks: [], exclusive: false});
    };
  }, [base]);

  // Where the editor is, and the place they type in.
  useEffect(() => {
    const element = root.current;
    if (!element || !base) return;
    let pending: number | undefined;
    const report = () => {
      const id = selfRef.current;
      if (id) void api(`${base}/presence/${id}`, "PUT", {focus: focus.current ?? null}).catch(() => undefined);
    };
    const moved = (event: FocusEvent) => {
      const path = presencePathAt(event.target);
      if (path === focus.current) return;
      const previous = focus.current;
      focus.current = path;
      if (previous && previous !== articlePath && held.current.has(previous)) releaseRef.current(previous);
      window.clearTimeout(pending);
      pending = window.setTimeout(report, 250);
    };
    const typed = (event: Event) => {
      activity.current = Date.now();
      const path = presencePathAt(event.target);
      if (!path || !allowed.current) return;
      const last = held.current.get(path);
      if (last === undefined || Date.now() - last > renewAfter) void takeRef.current(path, false);
    };
    const active = () => { activity.current = Date.now(); };
    element.addEventListener("focusin", moved);
    element.addEventListener("beforeinput", typed, true);
    element.addEventListener("input", typed, true);
    element.addEventListener("pointerdown", active, true);
    element.addEventListener("keydown", active, true);
    return () => {
      window.clearTimeout(pending);
      element.removeEventListener("focusin", moved);
      element.removeEventListener("beforeinput", typed, true);
      element.removeEventListener("input", typed, true);
      element.removeEventListener("pointerdown", active, true);
      element.removeEventListener("keydown", active, true);
    };
  }, [base, root]);

  // The live channel, once this tab has joined.
  const joined = self !== undefined;
  useEffect(() => {
    if (!base || !joined || typeof EventSource === "undefined") return;
    const source = new EventSource(`/api/v1${base}/live`);
    let first = true;
    source.addEventListener("presence", event => {
      // Each connection starts with a snapshot and omits saves before that snapshot.
      if (first) handlers.current.onChanged();
      first = false;
      setAvailable(true);
      const next = JSON.parse((event as MessageEvent<string>).data) as typeof live;
      const id = selfRef.current;
      if (id) {
        for (const lock of next.locks) {
          if (lock.taken_from === id && lock.presence_id !== id && held.current.has(lock.path)) {
            held.current.delete(lock.path);
            handlers.current.onTaken(lock.path, next.editors.find(editor => editor.presence_id === lock.presence_id));
          }
        }
        // Forget holds that ended, but not one taken a moment ago that the stream has not shown yet.
        for (const [path, since] of held.current) {
          if (Date.now() - since > 3000 && !next.locks.some(lock => lock.path === path && lock.presence_id === id)) held.current.delete(path);
        }
      }
      setLive(next);
    });
    source.addEventListener("saved", event => handlers.current.onSaved(JSON.parse((event as MessageEvent<string>).data) as SavedEvent));
    source.addEventListener("changed", () => handlers.current.onChanged());
    source.addEventListener("closed", () => {
      source.close();
      setAvailable(false);
    });
    source.onerror = () => {
      first = true;
      setAvailable(false);
    };
    return () => source.close();
  }, [base, joined]);

  // With exclusive editing, the first editor to open a free article holds it.
  useEffect(() => {
    if (!self || !live.exclusive || !canLock || live.locks.some(lock => lock.path === articlePath)) return;
    if (Date.now() - activity.current <= idleAfter) void takeRef.current(articlePath, false);
  }, [self, live, canLock]);

  return useMemo(() => {
    const byID = new Map(live.editors.map(editor => [editor.presence_id, editor]));
    const article = live.locks.find(lock => lock.path === articlePath);
    const holder = live.exclusive && article && article.presence_id !== self && article.actor_id !== userID ? byID.get(article.presence_id) : undefined;
    return {
      self, editors: live.editors, locks: live.locks, exclusive: live.exclusive, available,
      heldByOther: (path: string) => {
        const lock = live.locks.find(candidate => candidate.path === path && candidate.presence_id !== self);
        return lock && {lock, editor: byID.get(lock.presence_id)};
      },
      focusedBy: (path: string) => live.editors.filter(editor => editor.presence_id !== self && editor.focus === path),
      takeOver: async (path: string) => {
        const taken = await takeRef.current(path, true);
        // Show the place as this tab's at once; the stream confirms it within a poll.
        if (taken === "taken") setLive(previous => ({...previous, locks: previous.locks.map(lock => lock.path === path && self
          ? {...lock, presence_id: self, actor_id: userID ?? lock.actor_id, taken_from: lock.presence_id} : lock)}));
        return taken;
      },
      exclusiveHolder: available ? holder : undefined,
      holdsArticle: available && live.exclusive && !!article && article.presence_id === self,
    };
  }, [live, self, userID, available]);
}
