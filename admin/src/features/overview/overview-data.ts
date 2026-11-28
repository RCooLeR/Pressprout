import {createContext, useContext, useEffect, useState, useSyncExternalStore} from "react";
import {APIError, api, errorText} from "../../api";

// The overview's requests. Every widget reads its own addresses, so a failing endpoint leaves an
// error in that widget only. Widgets that need the same address (the review queue for the
// attention card and At a glance) share one request per visit of the screen. Leaving the screen
// aborts what is still loading; coming back reads everything again.

export type Summary<T> =
  | {state: "idle"}
  | {state: "loading"}
  | {state: "ready"; data: T}
  | {state: "failed"; detail: string; status?: number};

type Listener = () => void;

export class SummaryStore {
  private entries = new Map<string, Summary<unknown>>();
  private requests = new Map<string, AbortController>();
  private listeners = new Set<Listener>();

  subscribe = (listener: Listener) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  get(path: string): Summary<unknown> | undefined {
    return this.entries.get(path);
  }

  /** Starts the request for an address unless it is loading or loaded. */
  load(path: string) {
    if (this.entries.has(path)) return;
    const request = new AbortController();
    this.requests.set(path, request);
    this.set(path, {state: "loading"});
    api<unknown>(path, "GET", undefined, undefined, request.signal).then(data => {
      if (!request.signal.aborted) this.set(path, {state: "ready", data});
    }, (error: unknown) => {
      if (request.signal.aborted) return;
      this.set(path, {state: "failed", detail: errorText(error), status: error instanceof APIError ? error.status : undefined});
    }).finally(() => {
      if (this.requests.get(path) === request) this.requests.delete(path);
    });
  }

  /** Reads the addresses again, such as after a failure or a change made on the overview. */
  reload(paths: readonly string[]) {
    for (const path of paths) {
      this.requests.get(path)?.abort();
      this.requests.delete(path);
      this.entries.delete(path);
    }
    for (const path of paths) this.load(path);
  }

  /** Reads again every loaded address that starts with one of the prefixes. */
  reloadMatching(prefixes: readonly string[]) {
    this.reload([...this.entries.keys()].filter(path => prefixes.some(prefix => path.startsWith(prefix))));
  }

  /** Aborts what is still loading and forgets it, so a later load starts again. */
  close() {
    for (const [path, request] of this.requests) {
      request.abort();
      this.entries.delete(path);
    }
    this.requests.clear();
  }

  private set(path: string, entry: Summary<unknown>) {
    this.entries.set(path, entry);
    for (const listener of this.listeners) listener();
  }
}

const SummaryContext = createContext<SummaryStore | null>(null);
export const SummaryProvider = SummaryContext.Provider;

/** One store for one visit of the screen, closed when the screen unmounts. */
export function useSummaryStore() {
  const [store] = useState(() => new SummaryStore());
  useEffect(() => () => store.close(), [store]);
  return store;
}

export function useSummaries() {
  const store = useContext(SummaryContext);
  if (!store) throw new Error("useSummary needs a SummaryProvider");
  return store;
}

const loading: Summary<never> = {state: "loading"};
const idle: Summary<never> = {state: "idle"};

/** The address's response; null asks for nothing and stays idle. */
export function useSummary<T>(path: string | null): Summary<T> {
  const store = useSummaries();
  useEffect(() => { if (path) store.load(path); }, [store, path]);
  const entry = useSyncExternalStore(store.subscribe, () => path ? store.get(path) : idle);
  return (entry ?? loading) as Summary<T>;
}

/** The first failure among the summaries, for a widget that needs all of them. */
export function firstFailure(...summaries: Summary<unknown>[]) {
  return summaries.find((summary): summary is Extract<Summary<unknown>, {state: "failed"}> => summary.state === "failed");
}
