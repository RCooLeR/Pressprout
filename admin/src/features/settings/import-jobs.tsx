import {useCallback, useEffect, useState} from "react";
import {ListTable} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {activeJob, listImportJobs, readImportJob} from "./import-api";
import type {ImportJob, ImportJobAction, ImportJobsList, ImportLine} from "./import-api";
import {toolsMessages} from "./tools-messages";
import {ProgressBar, formatRelative} from "./ui/parts";

// The background import jobs on Tools › Import: the followed job's progress and the history of
// recent imports with their actions. The server keeps running a job when the desk closes.

type Message = keyof typeof toolsMessages;

export const pollInterval = 1500;

const stateLabels: Record<ImportJob["state"], Message> = {
  queued: "Waiting", running: "Running", stopping: "Stopping", stopped: "Stopped", completed: "Completed", failed: "Failed", discarded: "Discarded",
};

/** The site's recent jobs; refresh reloads them. */
export function useImportJobs() {
  const [list, setList] = useState<ImportJobsList>();
  const [after, setAfter] = useState<string>();
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    listImportJobs(request.signal, after).then(value => { if (!request.signal.aborted) { setList(value); setFailed(false); } },
      () => { if (!request.signal.aborted) setFailed(true); });
    return () => request.abort();
  }, [attempt, after]);
  const refresh = useCallback(() => setAttempt(value => value + 1), []);
  return {list, failed, refresh, after, setAfter};
}

/** Follows one job until it is no longer active; the detail carries its report afterwards. */
export function useFollowedJob(id: string | undefined, resumeAttempt: number, onSettled: () => void) {
  const [job, setJob] = useState<ImportJob>();
  useEffect(() => {
    setJob(undefined);
    if (!id) return;
    const request = new AbortController();
    let timer = 0;
    const read = () => readImportJob(id, request.signal).then(value => {
      if (request.signal.aborted) return;
      setJob(value);
      if (activeJob(value)) timer = window.setTimeout(read, pollInterval);
      else onSettled();
    }, () => { if (!request.signal.aborted) timer = window.setTimeout(read, pollInterval * 2); });
    void read();
    return () => { request.abort(); window.clearTimeout(timer); };
  }, [id, resumeAttempt, onSettled]);
  return job;
}

/** A finished job as the result panel reads it. */
export function jobLine(job: ImportJob): ImportLine | undefined {
  if (activeJob(job)) return undefined;
  if (job.state === "completed" && job.report) return {type: "report", items: job.items_done, report: job.report, unreconciled: !!job.problem};
  if (job.state === "stopped") return {type: "error", items: job.items_done, title: "The import stopped before it finished. Run it again to resume."};
  if (job.state === "failed") return {type: "error", items: job.items_done, title: "The import could not finish.", detail: job.problem};
  return undefined;
}

export function JobProgress({job}: {job: ImportJob}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const number = new Intl.NumberFormat(locale);
  const total = job.items_total, done = Math.min(job.items_done, total || job.items_done);
  const label = job.state === "queued" ? t("Waiting for the server's import worker…")
    : job.state === "stopping" ? t("Stopping after the current item…")
    : job.phase === "unpacking" ? (total ? t("Unpacking uploads… {done} of {total} files", {done: number.format(done), total: number.format(total)}) : t("Unpacking uploads…"))
    : total ? t("Importing… {done} of {total} items", {done: number.format(done), total: number.format(total)}) : t("Importing…");
  return <ProgressBar label={label} value={job.state === "running" && total > 0 ? done / total : undefined}
    detail={t("The import runs on the server. You can leave this screen; it keeps going and this screen shows it when you come back.")}/>;
}

export function ImportHistory({jobs, current, pending, onView, onAction, next, after, onPage}: {
  next?: string; after?: string; onPage: (after?: string) => void;
  jobs: readonly ImportJob[]; current?: string; pending: boolean;
  onView: (job: ImportJob) => void; onAction: (job: ImportJob, action: ImportJobAction) => void;
}) {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const number = new Intl.NumberFormat(locale);
  if (!jobs.length) return null;
  return <section className="ps-tool-box ps-import-history" aria-labelledby="import-history">
    <h2 id="import-history">{t("Recent imports")}</h2>
    <div className="ps-tool-box-body">
      <ListTable<ImportJob> label={t("Recent imports")} rows={jobs} labels={labels.listTable} rowKey={job => job.job_id} rowLabel={job => job.source_name}
        columns={[
          {key: "file", header: t("Export file"), primary: true, render: job => <><bdi>{job.source_name}</bdi>{job.job_id === current && <span className="ps-muted"> · {t("shown above")}</span>}</>},
          {key: "state", header: t("Status"), render: job => <span className={`ps-badge${job.state === "failed" ? " is-error" : activeJob(job) ? " is-pending" : ""}`}>{t(stateLabels[job.state])}</span>},
          {key: "progress", header: t("Items"), render: job => <span className="ps-import-nowrap">{job.items_total
            ? `${number.format(Math.min(job.items_done, job.items_total))} / ${number.format(job.items_total)}` : number.format(job.items_done)}</span>},
          {key: "started", header: t("Started"), render: job => <time className="ps-import-nowrap" dateTime={job.created_at} title={formatDeskDateTime(job.created_at, locale)}>{formatRelative(new Date(job.created_at), new Date(), locale)}</time>},
          {key: "by", header: t("By"), render: job => job.actor ? <bdi className="ps-import-nowrap">{job.actor}</bdi> : "—"},
          {key: "options", header: t("Options"), render: job => [job.publish && t("Publish"), job.has_uploads && t("Attachments"), job.path_templates && t("Suggested paths")].filter(Boolean).join(", ") || "—"},
          {key: "actions", header: t("Actions"), render: job => <span className="ps-import-actions">
            {(job.state === "completed" || job.state === "failed" || job.state === "stopped") && job.job_id !== current &&
              <button type="button" className="ps-link-button" disabled={pending} onClick={() => onView(job)}>{t("View")}</button>}
            {(job.state === "queued" || job.state === "running") && <button type="button" className="ps-link-button" disabled={pending} onClick={() => onAction(job, "stop")}>{t("Stop")}</button>}
            {(job.state === "stopped" || job.state === "failed") && <>
              <button type="button" className="ps-link-button" disabled={pending} onClick={() => onAction(job, "resume")}>{t("Resume")}</button>
              <button type="button" className="ps-link-button ps-danger" disabled={pending} onClick={() => onAction(job, "discard")}>{t("Discard")}</button>
            </>}
          </span>},
        ]}/>
      {(after || next) && <div className="ps-actions">
        {after && <button type="button" className="rc-button" onClick={() => onPage()}>{t("Latest imports")}</button>}
        {next && <button type="button" className="rc-button" onClick={() => onPage(next)}>{t("Older imports")}</button>}
      </div>}
    </div>
  </section>;
}
