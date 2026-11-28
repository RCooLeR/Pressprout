import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {ThemeRelease, ThemeSelection} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {themeMessages} from "./theme-messages";
import {ThemeDesign} from "./theme-design";
import {ThemeReleaseBrowser, ThemeReleaseIdentity} from "./theme-release-browser";

const selectionPath = "/themes/selection";
type ProposedChange = {action:"activate"; release:ThemeRelease} | {action:"rollback"; release:ThemeRelease | null};
type Notice = "Theme release activated." | "The previous release was restored." | "The default theme was restored." |
  "The theme selection changed. Review the updated releases before applying a change.";

function sameRelease(left: ThemeRelease | null | undefined, right: ThemeRelease) {
  return !!left && left.id === right.id && left.version === right.version && left.digest === right.digest;
}

export function Themes({onBusy,siteID}: {onBusy: (busy: boolean) => void; siteID?:string}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(themeMessages);
  const [selection, setSelection] = useState<ThemeSelection>();
  const [reload, setReload] = useState(0);
  const [readProblem, setReadProblem] = useState("");
  const [writeProblem, setWriteProblem] = useState("");
  const [notice, setNotice] = useState<Notice>();
  const [approval, setApproval] = useState<ProposedChange>();
  const [busy, setBusy] = useState(false);
  const [designBusy, setDesignBusy] = useState(false);
  const [designRelease, setDesignRelease] = useState<ThemeRelease>();
  const [releaseRefresh, setReleaseRefresh] = useState(0);
  const mutation = useRef<AbortController>(null);
  const approvalHeading = useRef<HTMLHeadingElement>(null);
  const canRollback = selection && String(selection.generation) !== "0";
  const disabled = busy || designBusy;
  const siteHex = siteID?.replaceAll("-","").toLowerCase();
  const designID = siteHex && `pressprout-visual.s${siteHex.slice(0,16)}.s${siteHex.slice(16)}`;

  useEffect(() => {
    const controller = new AbortController();
    void api<ThemeSelection>(selectionPath, "GET", undefined, undefined, controller.signal).then(result => {
      if (!controller.signal.aborted) setSelection(result);
    }).catch(error => {
      if (!controller.signal.aborted) setReadProblem(errorText(error));
    });
    return () => controller.abort();
  }, [reload]);
  useEffect(() => {onBusy(disabled);},[disabled,onBusy]);
  useEffect(() => () => {mutation.current?.abort();onBusy(false);},[onBusy]);
  useEffect(() => {
    if (approval) approvalHeading.current?.focus();
  }, [approval]);

  function refreshSelection() {
    setApproval(undefined);
    setSelection(undefined);
    setReadProblem("");
    setReload(value => value + 1);
  }
  function review(change: ProposedChange) {
    setNotice(undefined);
    setWriteProblem("");
    setApproval(change);
  }
  async function apply() {
    if (!selection || !approval || disabled || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    setNotice(undefined);
    setWriteProblem("");
    const rollback = approval.action === "rollback";
    try {
      const saved = await api<ThemeSelection>(rollback ? selectionPath + "/rollback" : selectionPath,
        rollback ? "POST" : "PUT", rollback ? {} : approval.release, selection.generation, controller.signal);
      if (controller.signal.aborted) return;
      setSelection(saved);
      setApproval(undefined);
      setNotice(rollback ? (saved.active ? "The previous release was restored." : "The default theme was restored.") : "Theme release activated.");
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof APIError && error.status === 412) {
        setNotice("The theme selection changed. Review the updated releases before applying a change.");
      } else setWriteProblem(errorText(error));
      // Re-read the authoritative selection after any ambiguous write. The
      // operator must review again before any further update.
      refreshSelection();
    } finally {
      if (!controller.signal.aborted) {
        mutation.current = null;
        setBusy(false);
      }
    }
  }

  return <main className="ps-main" id="main" lang={locale}>
    <h1>{t("Themes")}</h1>
    <section className="ps-panel" aria-labelledby="theme-selection-heading">
      <h2 id="theme-selection-heading">{t("Theme selection")}</h2>
      {!selection && !readProblem && <p role="status">{t("Loading the theme selection…")}</p>}
      {readProblem && <p role="alert">{t("Could not load the theme selection.")} <span lang="en">{readProblem}</span></p>}
      {selection && <dl className="ps-facts">
        <div><dt>{t("Active release")}</dt>
          <dd>{selection.active ? <ThemeReleaseIdentity release={selection.active}/> : t("Default theme")}</dd></div>
        <div><dt>{t("Previous release")}</dt>
          <dd>{selection.previous ? <ThemeReleaseIdentity release={selection.previous}/> : t(canRollback ? "Default theme" : "No release selected")}</dd></div>
        <div><dt>{t("Selection generation")}</dt><dd><code>{String(selection.generation)}</code></dd></div>
        {selection.actor_id && <div><dt>{t("Changed by")}</dt><dd><code>{selection.actor_id}</code></dd></div>}
      </dl>}
      <div className="ps-actions">
        <button type="button" disabled={disabled || (!selection && !readProblem)} onClick={() => {
          setNotice(undefined);
          setWriteProblem("");
          refreshSelection();
        }}>{t("Refresh theme selection")}</button>
        {canRollback && <button type="button" disabled={disabled} aria-pressed={approval?.action === "rollback"}
          onClick={() => review({action:"rollback", release:selection.previous})}>{t("Review rollback")}</button>}
      </div>
      {notice && <p role="status">{t(notice)}</p>}
      {writeProblem && <p role="alert">{t("Could not update the theme selection.")} <span lang="en">{writeProblem}</span></p>}
    </section>
    {approval && <section className="ps-panel" aria-labelledby="theme-approval-heading">
      <h2 id="theme-approval-heading" ref={approvalHeading} tabIndex={-1}>{t("Review theme change")}</h2>
      {approval.release ? <ThemeReleaseIdentity release={approval.release}/> : <p>{t("Default theme")}</p>}
      <p>{t("This changes the active theme for the entire site.")}</p>
      <div className="ps-actions">
        <button type="button" className="ps-primary" disabled={disabled} onClick={() => void apply()}>
          {t(approval.action === "rollback" ? (approval.release ? "Restore the previous release" : "Restore the default theme") : "Activate this release")}
        </button>
        <button type="button" disabled={disabled} onClick={() => setApproval(undefined)}>{t("Cancel theme change")}</button>
      </div>
      {busy && <p role="status">{t("Updating the theme selection…")}</p>}
    </section>}
    <ThemeDesign disabled={disabled || !selection} active={selection?.active} editing={designRelease}
      onBusy={setDesignBusy} onSaved={()=>setReleaseRefresh(value=>value+1)} review={release=>review({action:"activate",release})}/>
    <ThemeReleaseBrowser key={releaseRefresh} disabled={disabled || !selection} actionLabel="Review activation of {id} {version}"
      selected={release => approval?.action === "activate" && sameRelease(approval.release, release)}
      unavailable={release => sameRelease(selection?.active, release)}
      openDesign={release=>{if (release.id === designID) setDesignRelease({...release});}}
      hasDesign={release=>release.id === designID}
      choose={release => review({action:"activate", release})}/>
  </main>;
}
