// Appearance → Themes: /admin/themes shows the installed themes as a grid (?theme=<id> opens a
// theme's details), /admin/themes/history lists every activation. Changes to the site's theme
// are reviewed with the release digest before they apply.
import {useCallback, useEffect, useMemo, useState} from "react";
import {NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {can, errorText, managedGardenFor} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import type {ThemeRelease} from "./themes-api";
import {loadAllReleases} from "./themes-api";
import type {ThemeEntry} from "./themes-catalog";
import {groupThemes, matchesSearch} from "./themes-catalog";
import {ThemeDetailsDialog} from "./theme-details";
import {ThemeGrid, useThemeName} from "./theme-grid";
import {installedIn, ThemeHistory} from "./theme-history";
import {ThemeReview} from "./theme-review";
import {themesMessages} from "./themes-messages";
import {useThemeDetails} from "./use-theme-details";
import {useThemeSelection} from "./use-theme-selection";

export const themesPath = "themes";
export const historyPath = "themes/history";
export const designPath = "themes/design";

export function designHref(release?: ThemeRelease) {
  return deskHref(designPath, release ? {version: release.version, digest: release.digest} : undefined);
}

function useInstalledReleases() {
  const [releases, setReleases] = useState<ThemeRelease[]>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setProblem("");
    loadAllReleases(controller.signal).then(setReleases, error => { if (!controller.signal.aborted) setProblem(errorText(error)); });
    return () => controller.abort();
  }, [attempt]);
  const retry = useCallback(() => { setReleases(undefined); setAttempt(value => value + 1); }, []);
  return {releases, problem, retry};
}

export function ThemesScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(themesMessages);
  const labels = useAdminPatternLabels();
  const {location, rest, session, activeGarden, setBusy} = context;
  const targetGarden = can(session, "themes") ? activeGarden : managedGardenFor(session, activeGarden, "themes");
  const subGarden = targetGarden && !targetGarden.main ? targetGarden : undefined;
  const targetGardenKey = subGarden?.key;
  const tab = rest === "" ? "installed" : rest === "history" ? "history" : "";
  const state = useThemeSelection(setBusy, targetGardenKey);
  const {selection, approval} = state;
  const inheritedFromName = useMemo(() => {
    const src = session.gardens?.find(g => g.garden_id === selection?.inherited_from_garden_id);
    return src ? src.name : undefined;
  }, [session.gardens, selection?.inherited_from_garden_id]);
  const {releases, problem: catalogProblem, retry: retryCatalog} = useInstalledReleases();
  const [search, setSearch] = useState("");
  const entries = useMemo(() => releases && selection ? groupThemes(releases, selection) : [], [releases, selection]);
  const openID = tab === "installed" ? location.query.get("theme") ?? "" : "";
  const openIndex = entries.findIndex(entry => entry.id === openID);
  const open = openIndex >= 0 ? entries[openIndex] : undefined;
  const candidate = open?.releases.find(release => release.digest === location.query.get("release")) ?? open?.current;
  const themeDetails = useThemeDetails(useMemo(() => {
    const wanted = entries.map(entry => entry.current);
    if (candidate && !wanted.includes(candidate)) wanted.push(candidate);
    return wanted;
  }, [entries, candidate]));
  const themeName = useThemeName();
  const nameOf = (entry: ThemeEntry) => themeName(entry, themeDetails.details(entry.current));
  const filtered = entries.filter(entry => {
    const details = themeDetails.details(entry.current);
    return matchesSearch(search, nameOf(entry), entry.id, details?.author, details?.description);
  });
  const missingPrevious = releases && selection?.previous && !installedIn(releases)(selection.previous) ? selection.previous : undefined;
  const disabled = state.busy || !selection;
  const detailsHref = (entry: ThemeEntry) => deskHref(themesPath, {theme: entry.id});
  const closeDetails = () => navigate(deskHref(themesPath), {replace: true});
  const releaseName = (release: ThemeRelease) => {
    const entry = entries.find(item => item.id === release.id);
    return entry && nameOf(entry);
  };
  const activate = (release: ThemeRelease) => state.review({action: "activate", release});
  const rollback = () => selection && state.review({action: "rollback", release: selection.previous});
  const review = approval && <ThemeReview approval={approval} busy={state.busy} gardenName={subGarden?.name}
    name={approval.release ? releaseName(approval.release) : undefined} onApply={() => void state.apply()} onCancel={state.cancel}/>;
  const loading = (!selection && !state.readProblem) || (!releases && !catalogProblem);

  const outcome = <>
    {state.notice && <Notice tone={state.notice.startsWith("The theme selection changed") ? "warning" : "success"}
      onDismiss={state.dismissNotice} dismissLabel={labels.dismiss}>
      <p>{t(state.notice)}</p>
    </Notice>}
    {state.writeProblem && <Notice tone="error"><p>{t("Could not update the theme selection.")} <span lang="en">{state.writeProblem}</span></p></Notice>}
  </>;

  return <main className="ps-main ps-themes" id="main" aria-busy={loading}>
    <ScreenHeader title={t("Themes")} actions={<>
      {entries.length > 0 && <span className="ps-theme-count" aria-label={t("{count} installed themes", {count: entries.length})}>{entries.length}</span>}
      {tab === "installed" && <label className="ps-theme-search">
        <span className="rc-visually-hidden">{t("Search installed themes")}</span>
        <input type="search" placeholder={t("Search installed themes")} value={search} onChange={event => setSearch(event.target.value)}/>
      </label>}
    </>}>
      {tab && <NavTabs className="ps-theme-tabs" label={t("Theme screens")} items={[
        {key: "installed", label: t("Installed themes"), href: deskHref(themesPath), current: tab === "installed"},
        {key: "history", label: t("Activation history"), href: deskHref(historyPath), current: tab === "history"},
      ]}/>}
    </ScreenHeader>
    {!open && outcome}
    {subGarden && <Notice tone="info" inline>
      <p>
        {t("Managing theme for garden {garden} ({address}).", {garden: subGarden.name, address: subGarden.full_address})}{" "}
        {selection?.inherited
          ? t("Currently inheriting the theme from {source}. Activating or customizing a theme overrides it only for this garden.", {source: inheritedFromName ?? t("Main site")})
          : t("This garden uses its own theme override independent of the main site.")}
      </p>
    </Notice>}
    {state.readProblem && <Notice tone="error">
      <p>{t("Could not load the theme selection.")} <span lang="en">{state.readProblem}</span></p>
      <button type="button" className="rc-button" onClick={state.refresh}>{t("Retry")}</button>
    </Notice>}
    {catalogProblem && <Notice tone="error">
      <p>{t("Could not load installed theme releases.")} <span lang="en">{catalogProblem}</span></p>
      <button type="button" className="rc-button" onClick={retryCatalog}>{t("Retry loading theme releases")}</button>
    </Notice>}
    {selection && tab && <div className="ps-theme-selection" role="group" aria-label={t("Theme selection")}>
      <span>{t("Active theme:")} <strong>{selection.active ? `${releaseName(selection.active) ?? selection.active.id} ${selection.active.version}` : t("Default theme")}</strong>{selection.inherited && <> <span className="ps-theme-chip is-quiet">{t("Inherited")}</span></>}</span>
      {state.canRollback && <span>{t("Previous theme:")} <strong>{selection.previous ?
        `${releaseName(selection.previous) ?? selection.previous.id} ${selection.previous.version}` : t("Default theme")}</strong></span>}
      {state.canRollback && <button type="button" className="rc-button" disabled={disabled || !!missingPrevious} aria-pressed={approval?.action === "rollback"}
        onClick={rollback}>{t("Review rollback")}</button>}
      {missingPrevious && <span>{t("Reinstall this exact release to roll back.")} <code>{missingPrevious.id}@{missingPrevious.version} · {missingPrevious.digest}</code></span>}
      {subGarden && !selection.inherited && <button type="button" className="rc-button" disabled={disabled} aria-pressed={approval?.action === "inherit"}
        onClick={() => state.review({action: "inherit", release: null})}>{t("Reset to inherited theme")}</button>}
      {selection.active && (!subGarden || !selection.inherited) && <button type="button" className="rc-button" disabled={disabled} aria-pressed={approval?.action === "restore-default"}
        onClick={() => state.review({action: "restore-default", release: null})}>{t("Review restore to default")}</button>}
      <button type="button" className="rc-button" disabled={disabled} onClick={() => { state.dismissNotice(); state.refresh(); }}>
        {t("Refresh theme selection")}</button>
    </div>}
    {!open && review}
    {loading && <p role="status" className="ps-theme-loading">{labels.listTable.loading}</p>}
    {!loading && selection && releases && tab === "installed" && <ThemeGrid entries={filtered} builtInActive={!selection.active}
      details={themeDetails.details} problem={themeDetails.problem} disabled={disabled} onActivate={activate}
      detailsHref={detailsHref} designHref={designHref} searching={search.trim() !== ""}/>}
    {selection && releases && tab === "history" && <ThemeHistory selection={selection} gardenKey={targetGardenKey} disabled={disabled}
      nameOf={releaseName} installed={installedIn(releases)} onActivate={activate} onRollback={rollback} designHref={designHref}/>}
    {!tab && <Notice tone="error">
      <p>{t("This address names no theme screen.")} <a href={deskHref(themesPath)}>{t("Installed themes")}</a></p>
    </Notice>}
    {open && candidate && <ThemeDetailsDialog key={open.id} entry={{...open, current:candidate}} details={themeDetails.details(candidate)}
      onChoose={release => {
        state.cancel();
        navigate(deskHref(themesPath, {theme: open.id, release: release.digest}), {replace:true});
      }}
      problem={themeDetails.problem(candidate)} onRetry={() => themeDetails.retry(candidate)} selection={selection}
      disabled={disabled} onActivate={activate} onClose={closeDetails} review={<>{outcome}{review}</>}
      onStep={entries.length > 1 ? delta => navigate(detailsHref(entries[(openIndex + delta + entries.length) % entries.length]), {replace: true}) : undefined}
      canPreview={Boolean(session.can_preview)} designHref={designHref}
      parentHref={id => entries.some(entry => entry.id === id) ? deskHref(themesPath, {theme: id}) : undefined}/>}
  </main>;
}
