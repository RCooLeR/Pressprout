import {useCallback, useEffect, useState} from "react";
import {NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";

const queueMessages = defineMessages("queue#screen", [
  "Queue & Workers",
  "Monitor durable background jobs, active worker goroutine pools, and recurring scheduled tasks.",
  "Refresh",
  "Retry all failed",
  "Purge completed",
  "Overview",
  "Jobs",
  "Schedules",
  "Active workers",
  "No active worker heartbeats in the last 3 minutes.",
  "Queues",
  "Queue",
  "Status",
  "Ready",
  "Running",
  "Failed",
  "Exhausted",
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
  "Pending outbox",
  "Failed outbox",
  "Open Mail queue",
  "Filter by queue",
  "All queues",
  "Filter by state",
  "All states",
  "Job type",
  "Attempts",
  "Created",
  "Error",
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
  queue: string; paused: boolean; ready: number; leased: number;
  failed: number; exhausted: number; completed_24h: number; oldest_ready_age_sec: number;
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
  queues: QueueSummary[]; workers: WorkerHeartbeat[]; schedules: ScheduledTask[];
  pending_mail: number; failed_mail: number; outbox_ready: number; outbox_failed: number;
}
interface BackgroundJob {
  job_id: string; queue: string; job_type: string; module_owner?: string; state: string;
  payload_summary?: string; attempts: number; max_attempts: number;
  last_error_code?: string; last_error_detail?: string; created_at: string;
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
  const [tab, setTab] = useState<QueueTab>(initialQueueTab);
  const selectTab = (next: QueueTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#queue-${next}`);
  };
  const [overview, setOverview] = useState<QueueOverview | null>(null);
  const [jobs, setJobs] = useState<BackgroundJob[]>([]);
  const [queueFilter, setQueueFilter] = useState("all");
  const [stateFilter, setStateFilter] = useState("all");
  const [selected, setSelected] = useState<BackgroundJobDetail | null>(null);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const [ov, jb] = await Promise.all([
        api<QueueOverview>("/queue/overview"),
        api<{items: BackgroundJob[]}>(`/queue/jobs?queue=${encodeURIComponent(queueFilter)}&state=${encodeURIComponent(stateFilter)}&limit=100`),
      ]);
      setOverview(ov);
      setJobs(jb.items ?? []);
    } catch (e) {
      setError(errorText(e));
    }
  }, [queueFilter, stateFilter]);

  useEffect(() => { void load(); }, [load]);

  const act = async (fn: () => Promise<unknown>, okMsg: string) => {
    setError("");
    setNotice("");
    try {
      await fn();
      setNotice(okMsg);
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  };

  const openDetail = async (id: string) => {
    try {
      const d = await api<BackgroundJobDetail>(`/queue/jobs/${encodeURIComponent(id)}`);
      setSelected(d);
    } catch (e) {
      setError(errorText(e));
    }
  };

  const fmtTime = (iso?: string) => iso ? new Date(iso).toLocaleString() : "—";

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader
      title={t("Queue & Workers")}
      actions={<div className="ps-button-group">
        <button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>
        <button type="button" className="rc-button" onClick={() => void act(() => api("/queue/jobs/retry-failed", "POST", {queue: queueFilter}), t("Retry all failed"))}>{t("Retry all failed")}</button>
        <button type="button" className="rc-button" onClick={() => void act(() => api("/queue/jobs/purge", "POST", {older_than_hours: 0}), t("Purge completed"))}>{t("Purge completed")}</button>
      </div>}
    >
      <p>{t("Monitor durable background jobs, active worker goroutine pools, and recurring scheduled tasks.")}</p>
      {notice && <Notice tone="success"><p>{notice}</p></Notice>}
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <NavTabs label={t("Queue & Workers")} items={[
      {key: "overview", label: t("Overview"), current: tab === "overview", onSelect: () => selectTab("overview")},
      {key: "jobs", label: `${t("Jobs")} (${jobs.length})`, current: tab === "jobs", onSelect: () => selectTab("jobs")},
      {key: "schedules", label: `${t("Schedules")} (${overview?.schedules.length ?? 0})`, current: tab === "schedules", onSelect: () => selectTab("schedules")},
    ]}/>

    {tab === "overview" && overview && <>
      <PostBox title={t("Active workers")}>
        {overview.workers.length === 0 ? <p>{t("No active worker heartbeats in the last 3 minutes.")}</p> :
          <table className="widefat striped">
            <thead><tr><th>Worker</th><th>Host</th><th>Active / Max</th><th>Queues</th><th>Last heartbeat</th></tr></thead>
            <tbody>{overview.workers.map(w => <tr key={w.worker_id}>
              <td><code>{w.worker_id.slice(0, 8)}</code></td>
              <td>{w.hostname || "—"}</td>
              <td>{w.active_jobs} / {w.max_concurrency}</td>
              <td>{Object.entries(w.queues || {}).map(([k, v]) => `${k}:${v}`).join(", ")}</td>
              <td>{fmtTime(w.last_seen_at)}</td>
            </tr>)}</tbody>
          </table>}
      </PostBox>

      <PostBox title={t("Queues")}>
        <table className="widefat striped">
          <thead><tr>
            <th>{t("Queue")}</th><th>{t("Status")}</th><th>{t("Ready")}</th><th>{t("Running")}</th>
            <th>{t("Failed")}</th><th>{t("Exhausted")}</th><th>{t("Completed (24h)")}</th>
            <th>{t("Oldest pending")}</th><th>{t("Actions")}</th>
          </tr></thead>
          <tbody>{overview.queues.map(q => <tr key={q.queue}>
            <td><code>{q.queue}</code></td>
            <td>{q.paused ? t("Paused") : t("Active")}</td>
            <td>{q.ready}</td>
            <td>{q.leased}</td>
            <td>{q.failed}</td>
            <td>{q.exhausted}</td>
            <td>{q.completed_24h}</td>
            <td>{q.oldest_ready_age_sec > 0 ? `${q.oldest_ready_age_sec}s` : "—"}</td>
            <td>
              <button type="button" className="rc-button" onClick={() => void act(() => api(`/queue/controls/${encodeURIComponent(q.queue)}`, "PUT", {paused: !q.paused}), `${q.queue}: ${q.paused ? t("Active") : t("Paused")}`)}>
                {q.paused ? t("Resume") : t("Pause")}
              </button>
            </td>
          </tr>)}</tbody>
        </table>
      </PostBox>

      <PostBox title={t("Core queues rollup")}>
        <p>
          {t("Pending mail")}: <strong>{overview.pending_mail}</strong> · {t("Failed mail")}: <strong>{overview.failed_mail}</strong> ·{" "}
          {t("Pending outbox")}: <strong>{overview.outbox_ready}</strong> · {t("Failed outbox")}: <strong>{overview.outbox_failed}</strong>{" "}
          <a className="rc-button" href={deskHref("tools/mail")}>{t("Open Mail queue")}</a>
        </p>
      </PostBox>
    </>}

    {tab === "jobs" && <>
      <div className="ps-filter-bar" style={{display: "flex", gap: "8px", marginBottom: "12px", flexWrap: "wrap"}}>
        <select aria-label={t("Filter by queue")} value={queueFilter} onChange={e => setQueueFilter(e.target.value)}>
          <option value="all">{t("All queues")}</option>
          {(overview?.queues ?? []).map(q => <option key={q.queue} value={q.queue}>{q.queue}</option>)}
        </select>
        <select aria-label={t("Filter by state")} value={stateFilter} onChange={e => setStateFilter(e.target.value)}>
          <option value="all">{t("All states")}</option>
          <option value="ready">{t("Ready")}</option>
          <option value="leased">{t("Running")}</option>
          <option value="completed">Completed</option>
          <option value="failed">{t("Failed")}</option>
          <option value="exhausted">{t("Exhausted")}</option>
          <option value="canceled">Canceled</option>
        </select>
      </div>
      <PostBox title={t("Jobs")}>
        {jobs.length === 0 ? <p>{t("No matching background jobs.")}</p> :
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Job type")}</th><th>{t("Queue")}</th><th>{t("Status")}</th>
              <th>{t("Attempts")}</th><th>{t("Created")}</th><th>{t("Error")}</th><th>{t("Actions")}</th>
            </tr></thead>
            <tbody>{jobs.map(j => <tr key={j.job_id}>
              <td><code>{j.job_type}</code>{j.payload_summary ? <div><small>{j.payload_summary}</small></div> : null}</td>
              <td><code>{j.queue}</code></td>
              <td>{j.state}</td>
              <td>{j.attempts}/{j.max_attempts}</td>
              <td>{fmtTime(j.created_at)}</td>
              <td>{j.last_error_code ? <code>{j.last_error_code}</code> : "—"}</td>
              <td>
                <div style={{display: "flex", gap: "6px"}}>
                  <button type="button" className="rc-button" onClick={() => void openDetail(j.job_id)}>{t("Details")}</button>
                  {(j.state === "failed" || j.state === "exhausted" || j.state === "canceled") &&
                    <button type="button" className="rc-button" onClick={() => void act(() => api(`/queue/jobs/${encodeURIComponent(j.job_id)}/retry`, "POST"), t("Retry"))}>{t("Retry")}</button>}
                  {j.state === "ready" &&
                    <button type="button" className="rc-button" onClick={() => void act(() => api(`/queue/jobs/${encodeURIComponent(j.job_id)}/cancel`, "POST"), t("Cancel"))}>{t("Cancel")}</button>}
                </div>
              </td>
            </tr>)}</tbody>
          </table>}
      </PostBox>
      {selected && <PostBox title={`${t("Job details")}: ${selected.job.job_type}`}>
        <p><code>{selected.job.job_id}</code> · {selected.job.queue} · {selected.job.state}</p>
        {selected.job.last_error_detail && <Notice tone="error"><p>{selected.job.last_error_detail}</p></Notice>}
        <h3>{t("Execution attempts")}</h3>
        {selected.attempts.length === 0 ? <p>{t("No execution attempts recorded yet.")}</p> :
          <table className="widefat striped">
            <thead><tr><th>#</th><th>Worker</th><th>Outcome</th><th>Duration</th><th>Error</th></tr></thead>
            <tbody>{selected.attempts.map(a => <tr key={a.attempt}>
              <td>{a.attempt}</td><td><code>{a.worker_id.slice(0, 8)}</code></td><td>{a.outcome}</td>
              <td>{a.duration_ms} ms</td><td>{a.error_detail || a.error_code || "—"}</td>
            </tr>)}</tbody>
          </table>}
        <p style={{marginTop: "10px"}}><button type="button" className="rc-button" onClick={() => setSelected(null)}>{t("Close")}</button></p>
      </PostBox>}
    </>}

    {tab === "schedules" && overview && <PostBox title={t("Schedules")}>
      {overview.schedules.length === 0 ? <p>{t("No scheduled tasks registered.")}</p> :
        <table className="widefat striped">
          <thead><tr>
            <th>{t("Task")}</th><th>{t("Job type")}</th><th>{t("Queue")}</th>
            <th>{t("Interval")}</th><th>{t("Next run")}</th><th>{t("Last outcome")}</th><th>{t("Actions")}</th>
          </tr></thead>
          <tbody>{overview.schedules.map(s => <tr key={s.task_key}>
            <td><code>{s.task_key}</code></td>
            <td><code>{s.job_type}</code></td>
            <td><code>{s.queue}</code></td>
            <td>{s.interval_seconds}s</td>
            <td>{fmtTime(s.next_run_at)}</td>
            <td>{s.last_outcome || "—"}</td>
            <td>
              <div style={{display: "flex", gap: "6px"}}>
                <button type="button" className="rc-button" onClick={() => void act(() => api(`/queue/schedules/${encodeURIComponent(s.task_key)}/run`, "POST"), `${s.task_key}: ${t("Run now")}`)}>{t("Run now")}</button>
                <button type="button" className="rc-button" onClick={() => void act(() => api(`/queue/schedules/${encodeURIComponent(s.task_key)}`, "PUT", {enabled: !s.enabled}), s.task_key)}>
                  {s.enabled ? t("Disable") : t("Enable")}
                </button>
              </div>
            </td>
          </tr>)}</tbody>
        </table>}
    </PostBox>}
  </main>;
}
