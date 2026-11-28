import {useEffect, useState} from "react";
import type {ReactNode} from "react";

// Small product-neutral pieces of the mail screens. Extraction candidates for
// @rcooler/react-admin (see the session note): StatusPill, DateTime, formatRelative,
// HtmlPreview, ConfirmButton and useNow.

export type StatusTone = "ok" | "bad" | "warn" | "neutral";

/** A status word in a coloured pill that also differs in lightness, not hue alone. */
export function StatusPill({tone, children}: {tone: StatusTone; children: ReactNode}) {
  return <span className={`ps-mail-pill is-${tone}`}>{children}</span>;
}

/** A time in the reader's language with its machine-readable value. */
export function DateTime({value, locale, style = "medium"}: {value: string; locale: string; style?: "medium" | "short"}) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return <span>—</span>;
  return <time dateTime={value} title={date.toISOString()}>
    {new Intl.DateTimeFormat(locale, {dateStyle: style, timeStyle: style === "short" ? "short" : "medium"}).format(date)}
  </time>;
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

/**
 * The body of a simple HTML document as React elements: paragraphs, line breaks and http(s)
 * links keep their structure, every other element only its text. The markup is parsed into an
 * inert document (no scripts run, nothing loads) and never inserted as HTML, so the desk's
 * content security policy, which allows no frames or inline styles, needs no exception.
 */
export function HtmlPreview({html, label, lang}: {html: string; label: string; lang?: string}) {
  const body = new DOMParser().parseFromString(html, "text/html").body;
  return <div className="ps-mail-html-preview" role="document" aria-label={label} lang={lang}>{Array.from(body.childNodes, previewNode)}</div>;
}

function previewNode(node: ChildNode, index: number): ReactNode {
  if (node.nodeType === Node.TEXT_NODE) return node.textContent;
  if (!(node instanceof Element)) return null;
  const children = Array.from(node.childNodes, previewNode);
  switch (node.tagName) {
  case "P": return <p key={index}>{children}</p>;
  case "BR": return <br key={index}/>;
  case "A": {
    const href = node.getAttribute("href") ?? "";
    return /^https?:\/\//i.test(href) ? <a key={index} href={href} target="_blank" rel="noopener noreferrer">{children}</a> : <span key={index}>{children}</span>;
  }
  default: return <span key={index}>{children}</span>;
  }
}

/** A destructive action that asks once more in place before it runs. */
export function ConfirmButton({label, question, confirmLabel, cancelLabel, disabled, onConfirm}: {
  label: string; question: string; confirmLabel: string; cancelLabel: string; disabled?: boolean; onConfirm: () => void;
}) {
  const [asking, setAsking] = useState(false);
  if (!asking) return <button type="button" className="rc-button ps-mail-danger-link" disabled={disabled} onClick={() => setAsking(true)}>{label}</button>;
  return <div className="ps-mail-confirm" role="group" aria-label={question}>
    <p>{question}</p>
    <div className="ps-mail-actions">
      <button type="button" className="rc-button ps-mail-danger" disabled={disabled} onClick={() => { setAsking(false); onConfirm(); }}>{confirmLabel}</button>
      <button type="button" className="rc-button" onClick={() => setAsking(false)}>{cancelLabel}</button>
    </div>
  </div>;
}
