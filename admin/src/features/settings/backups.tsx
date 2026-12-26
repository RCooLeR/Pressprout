import {useEffect, useRef, useState} from "react";
import {ListTable, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {toolsMessages} from "./tools-messages";
import {formatBytes, formatRelative} from "./ui/parts";

interface BackupEntry {
  name: string; state: "complete" | "incomplete" | "invalid"; created_at?: string; modified_at: string;
  engine?: string; this_site: boolean; manageable: boolean; modules: number; inventory_bytes?: number;
}
interface BackupJob {
  id: string; bundle: string; state: "running" | "complete" | "failed";
  started_at: string; finished_at?: string; error?: string; inventory_bytes?: number;
}
interface BackupStatus {
  configured: boolean; directory?: string; available: boolean;
  can_create?: boolean; can_download?: boolean; preflight_error?: string;
  active_job?: BackupJob; recent_jobs?: BackupJob[];
  items: BackupEntry[]; next?: string; latest_complete_at?: string;
}

const engines: Record<string, string> = {postgres: "PostgreSQL", mysql: "MySQL", mariadb: "MariaDB"};

// Tools › Backups: list, create, delete, and optionally download site backup bundles
// in --backup-dir, backed by single-flight async backup jobs shared with Remote MCP.
export function BackupsScreen() {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [cursors, setCursors] = useState([""]);
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{attempt: number; status?: BackupStatus; failed?: boolean}>();
  const [label, setLabel] = useState("");
  const [starting, setStarting] = useState(false);
  const [verifying, setVerifying] = useState(false);
  const [deleting, setDeleting] = useState<string>("");
  const [confirmDelete, setConfirmDelete] = useState<string>("");
  const [feedback, setFeedback] = useState<{tone: "success" | "error" | "info"; text: string}>();
  const [activeJob, setActiveJob] = useState<BackupJob>();
  const lostJob = useRef<BackupJob | undefined>(undefined);
  const current = result?.attempt === attempt ? result : undefined;
  const status = current?.status;

  useEffect(() => {
    const controller = new AbortController();
    const before = cursors.at(-1);
    api<BackupStatus>("/backups" + (before ? "?before=" + encodeURIComponent(before) : ""), "GET", undefined, undefined, controller.signal).then(
      value => {
        if (controller.signal.aborted) return;
        setResult({attempt, status: value});
        const lost = lostJob.current;
        lostJob.current = undefined;
        if (lost) {
          const recent = value.recent_jobs?.find(job => job.id === lost.id);
          if (recent?.state === "complete" || value.items.some(item => item.name === lost.bundle && item.this_site && item.state === "complete")) {
            setFeedback({tone: "success", text: t("Backup {bundle} completed.", {bundle: lost.bundle})});
          } else if (recent?.state === "failed") {
            setFeedback({tone: "error", text: t("Backup {bundle} failed: {error}", {bundle: lost.bundle, error: recent.error || "unknown error"})});
          }
        }
        if (value.active_job && value.active_job.id !== lost?.id) setActiveJob(value.active_job);
      },
      () => { if (!controller.signal.aborted) setResult({attempt, failed: true}); });
    return () => controller.abort();
  }, [attempt, cursors]);

  // Poll an in-flight backup job every 2 seconds until it finishes.
  useEffect(() => {
    if (!activeJob || activeJob.state !== "running") return;
    const controller = new AbortController();
    let failures = 0;
    const poll = () => {
      void api<BackupJob>(`/backups/jobs/${encodeURIComponent(activeJob.id)}`, "GET", undefined, undefined, controller.signal).then(job => {
        if (controller.signal.aborted) return;
        setActiveJob(job);
        if (job.state === "complete") {
          setCursors([""]);
          setFeedback({tone: "success", text: t("Backup {bundle} completed.", {bundle: job.bundle})});
          setAttempt(v => v + 1);
        } else if (job.state === "failed") {
          setFeedback({tone: "error", text: t("Backup {bundle} failed: {error}", {bundle: job.bundle, error: job.error || "unknown error"})});
          setAttempt(v => v + 1);
        }
      }, error => {
        if (controller.signal.aborted) return;
        if (!(error instanceof APIError && error.status === 404) && ++failures < 3) {
          timer = window.setTimeout(poll, 2000);
          return;
        }
        lostJob.current = activeJob;
        setActiveJob(undefined);
        setFeedback({tone: "error", text: t("The outcome of backup {bundle} is unknown. Refresh the folder and check the bundle before trying again.", {bundle: activeJob.bundle})});
        setCursors([""]);
        setAttempt(v => v + 1);
      });
    };
    let timer = window.setTimeout(poll, 2000);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [activeJob]);

  const startBackup = async () => {
    if (starting || activeJob?.state === "running") return;
    setStarting(true);
    setFeedback(undefined);
    try {
      const job = await api<BackupJob>("/backups", "POST", label.trim() ? {label: label.trim()} : {});
      setActiveJob(job);
      setLabel("");
      setFeedback({tone: "info", text: t("Backup {bundle} started…", {bundle: job.bundle})});
    } catch (error) {
      setFeedback({tone: "error", text: errorText(error)});
    } finally {
      setStarting(false);
    }
  };

  const verifyBundle = async (name: string) => {
    setVerifying(true);
    setFeedback({tone: "info", text: t("Checking backup {name}…", {name})});
    try {
      await api<null>(`/backups/bundles/${encodeURIComponent(name)}/verify`, "POST");
      setFeedback({tone: "success", text: t("Inventory and files verified for {name}.", {name})});
    } catch {
      setFeedback({tone: "error", text: t("Could not verify {name}. Keep older backups until you check the files.", {name})});
    } finally {
      setVerifying(false);
    }
  };

  const removeBundle = async (name: string) => {
    if (deleting) return;
    setDeleting(name);
    setConfirmDelete("");
    setFeedback(undefined);
    try {
      await api<null>(`/backups/bundles/${encodeURIComponent(name)}`, "DELETE");
      setFeedback({tone: "success", text: t("Deleted backup bundle {name}.", {name})});
      setAttempt(v => v + 1);
    } catch (error) {
      setFeedback({tone: "error", text: errorText(error)});
    } finally {
      setDeleting("");
    }
  };

  const date = (value: string) => new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(new Date(value));
  const latest = status?.latest_complete_at ?? status?.items.find(item => item.state === "complete" && item.this_site)?.created_at;
  const folder = status?.directory ?? "";
  const stateLabel = (item: BackupEntry) => item.state === "incomplete" ? t("No manifest") : item.state === "invalid" ? t("Unreadable manifest") :
    item.this_site ? t("Manifest only") : t("Another site");
  const running = activeJob?.state === "running";

  return <main id="main" className="ps-main ps-tools-screen ps-backups" lang={locale}>
    {/* One way to start a backup from the desk: the form beside the list, which also takes a label. */}
    <ScreenHeader title={t("Backups")} actions={<>
      <button type="button" className="rc-button" disabled={!current} onClick={() => setAttempt(value => value + 1)}>{t("Refresh")}</button>
    </>}>
      {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>{feedback.text}</Notice>}
      {running && activeJob && <Notice tone="info">{t("Backup {bundle} is in progress (started {date}). This page updates automatically when finished.", {bundle: activeJob.bundle, date: date(activeJob.started_at)})}</Notice>}
      {current?.failed && <Notice tone="error">{t("Could not load the backup status.")}</Notice>}
      {status && !status.configured && <Notice tone="info">{t("Backups are taken with the command line. To list them here, start the server with --backup-dir (or PRESSPROUT_BACKUP_DIR) set to the folder that holds the bundles.")}</Notice>}
      {status?.configured && !status.available && <Notice tone="error">{t("The backups folder could not be read.")} <code>{folder}</code></Notice>}
      {status?.configured && status.available && !status.can_create && status.preflight_error && <Notice tone="warning">
        {t("Live desk/MCP backups are not ready on this server: {error}", {error: status.preflight_error})}
      </Notice>}
      {status?.available && (latest
        ? <Notice tone="info">{t("Latest backup manifest for this site: {date} ({relative}).", {date: date(latest), relative: formatRelative(new Date(latest), new Date(), locale)})}</Notice>
        : <Notice tone="warning">{t("No backup manifest for this site is in the backups folder.")}</Notice>)}
    </ScreenHeader>
    {!current && <p role="status">{t("Loading backups…")}</p>}
    {status?.configured && <div className="ps-tools-with-aside">
      <div className="ps-tools-main">
        {status.available && <ListTable<BackupEntry> label={t("Bundles in the backups folder")} rows={status.items} labels={labels.listTable}
          pagination={{page: cursors.length, hasNext: !!status.next, labels: labels.paginationLabels, disabled: !!deleting,
            onPage: target => {
              setConfirmDelete("");
              setCursors(target > cursors.length && status.next ? [...cursors, status.next] : cursors.slice(0, target));
              setAttempt(value => value + 1);
            }}}
          rowKey={item => item.name} empty={t("No bundles in the backups folder.")}
          rowClassName={item => item.state === "complete" && item.this_site ? undefined : "is-muted"}
          columns={[
            {key: "name", header: t("Bundle"), primary: true, className: "ps-backup-bundle", render: item => <code>{item.name}</code>},
            {key: "created", header: t("Created at"), className: "ps-backup-nowrap", render: item => item.created_at ? <time dateTime={item.created_at}>{date(item.created_at)}</time> : "—"},
            {key: "engine", header: t("Database"), className: "ps-backup-nowrap", render: item => item.engine ? engines[item.engine] ?? item.engine : "—"},
            {key: "modules", header: t("Modules"), className: "ps-backup-nowrap", render: item => item.state === "complete" ? new Intl.NumberFormat(locale).format(item.modules) : "—"},
            {key: "inventory", header: t("Inventory"), className: "ps-backup-nowrap", render: item => item.inventory_bytes ? formatBytes(item.inventory_bytes, locale) : "—"},
            {key: "state", header: t("State"), className: "ps-backup-nowrap", render: item => <span className={item.state === "complete" && item.this_site ? "ps-badge" : "ps-badge is-pending"}>{stateLabel(item)}</span>},
            {key: "actions", header: t("Actions"), render: item => item.state === "complete" && item.this_site ? !item.manageable ? <span>{t("Rename this folder on the server using a name like Before-upgrade, then refresh.")}</span> : <div style={{display: "flex", gap: "0.4rem", flexWrap: "wrap"}}>
              <button className="rc-button" type="button" disabled={verifying} onClick={() => void verifyBundle(item.name)}>{t("Verify files")}</button>
              {status.can_download && <a className="rc-button" href={`/api/v1/backups/bundles/${encodeURIComponent(item.name)}/archive`}>{t("Download")}</a>}
              {confirmDelete === item.name
                ? <>
                  <button type="button" className="rc-button" disabled={deleting === item.name} onClick={() => void removeBundle(item.name)}>{t("Confirm delete")}</button>
                  <button type="button" className="rc-button" onClick={() => setConfirmDelete("")}>{t("Cancel")}</button>
                </>
                : <button type="button" className="rc-button" disabled={Boolean(deleting) || (running && activeJob?.bundle === item.name)} onClick={() => setConfirmDelete(item.name)}>{t("Delete")}</button>}
            </div> : <span>—</span>},
          ]}/>}
        {status.available && <p className="ps-settings-note">{t("A bundle without a manifest did not finish or is still being written.")}</p>}
      </div>
      <aside className="ps-tools-aside">
        {status.can_create && <PostBox title={t("Create a new backup")}>
          <p className="ps-settings-note">{t("Creates a full verified bundle (database dump, private files, and installed themes) inside the server backup folder. Also available over Remote MCP (create_backup).")}</p>
          <form onSubmit={e => { e.preventDefault(); void startBackup(); }} style={{display: "flex", flexDirection: "column", gap: "0.55rem", marginTop: "0.5rem"}}>
            <label htmlFor="ps-backup-label" className="ps-settings-note">{t("Optional label (letters, digits, hyphens)")}</label>
            <input id="ps-backup-label" className="form-control" lang="en" maxLength={48} placeholder="before-upgrade" value={label} disabled={starting || running || Boolean(status.active_job)} onChange={e => setLabel(e.target.value)}/>
            <div>
              <button type="submit" className="ps-primary btn btn-primary" disabled={starting || running || Boolean(status.active_job)}>
                {running ? t("Backup running…") : starting ? t("Starting…") : t("Create backup")}
              </button>
            </div>
          </form>
        </PostBox>}
        <PostBox title={t("Where backups are read")}>
          <dl className="ps-facts"><dt>{t("Folder")}</dt><dd><code>{folder}</code></dd></dl>
          <p className="ps-settings-note">{status.can_download ? t("Archive downloads (.tar.gz) are enabled.") : t("Archive downloads are disabled. Enable them in Settings › Operations.")}</p>
        </PostBox>
        <PostBox title={t("From the command line")}>
          <p className="ps-settings-note">{t("Run on the server, with a new bundle folder inside the backups folder:")}</p>
          <pre className="ps-command" lang="en">{`pressprout backup --output ${joinFolder(folder, "<new-bundle>")} --private-files-dir <private-files> --themes-dir <themes>`}</pre>
        </PostBox>
      </aside>
    </div>}
  </main>;
}

function joinFolder(folder: string, name: string) {
  const separator = folder.includes("\\") && !folder.includes("/") ? "\\" : "/";
  return folder.replace(/[\\/]+$/, "") + separator + name;
}
