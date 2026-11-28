import type {ReactNode} from "react";

// A small state chip (Active, Expired, Terms, Password). Product-neutral: an extraction
// candidate for @rcooler/react-admin, beside the users feature's StatusBadge.

export type BadgeTone = "ok" | "info" | "warn" | "off";

export function Badge({tone = "ok", title, children}: {tone?: BadgeTone; title?: string; children: ReactNode}) {
  return <span className={`ps-dl-badge is-${tone}`} title={title}>{children}</span>;
}
