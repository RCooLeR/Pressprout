import {createElement, useEffect, useState} from "react";
import type {CSSProperties, ReactNode} from "react";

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
 * Rebuild the mail's tables, typography and links as React elements. Never
 * mount the returned HTML, images, stylesheets or arbitrary attributes.
 */
export function HtmlPreview({html, label, lang}: {html: string; label: string; lang?: string}) {
  const body = new DOMParser().parseFromString(html, "text/html").body;
  const layout = !!body.querySelector("table");
  return <div className={`ps-mail-html-preview${layout ? " is-layout" : ""}`} role="document" aria-label={label}
    lang={lang} dir={body.ownerDocument.documentElement.dir || "auto"}>{Array.from(body.childNodes, previewNode)}</div>;
}

// Only properties used by the mail designer. In particular, no URL-bearing
// background, font or image properties are copied to the desk.
function previewStyle(node: HTMLElement): CSSProperties {
  const style: CSSProperties = {};
  const source = node.style;
  for (const property of ["color", "backgroundColor", "borderTopColor"] as const) {
    if (/^rgb\([\d, ]+\)$/.test(source[property])) style[property] = source[property];
  }
  for (const property of ["fontSize", "lineHeight", "padding", "maxWidth", "height", "borderRadius", "borderTopWidth"] as const) {
    if (/^\d+(?:\.\d+)?(?:px|%)?(?: \d+px){0,3}$/.test(source[property])) style[property] = source[property];
  }
  if (source.borderTopStyle === "solid") style.borderTopStyle = "solid";
  if (source.fontWeight === "bold" || source.fontWeight === "700") style.fontWeight = "bold";
  if (source.display === "inline-block") style.display = "inline-block";
  if (source.verticalAlign === "top") style.verticalAlign = "top";
  if (source.direction === "ltr" || source.direction === "rtl") style.direction = source.direction;
  if (source.width === "100%") style.width = "100%";
  const align = source.textAlign || node.getAttribute("align");
  if (align === "left" || align === "center" || align === "right") style.textAlign = align;
  return style;
}

function previewNode(node: ChildNode, index: number): ReactNode {
  if (node.nodeType === Node.TEXT_NODE) return node.textContent;
  if (!(node instanceof HTMLElement)) return null;
  const children = Array.from(node.childNodes, previewNode);
  switch (node.tagName) {
  case "DIV": {
    // The compiler puts desktop percentages in media queries. Reconstruct
    // them against the preview width without importing its stylesheet.
    const match = node.className.match(/(?:^|\s)mj-column-per-(\d{1,3}(?:-\d+)?)(?:\s|$)/);
    const width = Number(match?.[1].replace("-", "."));
    const style = previewStyle(node);
    if (width > 0 && width <= 100) {
      return <div key={index} className="ps-mail-preview-column"
        style={{...style, "--mail-column-width": width + "%"} as CSSProperties}>{children}</div>;
    }
    return <div key={index} style={style}>{children}</div>;
  }
  case "TABLE": case "TBODY": case "TR": case "TD": case "P":
    return createElement(node.tagName.toLowerCase(), {key: index, style: previewStyle(node),
      role: node.tagName === "TABLE" ? "presentation" : undefined}, children);
  case "IMG": return <span key={index} className="ps-mail-image">{node.getAttribute("alt") || "▧"}</span>;
  case "BR": return <br key={index}/>;
  case "A": {
    const href = node.getAttribute("href") ?? "";
    return /^https?:\/\//i.test(href) ? <a key={index} href={href} style={previewStyle(node)} target="_blank" rel="noopener noreferrer">{children}</a> : <span key={index}>{children}</span>;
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
