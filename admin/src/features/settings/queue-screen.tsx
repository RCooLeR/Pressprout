import {useCallback, useEffect, useRef, useState} from "react";
import {NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {defineMessages} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";
import {workspaceMessages} from "../../workspace-messages";

// The server lists queues in no fixed order; show the core queues by priority, then the rest by name.
const queueOrder = ["critical", "default", "webhooks", "bulk"];
function byQueue(a: {queue: string}, b: {queue: string}) {
  const rank = (name: string) => { const index = queueOrder.indexOf(name); return index < 0 ? queueOrder.length : index; };
  return rank(a.queue) - rank(b.queue) || a.queue.localeCompare(b.queue);
}

const queueMessages = defineMessages("queue#screen", [
  "Monitor durable background jobs, active background workers, and recurring scheduled tasks.",
  "Every {count} seconds",
  "Every minute",
  "Every {count} minutes",
  "Every hour",
  "Every {count} hours",
  "Every day",
  "Every {count} days",
  "Refresh",
  "Load more",
  "Retry failed jobs in {queue}",
  "Retried {retried} · Skipped {skipped}",
  "Delayed",
  "Available at",
  "Previous page",
  "Next page",
  "Ready or delayed",
  "Purge settled jobs",
  "Confirm purge",
  "Purging deletes all completed and canceled jobs and their execution attempt history immediately.",
  "Purged {count} settled jobs.",
  "Overview",
  "Jobs",
  "Schedules",
  "Active workers",
  "No active worker heartbeats in the last 3 minutes.",
  "Worker",
  "Host",
  "Active / Max",
  "Last heartbeat",
  "Queues",
  "Queue",
  "Status",
  "Ready",
  "Running",
  "Completed",
  "Failed",
  "Exhausted",
  "Canceled",
  "Held after restore",
  "Completed (24h)",
  "Oldest pending",
  "Actions",
  "Paused",
  "Active",
  "Pause",
  "Resume",
  "Core queues rollup",
  "Pending mail",
  "Failed mail",
  "Unknown mail",
  "Pending outbox deliveries",
  "Failed outbox deliveries",
  "Undiscovered outbox events",
  "Open Mail queue",
  "Filter by queue",
  "All queues",
  "Filter by state",
  "All states",
  "Job type",
  "Attempts",
  "Created",
  "Error",
  "Outcome",
  "Duration",
  "Retry",
  "Cancel",
  "Details",
  "No matching background jobs.",
  "Task",
  "Interval",
  "Next run",
  "Last outcome",
  "Run now",
  "Disable",
  "Enable",
  "No scheduled tasks registered.",
  "Job details",
  "Execution attempts",
  "No execution attempts recorded yet.",
  "Close",
]);

interface QueueSummary {
  queue: string; paused: boolean; ready: number; delayed: number; leased: number;
  failed: number; exhausted: number; held_restore?: number; completed_24h: number; oldest_ready_age_sec: number;
}
interface WorkerHeartbeat {
  worker_id: string; hostname: string; queues: Record<string, number>;
  active_jobs: number; max_concurrency: number; started_at: string; last_seen_at: string;
}
interface ScheduledTask {
  task_key: string; module_owner?: string; job_type: string; queue: string;
  interval_seconds: number; enabled: boolean; next_run_at: string; last_run_at?: string; last_outcome?: string;
}
interface QueueOverview {
  checked_at: string; schedule_count: number; schedule_next?: string;
  queues: QueueSummary[]; workers: WorkerHeartbeat[]; schedules: ScheduledTask[];
  pending_mail: number; failed_mail: number; unknown_mail?: number;
  outbox_ready: number; outbox_failed: number; outbox_pending_discovery?: number;
}
interface BackgroundJob {
  job_id: string; queue: string; job_type: string; module_owner?: string; state: string;
  payload_summary?: string; attempts: number; max_attempts: number;
  last_error_code?: string; last_error_detail?: string; created_at: string; available_at: string;
}
interface BackgroundJobDetail {
  job: BackgroundJob;
  attempts: {attempt: number; worker_id: string; started_at: string; finished_at: string; duration_ms: number; outcome: string; error_code?: string; error_detail?: string}[];
}

const queueTabs = ["overview", "jobs", "schedules"] as const;
type QueueTab = typeof queueTabs[number];

function initialQueueTab(): QueueTab {
  const raw = window.location.hash.replace(/^#queue-/, "") as QueueTab;
  return queueTabs.includes(raw) ? raw : "overview";
}

export function QueueScreen() {
  const t = useMessages(queueMessages);
  const tw = useMessages(workspaceMessages);
  const [tab, setTab] = useState<QueueTab>(initialQueueTab);
  const selectTab = (next: QueueTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#queue-${next}`);
  };
  const [overview, setOverview] = useState<QueueOverview | null>(null);
  const [next, setNext] = useState("");
  const [loading, setLoading] = useState(false);
  const [jobs, setJobs] = useState<BackgroundJob[]>([]);
  const [queueFilter, setQueueFilter] = useState("");
  const [stateFilter, setStateFilter] = useState("all");
  const [selected, setSelected] = useState<BackgroundJobDetail | null>(null);
  const [confirmPurge, setConfirmPurge] = useState(false);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const loadSeq = useRef(0);
  const detailSeq = useRef(0);
  const [schedulePages, setSchedulePages] = useState([""]);
  const after = schedulePages.at(-1);

  const load = useCallback(async (before = "") => {
    const seq = ++loadSeq.current;
    detailSeq.current++;
    setSelected(null);
    setError("");
    setLoading(true);
    if (!before) { setNext(""); setJobs([]); }
    try {
      const cursor = before ? "&before=" + encodeURIComponent(before) : "";
      const [ov, jb] = await Promise.all([
        api<QueueOverview>("/queue/overview" + (after ? "?schedule_after=" + encodeURIComponent(after) : "")),
        api<{items: BackgroundJob[]; next?: string}>(`/queue/jobs?queue=${encodeURIComponent(queueFilter)}&exact_queue=${!!queueFilter}&state=${encodeURIComponent(stateFilter)}&limit=100${cursor}`),
      ]);
      if (seq !== loadSeq.current) return;
      setOverview(ov);
      setJobs(previous => before ? [...previous, ...jb.items] : jb.items);
      setNext(jb.next ?? "");
    } catch (e) {
      if (seq === loadSeq.current) setError(errorText(e));
    } finally {
      if (seq === loadSeq.current) setLoading(false);
    }
  }, [queueFilter, stateFilter, after]);

  useEffect(() => { void load(); }, [load]);

  const act = async <T,>(fn: () => Promise<T>, okMsg: string | ((res: T) => string)) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const res = await fn();
      setNotice(typeof okMsg === "function" ? okMsg(res) : okMsg);
      setConfirmPurge(false);
      await load();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  const openDetail = async (id: string) => {
    const seq = ++detailSeq.current;
    setSelected(null);
    try {
      const d = await api<BackgroundJobDetail>(`/queue/jobs/${encodeURIComponent(id)}`);
      if (seq === detailSeq.current) setSelected(d);
    } catch (e) {
      if (seq === detailSeq.current) setError(errorText(e));
    }
  };

  const stateLabel = (state: string) => {
    switch (state) {
      case "ready": return t("Ready");
      case "leased": return t("Running");
      case "completed": return t("Completed");
      case "failed": return t("Failed");
      case "exhausted": return t("Exhausted");
      case "canceled": return t("Canceled");
      case "held_restore": return t("Held after restore");
      default: return state;
    }
  };

  const jobLabel = (job: BackgroundJob) => job.state === "ready" && overview && Date.parse(job.available_at) > Date.parse(overview.checked_at)
    ? t("Delayed") : stateLabel(job.state);
  const formatInterval = (seconds: number) => {
    if (seconds >= 86400 && seconds % 86400 === 0) {
      const days = seconds / 86400;
      return days === 1 ? t("Every day") : t("Every {count} days", {count: String(days)});
    }
    if (seconds >= 3600 && seconds % 3600 === 0) {
      const hours = seconds / 3600;
      return hours === 1 ? t("Every hour") : t("Every {count} hours", {count: String(hours)});
    }
    if (seconds >= 60 && seconds % 60 === 0) {
      const mins = seconds / 60;
      return mins === 1 ? t("Every minute") : t("Every {count} minutes", {count: String(mins)});
    }
    return t("Every {count} seconds", {count: String(seconds)});
  };
  const {locale} = useDeskLanguage();
  const fmtTime = (iso?: string) => formatDeskDateTime(iso, locale);

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader
      title={tw("Queue")}
      actions={<div className="ps-button-group" style={{display: "flex", gap: "8px", flexWrap: "wrap"}}>
        <button type="button" className="rc-button" disabled={busy} onClick={() => void load()}>{t("Refresh")}</button>
        <button type="button" className="rc-button" disabled={busy} onClick={() => void act(() => api<{retried:number; skipped:number}>("/queue/jobs/retry-failed", "POST", {queue: queueFilter, exact_queue: !!queueFilter}),
          result => t("Retried {retried} · Skipped {skipped}", result))}>{t("Retry failed jobs in {queue}", {queue: queueFilter || t("All queues")})}</button>
        {!confirmPurge && <button type="button" className="rc-button" disabled={busy} onClick={() => setConfirmPurge(true)}>{t("Purge settled jobs")}</button>}
      </div>}
    >
      <p>{t("Monitor durable background jobs, active background workers, and recurring scheduled tasks.")}</p>
      {confirmPurge && <Notice tone="warning">
        <p>{t("Purging deletes all completed and canceled jobs and their execution attempt history immediately.")}</p>
        <div className="ps-confirm-bar">
          <button type="button" className="rc-button" disabled={busy} onClick={() => void act(
            () => api<{deleted?: number}>("/queue/jobs/purge", "POST", {older_than_hours: 0}),
            res => t("Purged {count} settled jobs.", {count: String(res?.deleted ?? 0)}),
          )}>{t("Confirm purge")}</button>
          <button type="button" className="rc-button" disabled={busy} onClick={() => setConfirmPurge(false)}>{t("Cancel")}</button>
        </div>
      </Notice>}
      {notice && <Notice tone="success"><p>{notice}</p></Notice>}
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <NavTabs label={tw("Queue")} items={[
      {key: "overview", label: t("Overview"), current: tab === "overview", onSelect: () => selectTab("overview")},
      {key: "jobs", label: `${t("Jobs")} (${jobs.length}${next ? "+" : ""})`, current: tab === "jobs", onSelect: () => selectTab("jobs")},
      {key: "schedules", label: `${t("Schedules")} (${overview?.schedule_count ?? overview?.schedules.length ?? 0})`, current: tab === "schedules", onSelect: () => selectTab("schedules")},
    ]}/>

    {tab === "overview" && overview && <>
      <PostBox title={t("Active workers")}>
        {overview.workers.length === 0 ? <p>{t("No active worker heartbeats in the last 3 minutes.")}</p> :
          <div className="table-responsive ps-table-scroll">
            <table className="widefat striped">
              <thead><tr>
                <th>{t("Worker")}</th><th>{t("Host")}</th><th>{t("Active / Max")}</th>
                <th>{t("Queues")}</th><th>{t("Last heartbeat")}</th>
              </tr></thead>
              <tbody>{[...overview.workers].sort((a, b) => a.worker_id.localeCompare(b.worker_id)).map(w => <tr key={w.worker_id}>
                <td><code>{w.worker_id.slice(0, 8)}</code></td>
                <td>{w.hostname || "—"}</td>
                <td>{w.active_jobs} / {w.max_concurrency}</td>
                <td>{Object.entries(w.queues || {}).map(([k, v]) => `${k}:${v}`).join(", ")}</td>
                <td>{fmtTime(w.last_seen_at)}</td>
              </tr>)}</tbody>
            </table>
          </div>}
      </PostBox>

      <PostBox title={t("Queues")}>
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Queue")}</th><th>{t("Status")}</th><th>{t("Ready")}</th><th>{t("Delayed")}</th><th>{t("Running")}</th>
              <th>{t("Failed")}</th><th>{t("Exhausted")}</th><th>{t("Held after restore")}</th>
              <th>{t("Completed (24h)")}</th><th>{t("Oldest pending")}</th><th>{t("Actions")}</th>
            </tr></thead>
            <tbody>{[...overview.queues].sort(byQueue).map(q => <tr key={q.queue}>
              <td><code>{q.queue}</code></td>
              <td>{q.paused ? t("Paused") : t("Active")}</td>
              <td>{q.ready}</td><td>{q.delayed}</td>
              <td>{q.leased}</td>
              <td>{q.failed}</td>
              <td>{q.exhausted}</td>
              <td>{q.held_restore ?? 0}</td>
              <td>{q.completed_24h}</td>
              <td>{q.oldest_ready_age_sec > 0 ? `${q.oldest_ready_age_sec}s` : "—"}</td>
              <td>
                <button type="button" className="rc-button" disabled={busy} aria-label={`${q.paused ? t("Resume") : t("Pause")}: ${q.queue}`} onClick={() => void act(() => api(`/queue/controls/${encodeURIComponent(q.queue)}`, "PUT", {paused: !q.paused}), `${q.queue}: ${q.paused ? t("Active") : t("Paused")}`)}>
                  {q.paused ? t("Resume") : t("Pause")}
                </button>
              </td>
            </tr>)}</tbody>
          </table>
        </div>
      </PostBox>

      <PostBox title={t("Core queues rollup")}>
        <p>
          {t("Pending mail")}: <strong>{overview.pending_mail}</strong> · {t("Failed mail")}: <strong>{overview.failed_mail}</strong> ·{" "}
          {t("Unknown mail")}: <strong>{overview.unknown_mail ?? 0}</strong> ·{" "}
          {t("Pending outbox deliveries")}: <strong>{overview.outbox_ready}</strong> · {t("Failed outbox deliveries")}: <strong>{overview.outbox_failed}</strong> ·{" "}
          {t("Undiscovered outbox events")}: <strong>{overview.outbox_pending_discovery ?? 0}</strong>{" "}
          <a className="rc-button" href={deskHref("tools/mail")}>{t("Open Mail queue")}</a>
        </p>
      </PostBox>
    </>}

    {tab === "jobs" && <>
      <div className="ps-filter-bar" style={{display: "flex", gap: "12px", marginBottom: "12px", flexWrap: "wrap"}}>
        <span className="ps-field-inline">
          <label htmlFor="ps-queue-filter">{t("Filter by queue")}</label>
          <select id="ps-queue-filter" value={queueFilter} onChange={e => setQueueFilter(e.target.value)}>
            <option value="">{t("All queues")}</option>
            {(overview?.queues ?? []).map(q => <option key={q.queue} value={q.queue}>{q.queue}</option>)}
          </select>
        </span>
        <span className="ps-field-inline">
          <label htmlFor="ps-state-filter">{t("Filter by state")}</label>
          <select id="ps-state-filter" value={stateFilter} onChange={e => setStateFilter(e.target.value)}>
            <option value="all">{t("All states")}</option>
            <option value="ready">{t("Ready or delayed")}</option>
            <option value="leased">{t("Running")}</option>
            <option value="completed">{t("Completed")}</option>
            <option value="failed">{t("Failed")}</option>
            <option value="exhausted">{t("Exhausted")}</option>
            <option value="canceled">{t("Canceled")}</option>
            <option value="held_restore">{t("Held after restore")}</option>
          </select>
        </span>
      </div>
      <PostBox title={t("Jobs")}>
        {jobs.length === 0 ? !loading && !error && <p>{t("No matching background jobs.")}</p> :
          <div className="table-responsive ps-table-scroll">
            <table className="widefat striped">
              <thead><tr>
                <th>{t("Job type")}</th><th>{t("Queue")}</th><th>{t("Status")}</th>
                <th>{t("Attempts")}</th><th>{t("Created")}</th><th>{t("Available at")}</th><th>{t("Error")}</th><th>{t("Actions")}</th>
              </tr></thead>
              <tbody>{jobs.map(j => <tr key={j.job_id}>
                <td><code>{j.job_type}</code>{j.payload_summary ? <div><small>{j.payload_summary}</small></div> : null}</td>
                <td><code>{j.queue}</code></td>
                <td>{jobLabel(j)}</td>
                <td>{j.attempts}/{j.max_attempts}</td>
                <td>{fmtTime(j.created_at)}</td><td>{j.state === "ready" ? fmtTime(j.available_at) : "—"}</td>
                <td>{j.last_error_code ? <code>{j.last_error_code}</code> : "—"}</td>
                <td>
                  <div style={{display: "flex", gap: "6px", flexWrap: "wrap"}}>
                    <button type="button" className="rc-button" aria-label={`${t("Details")}: ${j.job_type}`} onClick={() => void openDetail(j.job_id)}>{t("Details")}</button>
                    {(j.state === "failed" || j.state === "exhausted" || j.state === "canceled" || j.state === "held_restore") &&
                      <button type="button" className="rc-button" disabled={busy} aria-label={`${t("Retry")}: ${j.job_type}`} onClick={() => void act(() => api(`/queue/jobs/${encodeURIComponent(j.job_id)}/retry`, "POST"), t("Retry"))}>{t("Retry")}</button>}
                    {(j.state === "ready" || j.state === "failed" || j.state === "exhausted" || j.state === "held_restore") &&
                      <button type="button" className="rc-button" disabled={busy} aria-label={`${t("Cancel")}: ${j.job_type}`} onClick={() => void act(() => api(`/queue/jobs/${encodeURIComponent(j.job_id)}/cancel`, "POST"), t("Cancel"))}>{t("Cancel")}</button>}
                  </div>
                </td>
              </tr>)}</tbody>
            </table>
          </div>}
        {next && <button type="button" className="rc-button" disabled={loading || busy} onClick={() => void load(next)}>{t("Load more")}</button>}
      </PostBox>
      {selected && <PostBox title={`${t("Job details")}: ${selected.job.job_type}`}>
        <p><code>{selected.job.job_id}</code> · {selected.job.queue} · {jobLabel(selected.job)}</p>
        {selected.job.last_error_detail && <Notice tone="error"><p>{selected.job.last_error_detail}</p></Notice>}
        <h3>{t("Execution attempts")}</h3>
        {selected.attempts.length === 0 ? <p>{t("No execution attempts recorded yet.")}</p> :
          <div className="table-responsive ps-table-scroll">
            <table className="widefat striped">
              <thead><tr>
                <th>#</th><th>{t("Worker")}</th><th>{t("Outcome")}</th><th>{t("Duration")}</th><th>{t("Error")}</th>
              </tr></thead>
              <tbody>{selected.attempts.map(a => <tr key={a.attempt}>
                <td>{a.attempt}</td><td><code>{a.worker_id.slice(0, 8)}</code></td><td>{a.outcome}</td>
                <td>{a.duration_ms} ms</td><td>{a.error_detail || a.error_code || "—"}</td>
              </tr>)}</tbody>
            </table>
          </div>}
        <p style={{marginTop: "10px"}}><button type="button" className="rc-button" onClick={() => setSelected(null)}>{t("Close")}</button></p>
      </PostBox>}
    </>}

    {tab === "schedules" && overview && <PostBox title={t("Schedules")}>
      {schedulePages.length > 1 && <button type="button" className="rc-button" disabled={busy || loading} onClick={() => setSchedulePages(pages => pages.slice(0,-1))}>{t("Previous page")}</button>}
      {overview.schedule_next && <button type="button" className="rc-button" disabled={busy || loading} onClick={() => setSchedulePages(pages => [...pages, overview.schedule_next!])}>{t("Next page")}</button>}
      {overview.schedules.length === 0 ? <p>{t("No scheduled tasks registered.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Task")}</th><th>{t("Job type")}</th><th>{t("Queue")}</th>
              <th>{t("Interval")}</th><th>{t("Next run")}</th><th>{t("Last outcome")}</th><th>{t("Actions")}</th>
            </tr></thead>
            <tbody>{[...overview.schedules].sort((a, b) => a.task_key.localeCompare(b.task_key)).map(s => <tr key={s.task_key}>
              <td><code>{s.task_key}</code></td>
              <td><code>{s.job_type}</code></td>
              <td><code>{s.queue}</code></td>
              <td>{formatInterval(s.interval_seconds)}</td>
              <td>{fmtTime(s.next_run_at)}</td>
              <td>{s.last_outcome || "—"}</td>
              <td>
                <div style={{display: "flex", gap: "6px", flexWrap: "wrap"}}>
                  <button type="button" className="rc-button" disabled={busy} aria-label={`${t("Run now")}: ${s.task_key}`} onClick={() => void act(() => api(`/queue/schedules/${encodeURIComponent(s.task_key)}/run`, "POST"), `${s.task_key}: ${t("Run now")}`)}>{t("Run now")}</button>
                  <button type="button" className="rc-button" disabled={busy} aria-label={`${s.enabled ? t("Disable") : t("Enable")}: ${s.task_key}`} onClick={() => void act(() => api(`/queue/schedules/${encodeURIComponent(s.task_key)}`, "PUT", {enabled: !s.enabled}), s.task_key)}>
                    {s.enabled ? t("Disable") : t("Enable")}
                  </button>
                </div>
              </td>
            </tr>)}</tbody>
          </table>
        </div>}
    </PostBox>}
  </main>;
}
