import {useEffect, useState} from "react";
import {ListTable, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {toolsMessages} from "./tools-messages";
import {formatBytes, formatRelative} from "./ui/parts";

interface BackupEntry {
  name: string; state: "complete" | "incomplete" | "invalid"; created_at?: string; modified_at: string;
  engine?: string; this_site: boolean; modules: number; inventory_bytes?: number;
}
interface BackupStatus {configured: boolean; directory?: string; available: boolean; items: BackupEntry[]; omitted: number; truncated: boolean}

const engines: Record<string, string> = {postgres: "PostgreSQL", mysql: "MySQL", mariadb: "MariaDB"};

// Tools › Backups: the bundles in the server's local backups folder (--backup-dir), read from
// their manifests. Backups are taken and restored with the command line.
export function BackupsScreen() {
  const t = useMessages(toolsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{attempt: number; status?: BackupStatus; failed?: boolean}>();
  const current = result?.attempt === attempt ? result : undefined;
  const status = current?.status;

  useEffect(() => {
    const controller = new AbortController();
    api<BackupStatus>("/backups", "GET", undefined, undefined, controller.signal).then(
      value => { if (!controller.signal.aborted) setResult({attempt, status: value}); },
      () => { if (!controller.signal.aborted) setResult({attempt, failed: true}); });
    return () => controller.abort();
  }, [attempt]);

  const date = (value: string) => new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(new Date(value));
  const latest = status?.items.find(item => item.state === "complete" && item.this_site && item.created_at);
  const folder = status?.directory ?? "";
  const stateLabel = (item: BackupEntry) => item.state === "incomplete" ? t("No manifest") : item.state === "invalid" ? t("Unreadable manifest") :
    item.this_site ? t("Complete") : t("Another site");
  return <main id="main" className="ps-main ps-tools-screen ps-backups" lang={locale}>
    <ScreenHeader title={t("Backups")} actions={<button type="button" className="rc-button" disabled={!current} onClick={() => setAttempt(value => value + 1)}>{t("Refresh")}</button>}>
      {current?.failed && <Notice tone="error">{t("Could not load the backup status.")}</Notice>}
      {status && !status.configured && <Notice tone="info">{t("Backups are taken with the command line. To list them here, start the server with --backup-dir (or PRESSPROUT_BACKUP_DIR) set to the folder that holds the bundles.")}</Notice>}
      {status?.configured && !status.available && <Notice tone="error">{t("The backups folder could not be read.")} <code>{folder}</code></Notice>}
      {status?.available && (latest?.created_at
        ? <Notice tone="success">{t("Latest complete backup of this site: {date} ({relative}).", {date: date(latest.created_at), relative: formatRelative(new Date(latest.created_at), new Date(), locale)})}</Notice>
        : <Notice tone="warning">{t("No complete backup of this site is in the backups folder.")}</Notice>)}
    </ScreenHeader>
    {!current && <p role="status">{t("Loading backups…")}</p>}
    {status?.configured && <div className="ps-tools-with-aside">
      <div className="ps-tools-main">
        {status.available && <ListTable<BackupEntry> label={t("Bundles in the backups folder")} rows={status.items} labels={labels.listTable}
          rowKey={item => item.name} empty={t("No bundles in the backups folder.")}
          rowClassName={item => item.state === "complete" && item.this_site ? undefined : "is-muted"}
          columns={[
            {key: "name", header: t("Bundle"), primary: true, render: item => <code>{item.name}</code>},
            {key: "created", header: t("Created at"), render: item => item.created_at ? <time dateTime={item.created_at}>{date(item.created_at)}</time> : "—"},
            {key: "engine", header: t("Database"), render: item => item.engine ? engines[item.engine] ?? item.engine : "—"},
            {key: "modules", header: t("Modules"), render: item => item.state === "complete" ? new Intl.NumberFormat(locale).format(item.modules) : "—"},
            {key: "inventory", header: t("Inventory"), render: item => item.inventory_bytes ? formatBytes(item.inventory_bytes, locale) : "—"},
            {key: "state", header: t("State"), render: item => <span className={item.state === "complete" && item.this_site ? "ps-badge" : "ps-badge is-pending"}>{stateLabel(item)}</span>},
          ]}/>}
        {status.available && <p className="ps-settings-note">{t("A bundle without a manifest did not finish or is still being written.")}</p>}
        {status.omitted > 0 && <p className="ps-settings-note">{t("{count} older bundles are not listed.", {count: new Intl.NumberFormat(locale).format(status.omitted)})}</p>}
        {status.truncated && <p className="ps-settings-note">{t("The folder holds more than 500 entries; only the first 500 were read.")}</p>}
      </div>
      <aside className="ps-tools-aside">
        <PostBox title={t("Where backups are read")}>
          <dl className="ps-facts"><dt>{t("Folder")}</dt><dd><code>{folder}</code></dd></dl>
          <p className="ps-settings-note">{t("The desk reads only the manifests in this folder on the server. It cannot start, download or restore a backup.")}</p>
        </PostBox>
        <PostBox title={t("Take a backup")}>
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
