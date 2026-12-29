import {useCallback, useEffect, useId, useRef, useState} from "react";
import {ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {activeJob, changeImportJob, checkExport, maxACFBytes, maxExportBytes, maxMappingBytes, readImportJob, startImportJob} from "./import-api";
import type {ImportDetail, ImportJob, ImportJobAction, ImportLine, ImportReport, InventoryResult} from "./import-api";
import {ImportHistory, JobProgress, jobLine, useFollowedJob, useImportJobs} from "./import-jobs";
import {toolsMessages} from "./tools-messages";
import {FileDrop, ProgressBar, StatGrid, StepList, formatBytes} from "./ui/parts";
import type {FileDropLabels} from "./ui/parts";

type Message = keyof typeof toolsMessages;
type Problem = {message: Message; detail?: string; tone?: "error" | "info"};
const outcomeLabels: Record<string, Message> = {created: "Created", updated: "Updated", unchanged: "Unchanged", conflict: "Conflicts", rejected: "Rejected"};
const itemOutcomeLabels: Record<string, Message> = {created: "Created", updated: "Updated", unchanged: "Unchanged", conflict: "Conflict", rejected: "Rejected"};
const reviewOutcomes = new Set(["conflict", "rejected"]);
const detailLimit = 50;

const tooLarge = (file: File | undefined, limit: number) => !!file && file.size > limit;

// Tools › Import: a WordPress export (WXR) in three steps. Checking uploads the export and shows
// its inventory without writing anything; importing uploads it with its mapping (and a ZIP of the
// uploads folder for attachments) as a background job the server runs and this screen follows;
// the result lists the outcome counts and the items that need review. Recent imports can be
// stopped, resumed from their checkpoints or discarded.
export function ImportScreen({session, onBusy}: {session?: Session; onBusy: (busy: boolean) => void}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const publishID = useId();
  const [wxr, setWxr] = useState<File>();
  const [acf, setAcf] = useState<File>();
  const [mapping, setMapping] = useState<File>();
  const [uploads, setUploads] = useState<File>();
  const [publish, setPublish] = useState(false);
  const [pathTemplates, setPathTemplates] = useState(false);
  const [inventory, setInventory] = useState<InventoryResult>();
  const [checking, setChecking] = useState<number>();
  const [uploading, setUploading] = useState<number>();
  const [resumeAttempt, setResumeAttempt] = useState(0);
  const [followed, setFollowed] = useState<string>();
  const [viewed, setViewed] = useState<ImportJob>();
  const [result, setResult] = useState<ImportLine>();
  const [problem, setProblem] = useState<Problem>();
  const [acting, setActing] = useState(false);
  const active = useRef<AbortController | null>(null);
  const jobs = useImportJobs();
  const settled = useCallback(() => jobs.refresh(), [jobs.refresh]);
  const job = useFollowedJob(followed, resumeAttempt, settled);
  const running = !!job && activeJob(job);
  const busy = checking !== undefined || uploading !== undefined;
  const maxUploads = jobs.list?.max_uploads_bytes ?? 0;
  // The server counts binary units and names the limit in GB, as the other limits here.
  const uploadsLimit = `${new Intl.NumberFormat(locale).format(Math.round(maxUploads / 1024 ** 3))} GB`;
  const exportMiB = session?.limits?.max_wxr_import_mib ?? Math.round(maxExportBytes / (1024 * 1024));
  const exportLimitBytes = exportMiB * 1024 * 1024;
  const exportLimitLabel = `${exportMiB} MiB`;
  const filesTooLarge = tooLarge(wxr, exportLimitBytes) || tooLarge(acf, maxACFBytes) || tooLarge(mapping, maxMappingBytes) ||
    (!!maxUploads && tooLarge(uploads, maxUploads));
  const shown = viewed ? jobLine(viewed) : job ? jobLine(job) : result;

  const busyListener = useRef(onBusy);
  busyListener.current = onBusy;
  // Only an upload in progress holds the screen: a started job keeps running on the server.
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  useEffect(() => () => { active.current?.abort(); busyListener.current(false); }, []);
  // Coming back to the screen follows the import that is still running.
  useEffect(() => {
    if (followed || !jobs.list) return;
    const current = jobs.list.items.find(activeJob);
    if (current) setFollowed(current.job_id);
  }, [jobs.list, followed]);

  const fileLabels = (limit: string, bytes: number): FileDropLabels => ({
    choose: t("Choose file"), replace: t("Choose another file"), drop: t("Drop a file here or choose one."),
    detail: file => file.size > bytes
      ? <span className="rc-form-error">{t("Choose a file of at most {size}.", {size: limit})}</span> : formatBytes(file.size, locale),
  });
  const failure = (error: unknown, message: Message) => {
    if (error instanceof DOMException && error.name === "AbortError") {
      setProblem({message: "The import stopped before it finished. Run it again to resume.", tone: "info"});
    } else if (error instanceof APIError && error.status === 409) {
      setProblem({message: "Another import is running on this server. Try again when it finishes."});
    } else {
      setProblem({message, detail: errorText(error)});
    }
  };
  // A new export or ACF file needs a new check and starts a new result.
  const chooseSource = (update: () => void) => {
    update();
    setInventory(undefined);
    setResult(undefined);
    setProblem(undefined);
  };

  async function check() {
    if (!wxr || busy || filesTooLarge) return;
    const controller = new AbortController();
    active.current = controller;
    setProblem(undefined);
    setResult(undefined);
    setChecking(0);
    try {
      const checked = await checkExport({wxr, acf, mapping}, fraction => setChecking(fraction), controller.signal);
      if (!controller.signal.aborted) setInventory(checked);
    } catch (error) {
      if (!controller.signal.aborted) failure(error, "The export could not be checked.");
    } finally {
      if (active.current === controller) { active.current = null; setChecking(undefined); }
    }
  }

  async function run() {
    if (!wxr || !mapping || !inventory || busy || running || filesTooLarge) return;
    const controller = new AbortController();
    active.current = controller;
    setProblem(undefined);
    setResult(undefined);
    setViewed(undefined);
    setUploading(0);
    try {
      const started = await startImportJob({wxr, acf, mapping, publish, uploads: jobs.list?.attachments ? uploads : undefined,
        pathTemplates: publish && pathTemplates}, fraction => setUploading(fraction), controller.signal);
      setFollowed(started.job_id);
      jobs.setAfter(undefined);
      jobs.refresh();
    } catch (error) {
      failure(error, "The import could not start.");
    } finally {
      if (active.current === controller) active.current = null;
      setUploading(undefined);
    }
  }

  async function act(target: ImportJob, action: ImportJobAction) {
    setActing(true);
    setProblem(undefined);
    try {
      const changed = await changeImportJob(target.job_id, action);
      if (action === "resume") {
        setViewed(undefined);
        setFollowed(changed.job_id);
        setResumeAttempt(value => value + 1);
      }
      if (action === "discard" && viewed?.job_id === target.job_id) setViewed(undefined);
      jobs.refresh();
    } catch (error) {
      failure(error, "The import could not be changed.");
    } finally { setActing(false); }
  }

  async function view(target: ImportJob) {
    try { setViewed(await readImportJob(target.job_id)); }
    catch (error) { failure(error, "The import could not be loaded."); }
  }

  const steps = [
    {key: "check", label: t("Check the export"), state: inventory || shown ? "done" : "current"},
    {key: "import", label: t("Map and import"), state: shown ? "done" : inventory || running ? "current" : "todo"},
    {key: "review", label: t("Review the result"), state: shown ? "current" : "todo"},
  ] as const;
  const total = inventory?.inventory.items ?? 0;
  return <main id="main" className="ps-main ps-tools-screen ps-import" lang={locale}>
    <ScreenHeader title={t("Import")}>
      <p className="ps-screen-lead">{t("Bring articles from a WordPress export (WXR). Check the export first: nothing is written until you import. Running the same import again resumes it and reports drafts edited here as conflicts.")}</p>
      {problem && <Notice tone={problem.tone ?? "error"} dismissLabel={labels.dismiss} onDismiss={() => setProblem(undefined)}>
        {t(problem.message)}{problem.detail && <> <span lang="en">{problem.detail}</span></>}
      </Notice>}
    </ScreenHeader>
    <StepList label={t("Import steps")} steps={steps}/>
    <div className="ps-tools-columns">
      <section className="ps-tool-box" aria-labelledby={`${publishID}-check`}>
        <h2 id={`${publishID}-check`}>{t("1. Check the export")}</h2>
        <div className="ps-tool-box-body">
          <FileDrop label={t("WordPress export (WXR)")} description={t("The XML file from Tools › Export in WordPress, up to {size}.", {size: exportLimitLabel})}
            accept=".xml,text/xml,application/xml,application/rss+xml" file={wxr} disabled={busy} labels={fileLabels(exportLimitLabel, exportLimitBytes)}
            onFile={file => chooseSource(() => setWxr(file))}/>
          <FileDrop label={t("ACF Local JSON (optional)")} description={t("Field groups exported from ACF, up to 16 MB, when the mapping converts ACF fields.")}
            accept=".json,application/json" file={acf} disabled={busy} labels={fileLabels("16 MB", maxACFBytes)}
            onFile={file => chooseSource(() => setAcf(file))}/>
          {checking !== undefined && <ProgressBar label={checking < 1 ? t("Uploading {percent}%", {percent: Math.round(checking * 100)}) : t("Checking the export…")}
            value={checking < 1 ? checking : undefined}/>}
          <div className="ps-actions">
            <button type="button" className="ps-primary btn btn-primary" disabled={!wxr || busy || filesTooLarge} onClick={() => void check()}>{t("Check export")}</button>
          </div>
          {inventory && <InventorySummary result={inventory}/>}
        </div>
      </section>
      <section className="ps-tool-box" aria-labelledby={`${publishID}-import`}>
        <h2 id={`${publishID}-import`}>{t("2. Map and import")}</h2>
        <div className="ps-tool-box-body">
          <FileDrop label={t("Mapping file")} description={t("JSON that pairs WordPress types and fields with this site's content types, as for pressprout import wordpress apply --mapping.")}
            accept=".json,application/json" file={mapping} disabled={busy} labels={fileLabels("16 MB", maxMappingBytes)}
            onFile={file => { setMapping(file); setResult(undefined); }}/>
          {jobs.list?.attachments
            ? <FileDrop label={t("Uploads folder (ZIP, optional)")}
              description={t("A ZIP of wp-content/uploads, up to {size}, to import images, featured images and other attachments.", {size: uploadsLimit})}
              accept=".zip,application/zip" file={uploads} disabled={busy} labels={fileLabels(uploadsLimit, maxUploads)}
              onFile={file => setUploads(file)}/>
            : <p className="ps-settings-note">{t("This server has no private files directory, so images and featured images need pressprout import wordpress apply --uploads-dir.")}</p>}
          <div className="ps-checkbox-row">
            <input id={publishID} type="checkbox" checked={publish} disabled={busy} onChange={event => setPublish(event.target.checked)}/>
            <label htmlFor={publishID}>{t("Publish eligible articles on this site")}
              <span className="rc-form-description">{t("Otherwise every article arrives as a draft. Records held for review stay drafts.")}</span></label>
          </div>
          {publish && <div className="ps-checkbox-row">
            <input id={`${publishID}-paths`} type="checkbox" checked={pathTemplates} disabled={busy} onChange={event => setPathTemplates(event.target.checked)}/>
            <label htmlFor={`${publishID}-paths`}>{t("Publish articles without an approved path at their type's permalink")}
              <span className="rc-form-description">{t("Uses each type's permalink template from Settings › Permalinks. Paths in the mapping always win.")}</span></label>
          </div>}
          {uploading !== undefined && <ProgressBar label={t("Uploading {percent}%", {percent: Math.round(uploading * 100)})} value={uploading}
            detail={t("Keep this screen open until the upload finishes.")}/>}
          {job && running && <JobProgress job={job}/>}
          <div className="ps-actions">
            <button type="button" className="ps-primary btn btn-primary" disabled={!inventory || !mapping || busy || running || filesTooLarge || inventory.problem === "duplicate_post_ids"}
              onClick={() => void run()}>{uploading !== undefined || running ? t("Importing…") : t("Import articles")}</button>
            {uploading !== undefined && <button type="button" className="rc-button" onClick={() => active.current?.abort()}>{t("Stop")}</button>}
            {job && running && job.state !== "stopping" && <button type="button" className="rc-button" disabled={acting} onClick={() => void act(job, "stop")}>{t("Stop")}</button>}
          </div>
        </div>
      </section>
    </div>
    {shown && <ImportResult line={shown} onRestart={() => {
      setResult(undefined); setViewed(undefined); setFollowed(undefined); setInventory(undefined);
      setWxr(undefined); setAcf(undefined); setMapping(undefined); setUploads(undefined); setPublish(false); setPathTemplates(false);
    }}/>}
    {jobs.failed && <button type="button" className="rc-button" onClick={jobs.refresh}>{t("Retry")}</button>}
    {jobs.list && <ImportHistory jobs={jobs.list.items} next={jobs.list.next} after={jobs.after} onPage={jobs.setAfter}
      current={viewed?.job_id ?? followed} pending={acting} onView={job => void view(job)}
      onAction={(job, action) => void act(job, action)}/>}
  </main>;
}

function InventorySummary({result}: {result: InventoryResult}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const number = new Intl.NumberFormat(locale);
  const {inventory} = result;
  const languages = Object.keys(inventory.locales).sort();
  const unsupported = Object.entries(inventory.unsupported ?? {}).filter(([, count]) => count > 0);
  const shortcodes = Object.entries(inventory.shortcodes ?? {}).sort((a, b) => b[1] - a[1]).slice(0, 8);
  return <div className="ps-import-inventory">
    {result.problem === "duplicate_post_ids" && <Notice tone="error" inline>{t("The export repeats post IDs. Reconcile them in WordPress, export again and check the new file.")}</Notice>}
    {result.problem === "unreconciled" && <Notice tone="warning" inline>{t("Some records need review: see the counts below.")}</Notice>}
    <StatGrid items={[
      {key: "items", label: t("Items in the export"), value: number.format(inventory.items)},
      {key: "languages", label: t("Languages in the export"), value: languages.length ? languages.join(", ") : "—"},
      ...(inventory.discussion ? [{key: "comments", label: t("Comments (separate import)"), value: number.format(inventory.discussion.comments)}] : []),
    ]}/>
    <div className="ps-import-tables">
      <CountTable caption={t("Items by type")} heading={t("WordPress type")} counts={inventory.types}/>
      <CountTable caption={t("Items by status")} heading={t("WordPress status")} counts={inventory.statuses}/>
      {unsupported.length > 0 && <CountTable caption={t("Content the importer keeps for review")} heading={t("Reason")} counts={Object.fromEntries(unsupported)}/>}
      {shortcodes.length > 0 && <CountTable caption={t("Shortcodes")} heading={t("Shortcodes")} counts={Object.fromEntries(shortcodes)}/>}
    </div>
  </div>;
}

function CountTable({caption, heading, counts}: {caption: string; heading: string; counts: Record<string, number>}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const rows = Object.entries(counts ?? {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (!rows.length) return null;
  return <table className="ps-count-table">
    <caption>{caption}</caption>
    <thead><tr><th scope="col">{heading}</th><th scope="col">{t("Count")}</th></tr></thead>
    <tbody>{rows.map(([key, count]) => <tr key={key}><td><code>{key}</code></td><td>{new Intl.NumberFormat(locale).format(count)}</td></tr>)}</tbody>
  </table>;
}

function ImportResult({line, onRestart}: {line: ImportLine; onRestart: () => void}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const heading = useId();
  const number = new Intl.NumberFormat(locale);
  const report: ImportReport | undefined = line.type === "report" ? line.report : undefined;
  const review = report?.details?.filter(detail => reviewOutcomes.has(detail.outcome) || !!detail.reason) ?? [];
  const reviewCount = report ? Object.entries(report.outcomes).filter(([key]) => reviewOutcomes.has(key)).reduce((sum, [, count]) => sum + count, 0) : 0;
  const download = () => {
    if (!report) return;
    const url = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], {type: "application/json"}));
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `pressprout-import-${report.source_key || "report"}.json`;
    anchor.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  return <section className="ps-tool-box ps-import-result" aria-labelledby={heading}>
    <h2 id={heading}>{t("3. Review the result")}</h2>
    <div className="ps-tool-box-body">
      {line.type === "error" && <Notice tone="error" inline>{t(line.title.startsWith("The import stopped") ? "The import stopped before it finished. Run it again to resume." : "The import could not finish.")}
        {line.detail && <> <span lang="en">{line.detail}</span></>}</Notice>}
      {report && (reviewCount > 0 || line.type === "report" && line.unreconciled
        ? <Notice tone="warning" inline>{t("Import finished. {count} items need review.", {count: number.format(reviewCount)})}</Notice>
        : <Notice tone="success" inline>{t("Import finished.")}</Notice>)}
      {report && <StatGrid items={[
        ...Object.entries(report.outcomes).sort(([a], [b]) => a.localeCompare(b)).map(([key, count]) =>
          ({key, label: outcomeLabels[key] ? t(outcomeLabels[key]) : <code>{key}</code>, value: number.format(count)})),
        ...(report.published > 0 ? [{key: "published", label: t("Published"), value: number.format(report.published)}] : []),
      ]}/>}
      {review.length > 0 && <ListTable<ImportDetail> label={t("Items to review")} rows={review.slice(0, detailLimit)} labels={labels.listTable}
        rowKey={detail => `${detail.external_id}:${detail.outcome}`} rowLabel={detail => String(detail.external_id)}
        columns={[
          {key: "source", header: t("Source ID"), primary: true, render: detail => <code>{detail.external_id}</code>},
          {key: "outcome", header: t("Outcome"), render: detail => <span className={reviewOutcomes.has(detail.outcome) ? "ps-badge is-pending" : "ps-badge"}>
            {itemOutcomeLabels[detail.outcome] ? t(itemOutcomeLabels[detail.outcome]) : detail.outcome}</span>},
          {key: "reason", header: t("Reason"), render: detail => detail.reason ? <span lang="en">{detail.reason}</span> : "—"},
          {key: "article", header: t("Article"), render: detail => detail.result?.content_id
            ? <a href={deskHref(`articles/${detail.result.content_id}`)}>{t("Open draft")}</a> : "—"},
        ]}/>}
      {review.length > detailLimit &&
        <p className="ps-settings-note">{t("{count} more details are in the report.", {count: number.format(review.length - detailLimit)})}</p>}
      {report && report.omitted_details > 0 &&
        <p className="ps-settings-note">{t("Details omitted from the report: {count}", {count: number.format(report.omitted_details)})}</p>}
      <div className="ps-actions">
        {report && <button type="button" className="rc-button" onClick={download}>{t("Download the report (JSON)")}</button>}
        <button type="button" className="rc-button" onClick={onRestart}>{t("Start another import")}</button>
      </div>
    </div>
  </section>;
}
