import type {MailSecretMeta} from "./mail-api";
import {useEffect, useId, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {isStale, mailRoutes, problemCode, reloadMailCredentials, saveMailRoutes} from "./mail-api";
import type {MailRoutes, WorkerReport} from "./mail-api";
import {mailMessages} from "./mail-messages";
import {connectionProblems, credentialSet, documentFromDraft, draftFromDocument, draftProblems, emptyConnection, withFallback, withoutConnection} from "./routes-model";
import type {ConnectionDraft, RoutesDraft, RoutesProblem, SMTPMode, Transport} from "./routes-model";
import {ConnectionTestBar, MailSetupWizard, ManagedSecretField} from "./mail-wizard";
import {ConfirmButton, StatusPill} from "./ui/parts";

type Message = Extract<keyof typeof mailMessages, string>;

function problemText(problem: RoutesProblem): {message: Message; values?: Record<string, string>} {
  switch (problem.code) {
  case "no-connection": return {message: "Add at least one connection."};
  case "key": return {message: "{key}: a connection name starts with a lowercase letter and has up to 32 lowercase letters, digits, hyphens or underscores.", values: {key: problem.key || "—"}};
  case "duplicate-key": return {message: "{key}: two connections have this name.", values: {key: problem.key}};
  case "default": return {message: "Choose the default connection."};
  case "fallback": return {message: "The fallback must be another configured connection."};
  case "address": return {message: "{key}: enter the SMTP host and port, such as smtp.example.org:587.", values: {key: problem.key}};
  case "credentials": return {message: "{key}: enter both a username and a password file, or neither.", values: {key: problem.key}};
  case "absolute": return {message: "{key}: credential files are absolute paths on the worker host, such as /run/secrets/smtp-password.", values: {key: problem.key}};
  case "sendgrid": return {message: "{key}: enter a SendGrid region and token file.", values: {key: problem.key}};
  case "mailgun": return {message: "{key}: enter a Mailgun region, sending domain, and token file.", values: {key: problem.key}};
  case "event-server": return {message: "{key}: enter a valid Postmark server ID.", values: {key: problem.key}};
  case "region": return {message: "{key}: enter an AWS region, such as us-east-1.", values: {key: problem.key}};
  case "configuration-set": return {message: "{key}: enter a valid SES configuration set.", values: {key: problem.key}};
  case "token": return {message: "{key}: Postmark needs a server token file.", values: {key: problem.key}};
  case "plain": return {message: "{key}: plaintext SMTP is only for a loopback sink without authentication; tick that it is local.", values: {key: problem.key}};
  case "use-fallback": return {message: "{key}: choose a fallback connection other than this one first.", values: {key: problem.key}};
  case "sender": return {message: "{sender}: enter one plain address.", values: {sender: problem.sender}};
  case "duplicate-sender": return {message: "Keep only one route for {sender}.", values: {sender: problem.sender}};
  case "sender-connection": return {message: "{sender}: choose a configured connection.", values: {sender: problem.sender}};
  }
}

/** Whether all recently reporting workers that read the site's routes loaded this version. */
function workerState(routes: MailRoutes | undefined, workers: WorkerReport[]): {tone: "ok" | "warn" | "bad" | "neutral"; message: Message; values?: Record<string, string>} {
  const site = workers.filter(worker => worker.transport?.configuration === "site" && Date.now() - new Date(worker.reported_at).getTime() <= 3 * 60_000);
  if (site.length === 0) return {tone: "warn", message: "No recent worker is using the site's routes."};
  const failed = site.find(worker => worker.transport?.problem)?.transport;
  if (failed?.problem) return failed.attempted_generation
    ? {tone: "bad", message: "The worker could not load version {version}: {problem}", values: {version: String(failed.attempted_generation), problem: failed.problem}}
    : {tone: "bad", message: "The worker could not load the site's mail routes, so queued mail waits: {problem}", values: {problem: failed.problem}};
  if (!routes?.version) {
    if (site.every(worker => worker.transport?.builtin_fallback_active)) return {tone: "ok", message: "Automatic delivery to recipient mail servers"};
    if (site.some(worker => worker.transport?.builtin_fallback_active || worker.transport?.generation)) {
      return {tone: "warn", message: "Running workers report different mail configurations. Give every mail worker the same settings."};
    }
    return {tone: "neutral", message: "No routes are saved. Workers without their own settings deliver nothing."};
  }
  if (site.some(worker => (worker.transport?.generation ?? 0) !== routes.version)) return {tone: "warn", message: "Workers load version {version} within a few seconds.", values: {version: String(routes.version)}};
  return {tone: "ok", message: "Workers deliver with version {version}.", values: {version: String(routes.version)}};
}

// Tools › Mail › Transport › Mail routes: the site's versioned routes document, edited like a
// worker's routes file. Workers without a routes file or SMTP settings reload it when it changes.
// Credentials are references to files on each worker host; the desk shows only set or not set.
export function RoutesEditor({workers, onDirty, onBusy, onSaved}: {
  workers: WorkerReport[]; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; onSaved: () => void;
}) {
  const t = useMessages(mailMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{attempt: number; routes?: MailRoutes; failed?: string}>();
  const [draft, setDraft] = useState<RoutesDraft>();
  const [editing, setEditing] = useState<{index: number; connection: ConnectionDraft}>();
  const [wizardOpen, setWizardOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [feedback, setFeedback] = useState<{tone: "success" | "warning" | "error"; message: Message; detail?: string}>();
  const [showProblems, setShowProblems] = useState(false);
  const current = loaded?.attempt === attempt ? loaded : undefined;
  const routes = current?.routes;

  useEffect(() => {
    const controller = new AbortController();
    mailRoutes(controller.signal).then(
      value => { if (!controller.signal.aborted) { setLoaded({attempt, routes: value}); setDraft(draftFromDocument(value.document)); setEditing(undefined); } },
      error => { if (!controller.signal.aborted) setLoaded({attempt, failed: errorText(error)}); });
    return () => controller.abort();
  }, [attempt]);
  const saved = routes ? JSON.stringify(draftFromDocument(routes.document)) : "";
  const dirty = Boolean(draft && routes && (JSON.stringify(draft) !== saved || editing));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(pending); }, [pending, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);

  if (!current) return <PostBox title={t("Mail routes")}><p role="status">{t("Loading the mail routes…")}</p></PostBox>;
  if (!routes || !draft) return <PostBox title={t("Mail routes")}><Notice tone="error" inline>{t("Could not load the mail routes.")} <span lang="en">{current.failed}</span>{" "}
    <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice></PostBox>;

  const problems = draftProblems(draft);
  const state = workerState(routes, workers);
  const update = (change: Partial<RoutesDraft>) => setDraft(previous => previous && {...previous, ...change});
  const keys = draft.connections.map(c => c.key);
  const workerAuth = (key: string) => {
    const report = workers.find(worker => worker.transport?.configuration === "site")?.transport;
    return report?.connections.find(c => c.key === key)?.authentication;
  };
  const secretSaved = (meta: MailSecretMeta) => {
    setLoaded(previous => {
      if (!previous?.routes) return previous;
      const {version, secret_keys = []} = previous.routes;
      const keys = secret_keys.filter(key => key !== meta.key);
      if (meta.exists) keys.push(meta.key);
      return {...previous, routes: {...previous.routes, secret_keys: keys,
        version: meta.base_version === version && meta.routes_version ? meta.routes_version : version}};
    });
    onSaved();
  };
  const finish = async (document: ReturnType<typeof documentFromDraft> | null) => {
    setPending(true);
    setFeedback(undefined);
    try {
      await saveMailRoutes(routes.version, document);
      setFeedback({tone: "success", message: document ? "Mail routes saved. Workers reload them within a few seconds." : "Mail routes removed. Workers without their own settings stop delivering."});
      setShowProblems(false);
      setAttempt(value => value + 1);
      onSaved();
    } catch (error) {
      if (isStale(error)) setFeedback({tone: "warning", message: "Someone else changed the mail routes. Reload them; your changes are kept until you do."});
      else setFeedback({tone: "error", message: problemCode(error) === "routes" ? "The server refused these routes." : "Could not save the mail routes.", detail: errorText(error)});
    } finally {
      setPending(false);
    }
  };
  const save = () => {
    if (problems.length) { setShowProblems(true); return; }
    void finish(documentFromDraft(draft));
  };
  const reloadCredentials = async () => {
    setPending(true);
    setFeedback(undefined);
    try {
      await reloadMailCredentials(routes.version);
      setFeedback({tone: "success", message: "Workers using site routes will reload their credentials."});
      setAttempt(value => value + 1);
      onSaved();
    } catch (error) {
      if (isStale(error)) setFeedback({tone: "warning", message: "Someone else changed the mail routes. Reload them; your changes are kept until you do."});
      else setFeedback({tone: "error", message: "Could not reload credentials.", detail: errorText(error)});
    } finally {
      setPending(false);
    }
  };
  const saveConnection = (connection: ConnectionDraft) => {
    if (!editing) return;
    const connections = [...draft.connections];
    const previousKey = editing.index >= 0 ? connections[editing.index].key : "";
    const nextFallback = draft.fallback === previousKey && previousKey ? connection.key : draft.fallback;
    const cleaned = (!nextFallback || nextFallback === connection.key) ? {...connection, useFallback: false} : connection;
    if (editing.index >= 0) connections[editing.index] = cleaned; else connections.push(cleaned);
    const rename = (key: string) => key === previousKey && previousKey ? cleaned.key : key;
    const nextDefault = rename(draft.defaultKey) || (connections.length === 1 ? cleaned.key : draft.defaultKey);
    const resolvedFallback = nextFallback === nextDefault ? "" : nextFallback;
    setDraft(previous => previous && withFallback({
      ...previous,
      connections,
      defaultKey: nextDefault,
      senders: previous.senders.map(s => ({...s, connection: rename(s.connection)})),
    }, resolvedFallback));
    setEditing(undefined);
  };
  const applyWizardConnection = (connection: ConnectionDraft) => {
    setDraft(previous => {
      if (!previous) return previous;
      const connections = [...previous.connections, connection];
      const nextDefault = previous.defaultKey || connection.key;
      return withFallback({...previous, connections, defaultKey: nextDefault}, previous.fallback === nextDefault ? "" : previous.fallback);
    });
    setWizardOpen(false);
  };
  const removeConnection = (index: number) => {
    setDraft(previous => previous && withoutConnection(previous, index));
  };

  return <PostBox title={t("Mail routes")}>
    <p className="ps-mail-note">{t("Workers started without a routes file or SMTP settings deliver through these routes and reload them when you save. Passwords and tokens stay in files on each worker host; enter their paths, never their contents.")}</p>
    <p><StatusPill tone={state.tone}>{routes.version ? t("Version {version}", {version: new Intl.NumberFormat(locale).format(routes.version)}) : t("Not set")}</StatusPill> {t(state.message, state.values)}</p>
    {workers.length > 0 && <ul>
      {workers.map(worker => {
        const stale = Date.now() - new Date(worker.reported_at).getTime() > 3 * 60_000 || !worker.transport;
        const own = worker.transport?.configuration === "routes" || worker.transport?.configuration === "smtp";
        const none = worker.transport?.configuration === "none";
        const status = own ? undefined : workerState(routes, [worker]);
        return <li key={worker.worker_id}><code>{worker.worker_id}</code>{" · "}
          {stale ? t("Not reporting") : own ? t("Worker uses its own settings.") : none ? t("No mail transport") : status && t(status.message, status.values)}
          {worker.transport?.configuration === "site" && worker.transport.generation ? <> · {t("Version {version}", {version: new Intl.NumberFormat(locale).format(worker.transport.generation)})}</> : null}{" · "}
          {formatDeskDateTime(worker.reported_at, locale)}</li>;
      })}
    </ul>}
    {feedback && <Notice tone={feedback.tone} dismissLabel={labels.dismiss} onDismiss={() => setFeedback(undefined)}>
      {t(feedback.message)}{feedback.detail && <> <span lang="en">{feedback.detail}</span></>}
      {feedback.tone === "warning" && <> <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Reload")}</button></>}
    </Notice>}
    {showProblems && problems.length > 0 && <Notice tone="error" inline><ul className="ps-mail-problems">
      {problems.map((problem, index) => { const text = problemText(problem); return <li key={index}>{t(text.message, text.values)}</li>; })}
    </ul></Notice>}
    <ListTable<ConnectionDraft> label={t("Connections in the routes")} rows={draft.connections} rowKey={c => c.key || "new"} labels={labels.listTable}
      empty={t("No connection yet. Add the relay this site sends through.")}
      rowActions={c => { const index = draft.connections.indexOf(c); return [
        {key: "edit", label: t("Edit"), onSelect: () => setEditing({index, connection: {...c}}), disabled: pending},
        {key: "remove", label: t("Remove"), tone: "danger" as const, onSelect: () => removeConnection(index), disabled: pending},
      ]; }}
      columns={[
        {key: "name", header: t("Connection"), primary: true, render: c => <>
          <span className="ps-mail-title"><code lang="en">{c.key}</code>{c.key === draft.defaultKey && <> · {t("Default")}</>}{c.key === draft.fallback && <> · {t("Fallback")}</>}</span>
          <code className="ps-mail-id" lang="en">{c.transport === "postmark" ? "api.postmarkapp.com" : c.transport === "ses" ? c.region : c.transport === "mailgun" ? c.domain : c.transport === "sendgrid" ? c.region : c.address}</code>
        </>},
        {key: "transport", header: t("Transport"), render: c => c.transport === "postmark" ? t("Postmark API") : c.transport === "ses" ? t("Amazon SES API") : c.transport === "mailgun" ? t("Mailgun API") : c.transport === "sendgrid" ? t("SendGrid API") : t("SMTP")},
        {key: "credentials", header: t("Credentials"), render: c => <>{c.transport === "ses" ? t("Worker managed") : credentialSet(c) ? t("Set") : t("Not set")}
          {credentialSet(c) && workerAuth(c.key) === false && <> · {t("not loaded by the worker")}</>}</>},
        {key: "sender", header: t("Sender override"), render: c => c.fromAddress ? <code lang="en">{c.fromAddress}</code> : t("None")},
      ]}/>
    {wizardOpen ? <MailSetupWizard existingKeys={keys} managedSecrets={routes.managed_secrets} secretsDir={routes.secrets_dir} secretKeys={routes.secret_keys}
      onApply={applyWizardConnection} onCancel={() => setWizardOpen(false)} onSecretSaved={secretSaved}/>
      : editing ? <ConnectionForm key={editing.index} connection={editing.connection} keys={keys.filter((_, i) => i !== editing.index)}
      fallback={draft.fallback} defaultKey={draft.defaultKey} managedSecrets={routes.managed_secrets} secretsDir={routes.secrets_dir} secretKeys={routes.secret_keys}
      onSave={saveConnection} onCancel={() => setEditing(undefined)} onSecretSaved={secretSaved}/> :
      <div className="ps-mail-actions">
        <button type="button" className="ps-primary btn btn-primary" disabled={pending} onClick={() => setWizardOpen(true)}>{t("Setup wizard")}</button>
        <button type="button" className="rc-button" disabled={pending} onClick={() => setEditing({index: -1, connection: emptyConnection(draft.connections.length ? "" : "primary")})}>{t("Add connection")}</button>
      </div>}
    <FormTable className="ps-mail-form">
      <FormTableRow label={t("Default connection")}>
        {control => <select {...control} className="form-select" value={draft.defaultKey} disabled={pending} onChange={event => {
          const nextDefault = event.target.value;
          setDraft(previous => previous && withFallback({...previous, defaultKey: nextDefault}, previous.fallback === nextDefault ? "" : previous.fallback));
        }}>
          <option value="">{t("Choose…")}</option>
          {keys.map(key => <option key={key} value={key}>{key}</option>)}
        </select>}
      </FormTableRow>
      <FormTableRow label={t("Fallback")} description={t("After a temporary failure, a retry goes through this connection.")}>
        {control => <select {...control} className="form-select" value={draft.fallback} disabled={pending} onChange={event => setDraft(previous => previous && withFallback(previous, event.target.value))}>
          <option value="">{t("None")}</option>
          {keys.filter(key => key !== draft.defaultKey).map(key => <option key={key} value={key}>{key}</option>)}
        </select>}
      </FormTableRow>
      <FormTableRow label={t("Sender routes")} description={t("Mail from these senders goes through the chosen connection instead of the default.")} group>
        {() => <div className="ps-mail-senders">
          {draft.senders.map((route, index) => <div className="ps-mail-sender" key={index}>
            <input className="form-control" type="email" lang="en" aria-label={t("Sender {number}", {number: index + 1})} value={route.sender} disabled={pending}
              onChange={event => update({senders: draft.senders.map((s, i) => i === index ? {...s, sender: event.target.value} : s)})}/>
            <select className="form-select" aria-label={t("Connection for sender {number}", {number: index + 1})} value={route.connection} disabled={pending}
              onChange={event => update({senders: draft.senders.map((s, i) => i === index ? {...s, connection: event.target.value} : s)})}>
              <option value="">{t("Choose…")}</option>
              {keys.map(key => <option key={key} value={key}>{key}</option>)}
            </select>
            <button type="button" className="rc-button" disabled={pending} onClick={() => update({senders: draft.senders.filter((_, i) => i !== index)})}>{t("Remove")}</button>
          </div>)}
          <div><button type="button" className="rc-button" disabled={pending || !keys.length} onClick={() => update({senders: [...draft.senders, {sender: "", connection: draft.defaultKey}]})}>{t("Add sender route")}</button></div>
        </div>}
      </FormTableRow>
    </FormTable>
    <FormActions>
      <button type="button" className="ps-primary btn btn-primary" disabled={pending || !dirty || Boolean(editing)} onClick={save}>{t("Save routes")}</button>
      {routes.version > 0 && <button type="button" className="rc-button" disabled={pending || dirty} onClick={() => void reloadCredentials()}>{t("Reload credentials")}</button>}
      {routes.version > 0 && <ConfirmButton label={t("Remove routes")} question={t("Remove the site's mail routes? Workers that read them stop delivering until routes are saved again.")}
        confirmLabel={t("Remove routes")} cancelLabel={t("Cancel")} disabled={pending} onConfirm={() => void finish(null)}/>}
    </FormActions>
  </PostBox>;
}

// One connection of the routes: SMTP (host, security, account and password file) or Postmark
// (token file and message stream), with an optional sender override and fallback use.
function ConnectionForm({connection, keys, fallback, defaultKey, managedSecrets, secretsDir, secretKeys, onSave, onCancel, onSecretSaved}: {
  connection: ConnectionDraft; keys: string[]; fallback: string; defaultKey: string;
  managedSecrets?: boolean; secretsDir?: string; secretKeys?: string[];
  onSave: (connection: ConnectionDraft) => void; onCancel: () => void; onSecretSaved?: (meta: MailSecretMeta) => void;
}) {
  const t = useMessages(mailMessages);
  const id = useId();
  const [value, setValue] = useState(connection);
  const [showProblems, setShowProblems] = useState(false);
  const set = (change: Partial<ConnectionDraft>) => setValue(previous => ({...previous, ...change}));
  const smtp = value.transport === "smtp";
  const trimmedKey = value.key.trim();
  const taken = keys.includes(trimmedKey);
  const canUseFallback = Boolean(fallback) && trimmedKey !== fallback && trimmedKey !== defaultKey;
  const candidate = canUseFallback ? {...value, key: trimmedKey} : {...value, key: trimmedKey, useFallback: false};
  const issues = connectionProblems(candidate, keys, fallback);
  return <form className="ps-mail-connection-form" aria-labelledby={`${id}-title`} onSubmit={event => {
    event.preventDefault();
    if (issues.length > 0) { setShowProblems(true); return; }
    onSave(candidate);
  }}>
    <h3 id={`${id}-title`}>{connection.key ? t("Edit connection {key}", {key: connection.key}) : t("New connection")}</h3>
    {showProblems && issues.length > 0 && <Notice tone="error" inline><ul className="ps-mail-problems">
      {issues.map((problem, index) => { const text = problemText(problem); return <li key={index}>{t(text.message, text.values)}</li>; })}
    </ul></Notice>}
    <FormTable className="ps-mail-form">
      <FormTableRow label={t("Name")} description={taken ? t("Another connection has this name.") : t("Recorded with each attempt, such as primary or backup.")}>
        {control => <input {...control} className="form-control" lang="en" spellCheck={false} maxLength={32} value={value.key} onChange={event => set({key: event.target.value})}/>}
      </FormTableRow>
      <FormTableRow label={t("Transport")} group>
        {() => <>{(["smtp", "postmark", "ses", "mailgun", "sendgrid"] as const satisfies readonly Transport[]).map(transport => <label key={transport} className="ps-mail-check">
          <input type="radio" name={`${id}-transport`} checked={value.transport === transport} onChange={() => set({transport})}/> {transport === "smtp" ? t("SMTP") : transport === "ses" ? t("Amazon SES API") : transport === "mailgun" ? t("Mailgun API") : transport === "sendgrid" ? t("SendGrid API") : t("Postmark API")}
        </label>)}</>}
      </FormTableRow>
      {smtp ? <>
        <FormTableRow label={t("SMTP host and port")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} placeholder="smtp.example.org:587" value={value.address} onChange={event => set({address: event.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("Security")}>
          {control => <select {...control} className="form-select" value={value.mode} onChange={event => set({mode: event.target.value as SMTPMode})}>
            <option value="starttls">{t("STARTTLS")}</option>
            <option value="implicit">{t("Implicit TLS")}</option>
            <option value="plain">{t("Plaintext (loopback only)")}</option>
          </select>}
        </FormTableRow>
        {value.mode === "plain" && <FormTableRow label={t("Local sink")}>
          {() => <label className="ps-mail-check"><input type="checkbox" checked={value.allowLocalPlaintext} onChange={event => set({allowLocalPlaintext: event.target.checked})}/>
            {" "}{t("The host is a loopback address on the worker host, such as a local mail catcher.")}</label>}
        </FormTableRow>}
        <FormTableRow label={t("Username")} description={t("Optional. With a username, the password file is required.")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} autoComplete="off" value={value.username} onChange={event => set({username: event.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("Password file")} description={managedSecrets ? t("Paste the password or token to save it in a private file on the server, or set the path of an existing file.") : t("Absolute path of the file that holds the password on each worker host.")}>
          {control => <ManagedSecretField control={control} connectionKey={value.key} transport="smtp"
            pathValue={value.passwordFile} placeholder="/run/secrets/smtp-password"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={passwordFile => set({passwordFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </> : value.transport === "sendgrid" ? <>
        <FormTableRow label={t("SendGrid region")}>
          {control => <select {...control} className="form-select" value={value.region} onChange={event => set({region: event.target.value})}>
            <option value=""></option><option value="us">US</option><option value="eu">EU</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Token file")}>
          {control => <ManagedSecretField control={control} connectionKey={value.key} transport="sendgrid"
            pathValue={value.tokenFile} placeholder="/run/secrets/sendgrid-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </> : value.transport === "mailgun" ? <>
        <FormTableRow label={t("Mailgun region")}>
          {control => <select {...control} className="form-select" value={value.region} onChange={event => set({region: event.target.value})}>
            <option value=""></option><option value="us">US</option><option value="eu">EU</option><option value="au">AU</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Sending domain")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} value={value.domain} onChange={event => set({domain: event.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("Token file")}>
          {control => <ManagedSecretField control={control} connectionKey={value.key} transport="mailgun"
            pathValue={value.tokenFile} placeholder="/run/secrets/mailgun-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </> : value.transport === "ses" ? <>
        <FormTableRow label={t("AWS region")} description={t("The verified sender and SES service must be in this region.")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} value={value.region} onChange={event => set({region: event.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("SES configuration set")} description={t("Optional. Credentials are managed on each worker host.")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} value={value.configurationSet} onChange={event => set({configurationSet: event.target.value})}/>}
        </FormTableRow>
      </> : <>
        <FormTableRow label={t("Token file")} description={managedSecrets ? t("Paste the password or token to save it in a private file on the server, or set the path of an existing file.") : t("Absolute path of the file that holds the Postmark server token on each worker host.")}>
          {control => <ManagedSecretField control={control} connectionKey={value.key} transport="postmark"
            pathValue={value.tokenFile} placeholder="/run/secrets/postmark-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
        <FormTableRow label={t("Postmark server ID")} description={t("Required for event reporting; use the server that owns this token.")}>
          {control => <input {...control} className="form-control" lang="en" inputMode="numeric" value={value.eventServerID} onChange={event => set({eventServerID: event.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("Message stream")} description={t("Optional; outbound when empty.")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} value={value.messageStream} onChange={event => set({messageStream: event.target.value})}/>}
        </FormTableRow>
      </>}
      <FormTableRow label={t("Sender override")} description={t("Optional. Messages through this connection are sent from this address.")}>
        {control => <input {...control} className="form-control" type="email" lang="en" value={value.fromAddress} onChange={event => set({fromAddress: event.target.value})}/>}
      </FormTableRow>
      {((smtp && value.fromAddress) || canUseFallback) && <FormTableRow label={t("Retries")} group>
        {() => <>
          {smtp && value.fromAddress && <label className="ps-mail-check"><input type="checkbox" checked={value.matchReturnPath} onChange={event => set({matchReturnPath: event.target.checked})}/>
            {" "}{t("Use the sender override as the return path too")}</label>}
          {canUseFallback && <label className="ps-mail-check"><input type="checkbox" checked={value.useFallback} onChange={event => set({useFallback: event.target.checked})}/>
            {" "}{t("Retry through the fallback connection after a temporary failure")}</label>}
        </>}
      </FormTableRow>}
    </FormTable>
    <ConnectionTestBar connection={candidate}/>
    <FormActions>
      <button type="submit" className="rc-button" disabled={!value.key.trim() || taken}>{t("Keep connection")}</button>
      <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
    </FormActions>
  </form>;
}
