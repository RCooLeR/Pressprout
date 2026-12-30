// Activation history: every generation of the site's theme selection, newest first, with who made
// the change and when (recorded from schema 226). The previous row offers the rollback; older rows
// can be activated again, which starts a new generation.
import {useEffect, useState} from "react";
import {ListTable} from "@rcooler/react-admin";
import type {ListColumn, RowAction} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {formatDeskDateTime} from "../../desk-time";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {ThemeActivation, ThemeRelease, ThemeSelection} from "./themes-api";
import {loadHistory} from "./themes-api";
import {isVisualTheme, sameRelease} from "./themes-catalog";
import {themesMessages} from "./themes-messages";

export interface ThemeHistoryProps {
  selection?: ThemeSelection;
  gardenKey?: string;
  /** The display name of an installed theme; undefined while unknown. */
  nameOf: (release: ThemeRelease) => string | undefined;
  installed: (release: ThemeRelease) => boolean;
  disabled: boolean;
  onActivate: (release: ThemeRelease) => void;
  onRollback: () => void;
  designHref: (release: ThemeRelease) => string;
}

export function ThemeHistory({selection, gardenKey, nameOf, installed, disabled, onActivate, onRollback, designHref}: ThemeHistoryProps) {
  const t = useMessages(themesMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [rows, setRows] = useState<ThemeActivation[]>([]);
  const [next, setNext] = useState("");
  const [request, setRequest] = useState({before: "", generation: ""});
  const [loading, setLoading] = useState(true);
  const [problem, setProblem] = useState("");
  const generation = selection ? String(selection.generation) : "";

  // A new generation (an activation from this screen) restarts the list from the top.
  useEffect(() => { setRequest({before: "", generation}); }, [generation, gardenKey]);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setProblem("");
    loadHistory(request.before, controller.signal, gardenKey).then(page => {
      if (controller.signal.aborted) return;
      setRows(previous => request.before ? [...previous, ...page.items] : page.items);
      setNext(page.next ?? "");
    }, error => { if (!controller.signal.aborted) setProblem(errorText(error)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [request, gardenKey]);

  const name = (row: ThemeActivation) => row.mode === "inherit"
    ? t("Inherited theme")
    : row.release ? nameOf(row.release) ?? (isVisualTheme(row.release.id) ? t("Site design") : row.release.id) : t("Default theme");
  const isActive = (row: ThemeActivation) => String(row.generation) === generation;
  // Rollback restores the generation just below the active one.
  const previousGeneration = rows.length > 1 && String(rows[0].generation) === generation ? String(rows[1].generation) : "";
  const isPrevious = (row: ThemeActivation) => String(row.generation) === previousGeneration;
  const columns: ListColumn<ThemeActivation>[] = [
    {key: "theme", header: t("Theme"), primary: true, render: row => <>
      <strong>{name(row)}</strong>
      {isActive(row) && <span className="ps-theme-chip">{t("Active")}</span>}
      {isPrevious(row) && <span className="ps-theme-chip is-quiet">{t("Previous")}</span>}
      {row.release && !installed(row.release) && <span className="ps-theme-muted"> · {t("no longer installed")}</span>}
    </>},
    {key: "release", header: t("Release"), render: row => row.release
      ? <>{row.release.version} <code className="ps-theme-muted" title={row.release.digest}>{row.release.digest.slice(0, 8)}…</code></>
      : <span className="ps-theme-muted">{t("Built-in templates")}</span>},
    {key: "actor", header: t("Changed by"), render: row => row.actor ? row.actor : <span className="ps-theme-muted">
      {row.actor_id ? t("Erased account") : t("Command line or an earlier version")}</span>},
    {key: "time", header: t("Activated"), render: row => row.activated_at
      ? <time dateTime={row.activated_at}>{formatDeskDateTime(row.activated_at, locale)}</time>
      : <span className="ps-theme-muted">{t("Not recorded")}</span>},
    {key: "generation", header: t("Generation"), render: row => <code>{String(row.generation)}</code>},
  ];
  const rowActions = (row: ThemeActivation): RowAction[] => {
    if (isActive(row)) return [];
    const actions: RowAction[] = [];
    const release = row.release;
    if (isPrevious(row)) actions.push({key: "rollback", label: t("Review rollback"), onSelect: onRollback, disabled: disabled || (!!release && !installed(release))});
    else if (release && installed(release)) actions.push({key: "activate", label: t("Activate again"), disabled,
      ariaLabel: t("Activate {name} again", {name: name(row)}), onSelect: () => onActivate(release)});
    if (release && isVisualTheme(release.id) && installed(release)) {
      actions.push({key: "design", label: t("Edit design"), href: designHref(release)});
    }
    return actions;
  };

  return <div className="ps-theme-history">
    <ListTable label={t("Theme activations, newest first")} rows={rows} rowKey={row => String(row.generation)} columns={columns}
      rowActions={rowActions} loading={loading && !rows.length} labels={labels.listTable}
      empty={t("The site has never changed its theme: the default theme is active.")}
      problem={problem ? <p role="alert">{t("Could not load the activation history.")} <span lang="en">{problem}</span>{" "}
        <button type="button" className="rc-button" onClick={() => setRequest({...request})}>{t("Retry")}</button></p> : undefined}/>
    {next && !problem && <button type="button" className="rc-button ps-theme-more" disabled={loading}
      onClick={() => setRequest({before: next, generation})}>{t("Load older activations")}</button>}
    <p className="ps-theme-muted">{t("Rollback restores the release before the active one. Activating an earlier row starts a new generation; the history keeps every change.")}</p>
  </div>;
}

/** True when the release is in the list of installed releases. */
export function installedIn(releases: readonly ThemeRelease[]) {
  return (release: ThemeRelease) => releases.some(known => sameRelease(known, release));
}
