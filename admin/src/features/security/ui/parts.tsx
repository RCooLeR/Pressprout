import {useCallback, useEffect, useState} from "react";
import type {ReactNode} from "react";

// Small product-neutral pieces of the Security screens. Extraction candidates for
// @rcooler/react-admin (see the session note): StatusPill, StatTiles, RelativeTime, ConfirmButton,
// useResource and useRefreshEvery. Tools › Mail has its own StatusPill, ConfirmButton and useNow with the same
// intent; extraction should merge them.

export type StatusTone = "ok" | "bad" | "warn" | "neutral";

/** A status word in a coloured pill that also differs in lightness, not hue alone. */
export function StatusPill({tone, children}: {tone: StatusTone; children: ReactNode}) {
  return <span className={`ps-security-pill is-${tone}`}>{children}</span>;
}

export interface StatTile {key: string; value: ReactNode; label: ReactNode; tone?: StatusTone; href?: string;}

/** A row of headline figures, each optionally a link to its screen. */
export function StatTiles({label, tiles}: {label: string; tiles: readonly StatTile[]}) {
  return <ul className="ps-security-tiles" aria-label={label}>
    {tiles.map(tile => {
      // A status word ("Detect only") gets a smaller size than a figure so it never breaks mid-word in a narrow tile.
      const body = <><strong className={typeof tile.value === "string" && /\p{L}/u.test(tile.value) ? "is-text" : undefined}>{tile.value}</strong><span>{tile.label}</span></>;
      return <li key={tile.key} className={`ps-security-tile${tile.tone ? ` is-${tile.tone}` : ""}`}>
        {tile.href ? <a href={tile.href}>{body}</a> : body}
      </li>;
    })}
  </ul>;
}

/** "3 minutes ago", "in 2 hours": the distance from now in the reader's language. */
export function formatRelative(time: Date, now: Date, locale: string): string {
  const seconds = (time.getTime() - now.getTime()) / 1000;
  if (!Number.isFinite(seconds)) return "—";
  const format = new Intl.RelativeTimeFormat(locale, {numeric: "auto"});
  for (const [unit, size] of [["day", 86400], ["hour", 3600], ["minute", 60]] as const) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit);
  }
  return format.format(Math.round(seconds), "second");
}

/** The current time, refreshed every interval so relative times stay true. */
export function useNow(intervalMs = 30_000) {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), intervalMs);
    return () => window.clearInterval(timer);
  }, [intervalMs]);
  return now;
}

/** A relative time with its exact value as the title and machine-readable value. */
export function RelativeTime({value, now, locale}: {value: string; now: Date; locale: string}) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return <span>—</span>;
  return <time dateTime={value} title={new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "medium"}).format(date)}>
    {formatRelative(date, now, locale)}
  </time>;
}

/** A destructive action that asks once more in place before it runs. */
export function ConfirmButton({label, question, confirmLabel, cancelLabel, disabled, onConfirm, ariaLabel}: {
  label: string; question: string; confirmLabel: string; cancelLabel: string; disabled?: boolean; onConfirm: () => void; ariaLabel?: string;
}) {
  const [asking, setAsking] = useState(false);
  if (!asking) return <button type="button" className="rc-button" aria-label={ariaLabel} disabled={disabled} onClick={() => setAsking(true)}>{label}</button>;
  return <span className="ps-security-confirm" role="group" aria-label={question}>
    <span>{question}</span>
    <button type="button" className="rc-button ps-security-danger" disabled={disabled} onClick={() => { setAsking(false); onConfirm(); }}>{confirmLabel}</button>
    <button type="button" className="rc-button" onClick={() => setAsking(false)}>{cancelLabel}</button>
  </span>;
}

export interface Resource<T> {
  data?: T;
  error?: unknown;
  loading: boolean;
  reload: () => void;
  /** Replaces the data with a value the server returned after a change. */
  replace: (value: T) => void;
}

/** Loads one resource, aborting stale requests; reload repeats the same request. */
export function useResource<T>(load: ((signal: AbortSignal) => Promise<T>) | undefined): Resource<T> {
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<{attempt: number; data?: T; error?: unknown}>();
  useEffect(() => {
    if (!load) return;
    const controller = new AbortController();
    load(controller.signal).then(
      data => { if (!controller.signal.aborted) setState({attempt, data}); },
      error => { if (!controller.signal.aborted) setState(previous => ({attempt, data: previous?.data, error})); });
    return () => controller.abort();
  }, [attempt, load]);
  const reload = useCallback(() => setAttempt(value => value + 1), []);
  const replace = useCallback((data: T) => setState(previous => ({attempt: previous?.attempt ?? 0, data})), []);
  return {data: state?.data, error: state?.attempt === attempt ? state.error : undefined, loading: Boolean(load) && state?.attempt !== attempt, reload, replace};
}

/** Calls refresh every interval while active and the page is visible. */
export function useRefreshEvery(refresh: () => void, intervalMs: number, active: boolean) {
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") refresh(); }, intervalMs);
    return () => window.clearInterval(timer);
  }, [refresh, intervalMs, active]);
}
