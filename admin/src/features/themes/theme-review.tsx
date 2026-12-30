// The confirmation step before the site's or garden's theme changes: the exact release and digest,
// what the change does, and the button that applies it with the generation the reader reviewed.
import {useEffect, useRef} from "react";
import {useMessages} from "../../desk-language";
import {themesMessages} from "./themes-messages";
import type {ProposedChange} from "./use-theme-selection";

export function ThemeReview({approval, name, gardenName, busy, disableApply, onApply, onCancel}: {
  approval: ProposedChange;
  /** The theme's display name, when the release is known. */
  name?: string;
  /** Set when editing a sub-garden's theme rather than the main site. */
  gardenName?: string;
  busy: boolean;
  disableApply?: boolean;
  onApply: () => void;
  onCancel: () => void;
}) {
  const t = useMessages(themesMessages);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, [approval]);
  const release = approval.release;
  const label = release ? `${name ?? release.id} ${release.version}` : t("Default theme");
  const scopeNote = gardenName
    ? t("This changes the active theme only for the garden {garden}.", {garden: gardenName})
    : t("This changes the active theme for the entire site.");
  const summary = approval.action === "inherit"
    ? t("Inherit the parent or main site's theme.")
    : approval.action === "activate"
      ? t("Activate {theme}.", {theme: label})
      : release
        ? t("Restore {theme}, the previous release.", {theme: label})
        : t("Restore the default theme.");
  const buttonLabel = approval.action === "inherit"
    ? t("Use inherited theme")
    : approval.action !== "activate"
      ? t(release ? "Restore the previous release" : "Restore the default theme")
      : t("Activate this release");
  return <section className="ps-theme-review" aria-labelledby="ps-theme-review-heading">
    <h2 id="ps-theme-review-heading" ref={heading} tabIndex={-1}>{t("Review theme change")}</h2>
    <p>{summary} {scopeNote}</p>
    {release && <p className="ps-theme-review-digest">
      <span>{t("Theme")} <code>{release.id}</code> <code>{release.version}</code></span>
      <span>{t("Theme release digest")} <code>{release.digest}</code></span>
    </p>}
    <div className="ps-theme-review-actions">
      <button type="button" className="rc-button rc-button-primary" disabled={busy || disableApply} onClick={onApply}>
        {buttonLabel}
      </button>
      <button type="button" className="rc-button" disabled={busy} onClick={onCancel}>{t("Cancel theme change")}</button>
    </div>
    {busy && <p role="status">{t("Updating the theme selection…")}</p>}
  </section>;
}
