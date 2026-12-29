import {useCallback, useEffect, useRef, useState} from "react";
import {Notice, ScreenHeader, ScreenOptions, usePostBoxLayout} from "@rcooler/react-admin";
import {APIError, can, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {ItemGardenProvider} from "../../hooks/use-item-garden";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {deskTimeZone} from "../../desk-time";
import {DownloadTermsEditor} from "../../download-terms";
import {DownloadStatus} from "./download-access";
import {formatDownloadDate} from "./download-format";
import {DownloadGrants} from "./download-grants";
import {DownloadLimitsBox} from "./download-limits-box";
import {DownloadPassword} from "./download-password";
import {DownloadPublic} from "./download-public";
import {DownloadStatisticsBox} from "./download-statistics";
import {DownloadTitle} from "./download-title";
import {DownloadVersions} from "./download-versions";
import {accessLost, readDownload, revokeDownload} from "./downloads-api";
import type {DownloadDetail} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {BoxColumn} from "./ui/box-column";
import type {ColumnBox} from "./ui/box-column";

export const downloadBoxStorageKey = "pressprout.desk.download.boxes";

type Flash = {tone: "success" | "warning" | "error"; text: string};
type Parts = Record<string, boolean>;
const setPart = (set: (change: (previous: Parts) => Parts) => void, part: string, value: boolean) =>
  set(previous => previous[part] === value ? previous : {...previous, [part]: value});

// Edit download: the label and ID, then the versions, terms, grants and statistics boxes beside
// the status, limits and password boxes, collapsible and reorderable like the article editor's.
// The title, limits and version notes are edited in place at the revision the screen holds; a
// stale save takes the current download the server returns.
export function DownloadEdit({id, session, location, onDirty, onBusy, close}: {
  id: string; session: Session; location: DeskLocation;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const boxes = usePostBoxLayout({storageKey: downloadBoxStorageKey});
  const [detail, setDetail] = useState<DownloadDetail>();
  const [missing, setMissing] = useState(false);
  const [problem, setProblem] = useState("");
  const [flash, setFlash] = useState<Flash | undefined>(() => location.query.get("created") === "1"
    ? {tone: "success", text: t("Download created.")} : undefined);
  const [revision, setRevision] = useState(0);
  const [grantRevision, setGrantRevision] = useState(0);
  const [revoking, setRevoking] = useState(false);
  const [dirty, setDirty] = useState<Parts>({});
  const [busy, setBusy] = useState<Parts>({});
  const focusBox = location.query.get("box") === "statistics" ? "statistics" : "";

  // Stable across language changes: the boxes load in effects that depend on these callbacks,
  // and a new identity would reload them and drop unsaved terms.
  const latest = useRef({close, t});
  latest.current = {close, t};
  const signOut = useCallback(() => latest.current.close(latest.current.t("Your access to downloads changed. Sign in again.")), []);
  const deny = useCallback((error: unknown) => {
    if (!accessLost(error)) return false;
    signOut();
    return true;
  }, [signOut]);
  // Stable callbacks: the boxes report through effects that depend on them.
  const termsDirty = useCallback((value: boolean) => setPart(setDirty, "terms", value), []);
  const passwordDirty = useCallback((value: boolean) => setPart(setDirty, "password", value), []);
  const termsBusy = useCallback((value: boolean) => setPart(setBusy, "terms", value), []);
  const passwordBusy = useCallback((value: boolean) => setPart(setBusy, "password", value), []);
  const versionsBusy = useCallback((value: boolean) => setPart(setBusy, "versions", value), []);
  const versionsDirty = useCallback((value: boolean) => setPart(setDirty, "versions", value), []);
  const titleDirty = useCallback((value: boolean) => setPart(setDirty, "title", value), []);
  const titleBusy = useCallback((value: boolean) => setPart(setBusy, "title", value), []);
  const limitsDirty = useCallback((value: boolean) => setPart(setDirty, "limits", value), []);
  const limitsBusy = useCallback((value: boolean) => setPart(setBusy, "limits", value), []);
  const publicBusy = useCallback((value: boolean) => setPart(setBusy, "public", value), []);
  const grantsDirty = useCallback((value: boolean) => setPart(setDirty, "grants", value), []);
  const reload = useCallback(() => setRevision(previous => previous + 1), []);
  const stale = useCallback((current: DownloadDetail) => {
    setDetail(current);
    setFlash({tone: "warning", text: latest.current.t("The download changed elsewhere and was reloaded.")});
  }, []);

  useEffect(() => { onDirty(Object.values(dirty).some(Boolean)); }, [dirty, onDirty]);
  useEffect(() => { onBusy(revoking || Object.values(busy).some(Boolean)); }, [revoking, busy, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);

  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    readDownload(id, AbortSignal.any([request.signal, AbortSignal.timeout(15_000)])).then(found => {
      if (!request.signal.aborted) setDetail(found);
    }, error => {
      if (request.signal.aborted || deny(error)) return;
      if (error instanceof APIError && error.status === 404) setMissing(true);
      else setProblem(errorText(error));
    });
    return () => request.abort();
  }, [id, revision, deny]);

  useEffect(() => {
    if (!detail || !focusBox) return;
    if (boxes.isHidden(focusBox)) boxes.setHidden(focusBox, false);
    if (boxes.isCollapsed(focusBox)) boxes.toggle(focusBox);
    requestAnimationFrame(() => document.getElementById("download-statistics")?.scrollIntoView({block: "start"}));
    // Only when the screen opens with the address asking for the box.
  }, [!!detail]);

  const revoke = async () => {
    if (!detail || revoking || !window.confirm(t("Revoke “{label}”? Its grants stop working at once. This cannot be undone.", {label: detail.label}))) return;
    setRevoking(true);
    setFlash(undefined);
    try {
      await revokeDownload(detail.package_id);
      setFlash({tone: "success", text: t("Download revoked. Its grants no longer download.")});
      setRevision(previous => previous + 1);
      setGrantRevision(previous => previous + 1);
    } catch (error) {
      if (!deny(error)) setFlash({tone: "error", text: errorText(error)});
    } finally {
      setRevoking(false);
    }
  };

  const main: ColumnBox[] = detail ? [
    {id: "versions", title: t("Versions and files"), render: () => <ItemGardenProvider gardenID={detail.garden_id}><DownloadVersions detail={detail} session={session} deny={deny} onBusy={versionsBusy} onDirty={versionsDirty}
      onNotes={state => setDetail(previous => previous && {...previous, versions: previous.versions.map(file => file.version_id === state.version_id
        ? {...file, notes: state.notes, notes_revision: state.notes_revision} : file)})}
      onRemoved={(next, name) => { setDetail(next); setFlash({tone: "success", text: t("Version {name} removed.", {name})}); }}
      onChanged={(next, added) => { setDetail(next); setFlash({tone: "success", text: t(added === 1 ? "Version added." : "{count} versions added.", {count: added})}); }}/></ItemGardenProvider>},
    {id: "public", title: t("Public URL"), render: () => <DownloadPublic detail={detail} deny={deny} onBusy={publicBusy}
      disabled={revoking || Object.values(busy).some(Boolean) || !!(dirty.password || dirty.terms || dirty.limits)}
      onSaved={setDetail} onStale={stale}/>},
    {id: "terms", title: t("Download terms"), render: () => <DownloadTermsEditor key={detail.package_id} packageID={detail.package_id}
      onDenied={signOut} onDirty={termsDirty} onBusy={termsBusy} onSaved={reload}/>},
    {id: "grants", title: t("Grants"), render: () => <DownloadGrants canSearch={can(session, "users")} key={grantRevision} detail={detail} deny={deny} onDirty={grantsDirty} onChanged={reload}/>},
    {id: "statistics", title: t("Statistics"), anchor: "download-statistics", render: () => <DownloadStatisticsBox id={detail.package_id} deny={deny}/>},
  ] : [];
  const side: ColumnBox[] = detail ? [
    {id: "status", title: t("Status"), render: () => <DownloadStatus detail={detail} revoking={revoking} onRevoke={() => void revoke()}/>},
    {id: "limits", title: t("Limits"), render: () => <DownloadLimitsBox detail={detail} timeZone={session.site_dates?.time_zone || deskTimeZone()} deny={deny} onDirty={limitsDirty} onBusy={limitsBusy} onStale={stale}
      onSaved={(next, text) => { setDetail(next); setFlash({tone: "success", text}); }}/>},
    {id: "password", title: t("Password"), render: () => <DownloadPassword key={detail.package_id} detail={detail} deny={deny}
      onDirty={passwordDirty} onBusy={passwordBusy} onSaved={reload}/>},
  ] : [];

  return <main className="ps-main ps-download-edit" id="main">
    <ScreenHeader title={t("Edit download")} action={{label: t("Add new"), href: deskHref("downloads/new")}}
      meta={detail && <ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
        boxes={{legend: labels.boxes, onToggle: (key, checked) => boxes.setHidden(key, !checked),
          items: [...main, ...side].map(box => ({key: box.id, label: box.title, checked: !boxes.isHidden(box.id)}))}}/>}>
      {flash && <Notice tone={flash.tone} onDismiss={() => setFlash(undefined)} dismissLabel={labels.dismiss}>
        <p>{flash.text}</p>
      </Notice>}
    </ScreenHeader>
    {!detail && !missing && !problem && <p role="status">{t("Loading the download…")}</p>}
    {missing && <Notice tone="error" inline>
      <p>{t("This download does not exist on this site.")}</p>
      <p><a href={deskHref("downloads")}>{t("Back to all downloads")}</a></p>
    </Notice>}
    {problem && <Notice tone="error" inline>
      <p>{t("Could not load the download.")} <span lang="en">{problem}</span></p>
      <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button>
    </Notice>}
    {detail && <>
      <div className="ps-dl-heading">
        <DownloadTitle detail={detail} deny={deny} onDirty={titleDirty} onBusy={titleBusy} onStale={stale}
          onSaved={next => { setDetail(next); setFlash({tone: "success", text: t("Title saved.")}); }}/>
        <p className="ps-dl-lead">
          {t("Download ID")} <code>{detail.package_id}</code>
          {detail.created_at && <> · {t("created {date}", {date: formatDownloadDate(detail.created_at, locale)})}</>}
        </p>
      </div>
      <div className="ps-dl-columns">
        <BoxColumn className="ps-dl-main" label={t("Download contents")} boxes={main} state={boxes} labels={labels.postBox}/>
        <BoxColumn className="ps-dl-side" label={t("Download settings")} boxes={side} state={boxes} labels={labels.postBox}/>
      </div>
    </>}
  </main>;
}
