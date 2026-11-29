// Appearance → Themes grid: one card per installed theme, the active theme first, then a tile
// that explains how themes are installed (the operator's command line, not the desk).
import {useState} from "react";
import {useMessages} from "../../desk-language";
import type {ThemeDetails, ThemeRelease} from "./themes-api";
import {screenshotURL} from "./themes-api";
import type {ThemeEntry} from "./themes-catalog";
import {monogram} from "./themes-catalog";
import {themesMessages} from "./themes-messages";
import {customizeHref} from "./themes-paths";

export interface ThemeGridProps {
  entries: readonly ThemeEntry[];
  /** No release is active: the host's built-in templates render. */
  builtInActive: boolean;
  details: (release: ThemeRelease | undefined) => ThemeDetails | undefined;
  problem: (release: ThemeRelease | undefined) => string | undefined;
  disabled: boolean;
  onActivate: (release: ThemeRelease) => void;
  detailsHref: (entry: ThemeEntry) => string;
  designHref: (release: ThemeRelease) => string;
  searching: boolean;
}

export function useThemeName() {
  const t = useMessages(themesMessages);
  return (entry: Pick<ThemeEntry, "id" | "visual" | "customized">, details?: Pick<ThemeDetails, "name">) =>
    details?.name ?? (entry.visual ? t("Site design") : entry.customized ? t("Customized theme") : entry.id);
}

export function ThemeGrid({entries, builtInActive, details, problem, disabled, onActivate, detailsHref, designHref, searching}: ThemeGridProps) {
  const t = useMessages(themesMessages);
  return <div className="ps-theme-grid">
    {builtInActive && !searching && <article className="ps-theme-card is-active" aria-labelledby="ps-theme-built-in">
      <div className="ps-theme-shot"><span className="ps-theme-monogram" aria-hidden="true"><strong>P</strong></span></div>
      <div className="ps-theme-card-footer">
        <div className="ps-theme-card-title">
          <h2 id="ps-theme-built-in"><span className="ps-theme-active-label">{t("Active:")}</span> {t("Default theme")}</h2>
          <p className="ps-theme-card-meta">{t("The templates built into Pressprout")}</p>
        </div>
      </div>
    </article>}
    {entries.map(entry => <ThemeCard key={entry.id} entry={entry} details={details(entry.current)} problem={problem(entry.current)}
      disabled={disabled} onActivate={onActivate} detailsHref={detailsHref(entry)} designHref={designHref(entry.current)}/>)}
    {searching && !entries.length && <p className="ps-theme-none" role="status">{t("No installed theme matches your search.")}</p>}
    {!searching && <div className="ps-theme-add">
      <h2>{t("Add a theme")}</h2>
      <p>{t("Themes are installed by the site operator. Install a package on the server, then reload this screen.")}</p>
      <code>pressprout theme install --source &lt;directory&gt;</code>
      <p className="ps-theme-muted">{t("A child theme names its parent release in theme.json and inherits the templates, messages, assets and menu locations it does not replace.")}</p>
    </div>}
  </div>;
}

function ThemeCard({entry, details, problem, disabled, onActivate, detailsHref, designHref}: {
  entry: ThemeEntry;
  details?: ThemeDetails;
  problem?: string;
  disabled: boolean;
  onActivate: (release: ThemeRelease) => void;
  detailsHref: string;
  designHref: string;
}) {
  const t = useMessages(themesMessages);
  const name = useThemeName()(entry, details);
  const [broken, setBroken] = useState(false);
  const parent = details?.parents[0];
  const headingID = `ps-theme-${entry.id.replaceAll(".", "-")}`;
  const releaseCount = entry.releases.length;
  return <article className={entry.active ? "ps-theme-card is-active" : "ps-theme-card"} aria-labelledby={headingID} data-theme-id={entry.id}>
    <a className="ps-theme-shot" href={detailsHref} aria-label={t("Theme details: {name}", {name})}>
      {details?.screenshot && !broken
        ? <img src={screenshotURL(entry.current)} alt="" loading="lazy" decoding="async" onError={() => setBroken(true)}/>
        : <span className="ps-theme-monogram" aria-hidden="true"><strong>{monogram(name)}</strong>
          {!details?.screenshot && details && <span>{t("No screenshot")}</span>}</span>}
      <span className="ps-theme-shot-hint" aria-hidden="true">{t("Theme details")}</span>
      {parent && <span className="ps-theme-tag">{t("Child of {name}", {name: `${parent.name ?? parent.id} ${parent.version}`})}</span>}
    </a>
    <div className="ps-theme-card-footer">
      <div className="ps-theme-card-title">
        <h2 id={headingID}>{entry.active && <span className="ps-theme-active-label">{t("Active:")} </span>}{name}</h2>
        <p className="ps-theme-card-meta">{releaseCount > 1 ? t("{version} · {count} releases", {version: entry.current.version, count: releaseCount}) : entry.current.version}
          {details?.author && <> · {t("by {author}", {author: details.author})}</>}</p>
        {problem && <p className="ps-theme-card-meta ps-theme-problem">{t("This release could not be read.")}</p>}
      </div>
      <div className="ps-theme-card-actions">
        {!entry.active && <button type="button" className="rc-button rc-button-primary" disabled={disabled}
          aria-label={t("Activate {name}", {name})} onClick={() => onActivate(entry.current)}>{t("Activate")}</button>}
        {entry.visual
          ? <a className="rc-button" href={designHref}>{t("Edit design")}</a>
          : entry.customized
            ? <a className="rc-button" href={customizeHref(entry.current)}>{t("Edit customization")}</a>
            : <a className="rc-button" href={detailsHref} aria-label={t("Theme details: {name}", {name})}>{t("Theme details")}</a>}
        {entry.active && !entry.visual && !entry.customized && !!details?.tokens?.length &&
          <a className="rc-button" href={customizeHref()}>{t("Customize")}</a>}
      </div>
    </div>
  </article>;
}
