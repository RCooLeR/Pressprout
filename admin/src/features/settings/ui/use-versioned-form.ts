// A settings form over one versioned resource: load it, edit a draft, save with If-Match, and on a
// 409 or 412 keep the draft and offer the latest saved copy. Product-neutral (the app supplies the
// request function and every text); an extraction candidate for @rcooler/react-admin.
import {useCallback, useEffect, useRef, useState} from "react";
import type {Dispatch, SetStateAction} from "react";

export type VersionTag = number | string | {toString(): string};
export type FetchResource<R> = (method: "GET" | "PUT", body: unknown, version: VersionTag | undefined, signal: AbortSignal) => Promise<R>;

export interface VersionedFormOptions<R extends {version: VersionTag}, D> {
  request: FetchResource<R>;
  toDraft: (saved: R) => D;
  /** Equal fingerprints mean no unsaved change. */
  fingerprint: (draft: D) => string;
  onDirty?: (dirty: boolean) => void;
  onBusy?: (busy: boolean) => void;
  /** True for the status codes that mean "changed elsewhere". */
  isConflict: (error: unknown) => boolean;
}

export interface VersionedForm<R, D> {
  saved?: R;
  draft?: D;
  setDraft: Dispatch<SetStateAction<D | undefined>>;
  dirty: boolean;
  pending: boolean;
  loadFailed: boolean;
  /** The last save: "saved", or the error that stopped it. */
  outcome?: {saved: true} | {saved: false; error: unknown};
  conflict: boolean;
  latest?: R;
  retry: () => void;
  save: (body: (draft: D, saved: R) => unknown) => Promise<boolean>;
  /** Loads the latest saved copy while a conflict is shown. */
  review: () => Promise<void>;
  /** Keeps the draft on top of the latest copy; merge rebases it when given. */
  keepMine: (merge?: (draft: D, previous: R, latest: R) => D) => void;
  takeLatest: () => void;
  clearOutcome: () => void;
}

export function useVersionedForm<R extends {version: VersionTag}, D>(options: VersionedFormOptions<R, D>): VersionedForm<R, D> {
  const latestOptions = useRef(options);
  latestOptions.current = options;
  const [saved, setSaved] = useState<R>();
  const [draft, setDraft] = useState<D>();
  const [attempt, setAttempt] = useState(0);
  const [loadFailed, setLoadFailed] = useState(false);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<VersionedForm<R, D>["outcome"]>();
  const [conflict, setConflict] = useState(false);
  const [latest, setLatest] = useState<R>();
  const active = useRef<AbortController | null>(null);
  const dirty = draft !== undefined && saved !== undefined &&
    options.fingerprint(draft) !== options.fingerprint(options.toDraft(saved));

  useEffect(() => {
    const controller = new AbortController();
    setLoadFailed(false);
    latestOptions.current.request("GET", undefined, undefined, controller.signal).then(value => {
      if (controller.signal.aborted) return;
      setSaved(value);
      setDraft(latestOptions.current.toDraft(value));
    }, () => {
      if (!controller.signal.aborted) setLoadFailed(true);
    });
    return () => controller.abort();
  }, [attempt]);
  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => { options.onDirty?.(dirty); }, [dirty, options.onDirty]);
  useEffect(() => () => latestOptions.current.onDirty?.(false), []);
  useEffect(() => { options.onBusy?.(pending); }, [pending, options.onBusy]);
  useEffect(() => () => latestOptions.current.onBusy?.(false), []);

  const save = useCallback(async (body: (draft: D, saved: R) => unknown) => {
    if (!draft || !saved || pending || conflict) return false;
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    setOutcome(undefined);
    try {
      const receipt = await latestOptions.current.request("PUT", body(draft, saved), saved.version, controller.signal);
      if (controller.signal.aborted) return false;
      setSaved(receipt);
      setDraft(latestOptions.current.toDraft(receipt));
      setOutcome({saved: true});
      return true;
    } catch (error) {
      if (controller.signal.aborted) return false;
      if (latestOptions.current.isConflict(error)) setConflict(true);
      else setOutcome({saved: false, error});
      return false;
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }, [draft, saved, pending, conflict]);

  const review = useCallback(async () => {
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    setOutcome(undefined);
    try {
      const value = await latestOptions.current.request("GET", undefined, undefined, controller.signal);
      if (!controller.signal.aborted) setLatest(value);
    } catch (error) {
      if (!controller.signal.aborted) setOutcome({saved: false, error});
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }, []);

  const keepMine = useCallback((merge?: (draft: D, previous: R, latest: R) => D) => {
    if (!latest || !saved) return;
    setDraft(current => current && merge ? merge(current, saved, latest) : current);
    setSaved(latest);
    setLatest(undefined);
    setConflict(false);
  }, [latest, saved]);

  const takeLatest = useCallback(() => {
    if (!latest) return;
    setSaved(latest);
    setDraft(latestOptions.current.toDraft(latest));
    setLatest(undefined);
    setConflict(false);
  }, [latest]);

  return {saved, draft, setDraft, dirty, pending, loadFailed, outcome, conflict, latest,
    retry: () => setAttempt(value => value + 1), save, review, keepMine, takeLatest, clearOutcome: () => setOutcome(undefined)};
}
