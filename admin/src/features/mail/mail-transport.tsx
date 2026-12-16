import {useEffect, useState} from "react";
import {ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {DeliveryStatus} from "./delivery-status";
import {attemptLabels} from "./labels";
import {mailHealth, problemCode, sendTransportTest} from "./mail-api";
import {mailWorkerStaleAfter as staleAfter} from "./mail-api";
import type {ConnectionHealth, ConnectionReport, MailHealth, TransportReport, WorkerReport} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {RoutesEditor} from "./routes-editor";
import {formatRelative, StatusPill, useNow} from "./ui/parts";
import type {StatusTone} from "./ui/parts";

type Message = Extract<keyof typeof mailMessages, string>;

interface ConnectionRow {key: string; report?: ConnectionReport; health?: ConnectionHealth;}

/** The configured connections first, then aliases seen only in recent attempts. */
export function connectionRows(transport: TransportReport | undefined, health: ConnectionHealth[]): ConnectionRow[] {
  const rows: ConnectionRow[] = (transport?.connections ?? []).map(report => ({key: report.key ?? "", report, health: health.find(item => item.key === (report.key ?? ""))}));
  for (const item of health) if (!rows.some(row => row.key === item.key)) rows.push({key: item.key, health: item});
  return rows;
}

/** Whether the workers seen recently describe different transports. */
export function workersDisagree(workers: WorkerReport[], since: number): boolean {
  const recent = workers.filter(worker => new Date(worker.reported_at).getTime() >= since).map(worker => JSON.stringify(worker.transport ?? null));
  return new Set(recent).size > 1;
}

const securityLabels: Record<string, Message> = {starttls: "STARTTLS", implicit: "Implicit TLS", plain: "Plaintext (loopback only)", https: "HTTPS"};
const transportLabels: Record<string, Message> = {direct: "Built-in direct delivery", smtp: "SMTP", postmark: "Postmark API", ses: "Amazon SES API", mailgun: "Mailgun API", sendgrid: "SendGrid API", other: "Other"};

// Tools › Mail › Transport: what the delivery workers report about their configuration, the
// queue, each connection's recent outcomes, and a test message to the operator's own address.
// Workers without their own settings deliver through the site's mail routes, edited here.
export function MailTransport({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const now = useNow();
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{attempt: number; health?: MailHealth; failed?: string}>();
  const [testID, setTestID] = useState<string>();
  const [testProblem, setTestProblem] = useState<Message>();
  const [pending, setPending] = useState(false);
  const current = loaded?.attempt === attempt ? loaded : undefined;
  const health = loaded?.health;

  useEffect(() => {
    const controller = new AbortController();
    mailHealth(controller.signal).then(
      value => { if (!controller.signal.aborted) setLoaded({attempt, health: value}); },
      error => { if (!controller.signal.aborted) setLoaded(previous => ({attempt, health: previous?.health, failed: errorText(error)})); });
    return () => controller.abort();
  }, [attempt]);

  const number = (value: number) => new Intl.NumberFormat(locale).format(value);
  const relative = (value: string) => formatRelative(new Date(value), now, locale);
  const sendTest = async () => {
    setPending(true);
    setTestID(undefined);
    setTestProblem(undefined);
    try {
      setTestID((await sendTransportTest(locale)).mail_id);
    } catch (error) {
      const code = problemCode(error);
      setTestProblem(code === "mail-sender" ? "Test messages need a sender: start the server with --mail-from (PRESSPROUT_MAIL_FROM)."
        : code === "operator-mailbox" ? "Your account has no recovery email address to receive the test. An operator enrolls one with pressprout user recovery-email."
        : "Could not queue the test message.");
    } finally {
      setPending(false);
    }
  };

  const refresh = <button type="button" className="rc-button" disabled={!current} onClick={() => setAttempt(value => value + 1)}>{t("Refresh")}</button>;
  if (!current && !health) return <p role="status">{t("Loading the transport report…")}</p>;
  if (!health) return <Notice tone="error">{t("Could not load the transport report.")} <span lang="en">{current?.failed}</span> {refresh}</Notice>;

  const counts = health.counts;
  const waiting = (counts.queued ?? 0) + (counts.leased ?? 0);
  const latest = health.workers[0];
  const report = latest?.transport;
  const age = latest ? now.getTime() - new Date(latest.reported_at).getTime() : Infinity;
  const workerTone: StatusTone = !latest ? "bad" : age > staleAfter ? "warn" : "ok";
  const activeSince = now.getTime() - staleAfter;
  const active = health.workers.filter(worker => new Date(worker.reported_at).getTime() >= activeSince).length;
  const rows = connectionRows(report, health.connections);
  const outcomes = (row: ConnectionRow) => {
    const o = row.health?.outcomes ?? {};
    const parts = [
      o.accepted && t("{count} sent", {count: number(o.accepted)}),
      o.transient && t("{count} retried", {count: number(o.transient)}),
      o.failed && t("{count} failed", {count: number(o.failed)}),
      o.unknown && t("{count} unknown", {count: number(o.unknown)}),
      o.started && t("{count} in progress", {count: number(o.started)}),
    ].filter(Boolean);
    return parts.length ? parts.join(" · ") : t("No attempts");
  };
  const configuration = !report || age > staleAfter ? t("Not reported") : report.configuration === "routes"
    ? t("Routes file with {count} connections and {routes} sender routes", {count: number(report.connections.length), routes: number(report.sender_routes)})
    : report.configuration === "site" ? (report.problem ? t("The site's mail routes could not be loaded: {problem}", {problem: report.problem})
      : report.builtin_fallback_active ? t("Automatic delivery to recipient mail servers")
      : report.generation ? t("The site's mail routes, version {version}", {version: number(report.generation)}) : t("No mail transport"))
    : report.configuration === "smtp" ? t("Individual SMTP settings") : t("No mail transport");
  const set = (value: boolean) => value ? t("Set") : t("Not set");

  return <div className="ps-mail-transport">
    {current?.failed && <Notice tone="error">{t("Could not load the transport report.")} <span lang="en">{current.failed}</span></Notice>}
    {(counts.unknown ?? 0) > 0 && <Notice tone="warning">
      {t("{count} messages have an unknown outcome and wait for your review.", {count: number(counts.unknown ?? 0)})}{" "}
      <a href={deskHref("tools/mail", {state: "unknown"})}>{t("Review unknown mail")}</a>
    </Notice>}
    {!latest && <Notice tone="error">{t("No worker has reported in the last 7 days. Queued mail is not delivered until pressprout worker runs with a mail transport.")}</Notice>}
    {report?.configuration === "none" && age <= staleAfter && <Notice tone="warning">{t("The worker runs without a mail transport, so queued mail waits. Start it with --smtp-routes-file or the PRESSPROUT_SMTP_* settings.")}</Notice>}
    {report?.configuration === "site" && report.problem && age <= staleAfter && <Notice tone="error">{t("The worker could not load the site's mail routes, so queued mail waits: {problem}", {problem: report.problem})}</Notice>}
    {workersDisagree(health.workers, activeSince) && <Notice tone="warning">{t("Running workers report different mail configurations. Give every mail worker the same settings.")}</Notice>}
    <div className="ps-mail-stats" role="list" aria-label={t("Queue in the last 7 days")}>
      <div role="listitem" className="ps-mail-stat"><strong>{number(counts.accepted ?? 0)}</strong><span>{t("Sent")}</span></div>
      <div role="listitem" className="ps-mail-stat"><strong>{number(counts.failed ?? 0)}</strong><span>{t("Failed")}</span></div>
      <div role="listitem" className="ps-mail-stat"><strong>{number(waiting)}</strong><span>{health.oldest_due_at
        ? t("Waiting, oldest due {relative}", {relative: relative(health.oldest_due_at)}) : t("Waiting")}</span></div>
      <div role="listitem" className="ps-mail-stat"><strong>{number(counts.unknown ?? 0)}</strong><span>{t("Unknown, need review")}</span></div>
    </div>
    <div className="ps-mail-columns">
      <div className="ps-mail-main">
        <PostBox title={t("Delivery worker")}>
          <dl className="ps-mail-facts">
            <dt>{t("Status")}</dt><dd><StatusPill tone={workerTone}>{!latest ? t("No reports") : age > staleAfter ? t("Not reporting") : t("Reporting")}</StatusPill>
              {latest && <> {t("Last report {relative}. Running workers: {count}.", {relative: relative(latest.reported_at), count: number(active)})}</>}</dd>
            {latest && <><dt>{t("Started")}</dt><dd>{relative(latest.started_at)}</dd></>}
            <dt>{t("Configuration")}</dt><dd>{configuration}</dd>
            {report?.default && <><dt>{t("Default connection")}</dt><dd><code lang="en">{report.default}</code>
              {report.fallback && <> {t("falls back to {connection} after a temporary failure", {connection: report.fallback})}</>}</dd></>}
            {report && <><dt>{t("Password recovery key")}</dt><dd>{set(report.recovery_key)}</dd>
              <dt>{t("Failure alerts")}</dt><dd>{set(report.failure_alerts)}</dd></>}
          </dl>
        </PostBox>
        <ListTable<ConnectionRow> label={t("Connections")} rows={rows} rowKey={row => row.key || "smtp"} labels={labels.listTable}
          empty={t("No connection is configured or used yet.")}
          rowClassName={row => row.report ? undefined : "is-muted"}
          columns={[
            {key: "connection", header: t("Connection"), primary: true, render: row => <>
              <span className="ps-mail-title">{row.key ? <code lang="en">{row.key}</code> : t("Individual SMTP settings")}</span>
              {row.report?.address && <code className="ps-mail-id" lang="en">{row.report.address}</code>}
              {row.report?.message_stream && <span className="ps-mail-id">{t("Stream {stream}", {stream: row.report.message_stream})}</span>}
              {!row.report && <span className="ps-mail-id">{t("Not in the reported configuration")}</span>}
            </>},
            {key: "transport", header: t("Transport"), render: row => row.report ? t(transportLabels[row.report.transport] ?? "Other") : "—"},
            {key: "security", header: t("Security"), render: row => row.report ? (securityLabels[row.report.security] ? t(securityLabels[row.report.security]) : row.report.security) : "—"},
            {key: "authentication", header: t("Authentication"), render: row => row.report ? (row.report.credential_source === "deployment" ? t("Worker managed") : set(row.report.authentication)) : "—"},
            {key: "sender", header: t("Sender override"), render: row => row.report?.from_address ? <code lang="en">{row.report.from_address}</code> : t("None")},
            {key: "outcomes", header: t("Last 7 days"), render: row => outcomes(row)},
            {key: "last", header: t("Last attempt"), render: row => row.health ? <>
              {t(attemptLabels[row.health.last_outcome] ?? "Unknown")} {relative(row.health.last_attempt_at)}
              {row.health.last_code && <> <code lang="en">{row.health.last_code}</code></>}
            </> : "—"},
          ]}/>
        <RoutesEditor workers={health.workers} onDirty={onDirty} onBusy={onBusy} onSaved={() => window.setTimeout(() => setAttempt(value => value + 1), 15_000)}/>
      </div>
      <aside className="ps-mail-aside">
        <PostBox title={t("Send a test message")}>
          <p className="ps-mail-note">{t("The message goes to your own recovery address through the queue and the worker, like every notification, and appears in the log.")}</p>
          <button type="button" className="rc-button" disabled={pending || !health.test_sender} onClick={() => void sendTest()}>{t("Send test message")}</button>
          {!health.test_sender && <p className="ps-mail-note">{t("Test messages need a sender: start the server with --mail-from (PRESSPROUT_MAIL_FROM).")}</p>}
          {testProblem && <Notice tone="error" inline>{t(testProblem)}</Notice>}
          {testID && <DeliveryStatus id={testID}/>}
        </PostBox>
        <PostBox title={t("Where workers take their settings")}>
          <p className="ps-mail-note">{t("A worker started without a routes file or SMTP settings uses the site's mail routes below and reloads them when they change. A worker with its own routes file or PRESSPROUT_SMTP_* settings keeps them.")}</p>
          <p className="ps-mail-note">{t("Before mail routes have ever been saved, delivery is automatic. No local mail server is needed. Outbound port 25 and a configured sending domain are required. Removing saved routes stops delivery.")}</p>
          <pre className="ps-mail-command" lang="en">pressprout worker</pre>
        </PostBox>
        <div className="ps-mail-actions">{refresh}</div>
      </aside>
    </div>
  </div>;
}
