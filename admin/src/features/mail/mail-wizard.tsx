import {useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, type FormTableRowProps} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {deleteMailSecret, saveMailSecret, testMailConnection} from "./mail-api";
import type {MailProbeResult, MailSecretMeta} from "./mail-api";
import {mailWizardMessages} from "./mail-wizard-messages";
import {emptyConnection} from "./routes-model";
import type {ConnectionDraft, SMTPMode, Transport} from "./routes-model";
import {StatusPill} from "./ui/parts";

type WizardMessage = Extract<keyof typeof mailWizardMessages, string>;

export interface MailProviderPreset {
  id: string;
  name: string;
  /** Without one, the provider's card shows its SMTP address. */
  subtitle?: WizardMessage;
  transport: Transport;
  suggestedKey: string;
  address?: string;
  mode?: SMTPMode;
  region?: string;
  usernameHint?: string;
  /** Absent when the provider needs no stored credential. */
  secretLabel?: WizardMessage;
  guidance: WizardMessage;
}

export const mailProviderPresets: readonly MailProviderPreset[] = [
  {
    id: "gmail", name: "Gmail / Google Workspace",
    transport: "smtp", suggestedKey: "gmail", address: "smtp.gmail.com:587", mode: "starttls",
    usernameHint: "you@yourdomain.com", secretLabel: "Google App Password",
    guidance: "Enable 2-Step Verification on the Google account, create a 16-character App Password, and use your full Gmail/Workspace address as the username.",
  },
  {
    id: "m365", name: "Microsoft 365 / Outlook",
    transport: "smtp", suggestedKey: "microsoft365", address: "smtp.office365.com:587", mode: "starttls",
    usernameHint: "notifications@yourdomain.com", secretLabel: "Mailbox password or App Password",
    guidance: "Ensure Authenticated SMTP (SMTP AUTH) is enabled for the mailbox in Microsoft 365 Admin Center.",
  },
  {
    id: "brevo", name: "Brevo (Sendinblue)",
    transport: "smtp", suggestedKey: "brevo", address: "smtp-relay.brevo.com:587", mode: "starttls",
    usernameHint: "your-brevo-login@smtp-brevo.com", secretLabel: "Brevo SMTP Key",
    guidance: "Create an SMTP key in Brevo › SMTP & API › SMTP. Use the SMTP login shown there as your username.",
  },
  {
    id: "mailjet", name: "Mailjet",
    transport: "smtp", suggestedKey: "mailjet", address: "in-v3.mailjet.com:587", mode: "starttls",
    usernameHint: "Mailjet API Key", secretLabel: "Mailjet Secret Key",
    guidance: "Use your Mailjet API Key as the SMTP username and your Secret Key as the password.",
  },
  {
    id: "postmark", name: "Postmark", subtitle: "API · Transactional email & bounce webhooks",
    transport: "postmark", suggestedKey: "postmark", secretLabel: "Postmark Server Token",
    guidance: "Copy the Server API Token from your Postmark Server › API Tokens tab. Optionally add your Server ID for bounce/delivery events.",
  },
  {
    id: "mailgun", name: "Mailgun", subtitle: "API · US / EU / AU regions",
    transport: "mailgun", suggestedKey: "mailgun", region: "us", secretLabel: "Mailgun API Key",
    guidance: "Choose the region that hosts your verified sending domain and supply a Private API Key with sending permission.",
  },
  {
    id: "sendgrid", name: "SendGrid", subtitle: "API · US / EU regions",
    transport: "sendgrid", suggestedKey: "sendgrid", region: "us", secretLabel: "SendGrid API Key",
    guidance: "Create a restricted API Key with Mail Send permission in SendGrid › Settings › API Keys.",
  },
  {
    id: "ses", name: "Amazon SES", subtitle: "API · Uses host IAM / AWS credentials",
    transport: "ses", suggestedKey: "ses", region: "us-east-1",
    guidance: "Pressprout workers authenticate to Amazon SES using the host's AWS SDK credentials or IAM role — no secret file is required.",
  },
  {
    id: "custom", name: "Custom SMTP relay", subtitle: "Any SMTP server with STARTTLS or Implicit TLS",
    transport: "smtp", suggestedKey: "primary", address: "", mode: "starttls",
    usernameHint: "smtp-user", secretLabel: "SMTP Password",
    guidance: "Enter your relay's host:port (usually 587 for STARTTLS or 465 for Implicit TLS).",
  },
];

export function secretKeyForConnection(connectionKey: string, transport: Transport): string {
  const clean = (connectionKey || "primary").toLowerCase().replace(/[^a-z0-9_-]/g, "").slice(0, 32);
  const base = /^[a-z]/.test(clean) ? clean : `mail-${clean || "primary"}`;
  return `${base}-${transport === "smtp" ? "password" : "token"}`;
}

/** Write-only secret editor that saves a credential into the server's --mail-secrets-dir
 *  (0600 file, never stored in SQL, never read back) and populates the path field automatically. */
export function ManagedSecretField({
  control,
  connectionKey,
  transport,
  pathValue,
  placeholder,
  managedSecrets,
  secretsDir,
  secretKeys,
  onPathChange,
  onSecretSaved,
}: {
  /** The form row's id and description for the main input, so the row's label names it. */
  control: Parameters<FormTableRowProps["children"]>[0];
  connectionKey: string;
  transport: Transport;
  pathValue: string;
  placeholder: string;
  managedSecrets?: boolean;
  secretsDir?: string;
  secretKeys?: string[];
  onPathChange: (path: string) => void;
  onSecretSaved?: (meta: MailSecretMeta) => void;
}) {
  const t = useMessages(mailWizardMessages);
  const key = secretKeyForConnection(connectionKey, transport);
  const [secretInput, setSecretInput] = useState("");
  const [saving, setSaving] = useState(false);
  const [status, setStatus] = useState<{tone: "ok" | "bad"; text: string}>();
  const [manualPath, setManualPath] = useState(!managedSecrets);
  const existsOnDisk = Boolean(
    managedSecrets &&
    (secretKeys?.includes(key) || (secretsDir && pathValue === `${secretsDir.replace(/[\\/]+$/, "")}/${key}`) || (secretsDir && pathValue.endsWith(`\\${key}`))),
  );

  const writeSecret = async () => {
    if (!secretInput.trim() || saving) return;
    setSaving(true);
    setStatus(undefined);
    try {
      const meta = await saveMailSecret(key, secretInput);
      setSecretInput("");
      onPathChange(meta.path);
      setStatus({tone: "ok", text: t("Saved securely to {path} (0600).", {path: meta.path})});
      onSecretSaved?.(meta);
    } catch (error) {
      setStatus({tone: "bad", text: errorText(error)});
    } finally {
      setSaving(false);
    }
  };

  const removeSecret = async () => {
    if (saving) return;
    setSaving(true);
    setStatus(undefined);
    try {
      const meta = await deleteMailSecret(key);
      if (secretsDir && pathValue.includes(key)) onPathChange("");
      setStatus({tone: "ok", text: t("Deleted server secret file.")});
      onSecretSaved?.(meta);
    } catch (error) {
      setStatus({tone: "bad", text: errorText(error)});
    } finally {
      setSaving(false);
    }
  };

  if (!managedSecrets) {
    return <div className="ps-mail-secret-box">
      <input {...control} className="form-control" lang="en" spellCheck={false} autoComplete="off" placeholder={placeholder}
        value={pathValue} onChange={event => onPathChange(event.target.value)}/>
      <p className="ps-mail-note">{t("Start Pressprout with --mail-secrets-dir (or PRESSPROUT_MAIL_SECRETS_DIR) to save secrets directly from this screen into private 0600 files.")}</p>
    </div>;
  }

  return <div className="ps-mail-secret-box">
    <div className="ps-mail-secret-row">
      <input {...control} className="form-control" type="password" autoComplete="new-password"
        placeholder={existsOnDisk ? t("Paste to replace the stored value…") : t("Paste to save to a server file…")}
        value={secretInput} disabled={saving} onChange={event => setSecretInput(event.target.value)}/>
      <button type="button" className="rc-button" disabled={saving || !secretInput.trim()} onClick={() => void writeSecret()}>
        {saving ? t("Saving…") : existsOnDisk ? t("Replace file") : t("Save to file")}
      </button>
      {existsOnDisk && <button type="button" className="rc-button" disabled={saving} onClick={() => void removeSecret()}>{t("Delete file")}</button>}
    </div>
    <div className="ps-mail-secret-meta">
      {pathValue
        ? <><StatusPill tone="ok">{t("File path set")}</StatusPill> <code lang="en">{pathValue}</code></>
        : <StatusPill tone="neutral">{t("Not saved yet")}</StatusPill>}
      <button type="button" className="ps-mail-link" onClick={() => setManualPath(v => !v)}>
        {manualPath ? t("Hide raw path") : t("Edit file path manually")}
      </button>
    </div>
    {manualPath && <input aria-label={t("File path")} className="form-control" lang="en" spellCheck={false} autoComplete="off" placeholder={placeholder}
      value={pathValue} onChange={event => onPathChange(event.target.value)}/>}
    {status && <p className={status.tone === "ok" ? "ps-mail-note" : "ps-mail-problems"}>{status.text}</p>}
  </div>;
}

export function ConnectionTestBar({connection}: {connection: ConnectionDraft}) {
  const t = useMessages(mailWizardMessages);
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<MailProbeResult>();

  const runTest = async () => {
    setTesting(true);
    setResult(undefined);
    try {
      const res = await testMailConnection({
        transport: connection.transport,
        address: connection.address.trim(),
        mode: connection.mode,
        username: connection.username.trim(),
        password_file: connection.passwordFile.trim(),
        allow_local_plaintext: connection.allowLocalPlaintext,
        token_file: connection.tokenFile.trim(),
        region: connection.region.trim(),
        domain: connection.domain.trim(),
      });
      setResult(res);
    } catch (error) {
      setResult({ok: false, stage: "request", detail: errorText(error)});
    } finally {
      setTesting(false);
    }
  };

  return <div className="ps-mail-probe">
    <button type="button" className="rc-button" disabled={testing} onClick={() => void runTest()}>
      {testing ? t("Testing connection…") : t("Test connection")}
    </button>
    {result && <Notice tone={result.ok ? "success" : "error"} inline>
      <strong>{result.ok ? t("Connection verified") : t("Check failed ({stage})", {stage: result.stage})}</strong>: {result.detail}
    </Notice>}
  </div>;
}

export function MailSetupWizard({
  existingKeys,
  managedSecrets,
  secretsDir,
  secretKeys,
  onApply,
  onCancel,
  onSecretSaved,
}: {
  existingKeys: string[];
  managedSecrets?: boolean;
  secretsDir?: string;
  secretKeys?: string[];
  onApply: (connection: ConnectionDraft) => void;
  onCancel: () => void;
  onSecretSaved?: (meta: MailSecretMeta) => void;
}) {
  const t = useMessages(mailWizardMessages);
  const [preset, setPreset] = useState<MailProviderPreset>();
  const [draft, setDraft] = useState<ConnectionDraft>(() => emptyConnection("primary"));

  const pickPreset = (chosen: MailProviderPreset) => {
    let key = chosen.suggestedKey;
    if (existingKeys.includes(key)) {
      let n = 2;
      while (existingKeys.includes(`${key}-${n}`)) n++;
      key = `${key}-${n}`;
    }
    setPreset(chosen);
    setDraft({
      ...emptyConnection(key),
      transport: chosen.transport,
      address: chosen.address ?? "",
      mode: chosen.mode ?? "starttls",
      region: chosen.region ?? "",
    });
  };

  const set = (change: Partial<ConnectionDraft>) => setDraft(prev => ({...prev, ...change}));
  const providerName = (item: MailProviderPreset) => item.id === "custom" ? t("Custom SMTP relay") : item.name;

  if (!preset) {
    return <div className="ps-mail-wizard">
      <div className="ps-mail-wizard-head">
        <div>
          <h3>{t("Guided mail provider setup")}</h3>
          <p className="ps-mail-note">{t("Choose your mail provider to pre-fill host, port, and TLS settings. Credentials are stored only in private files on the server, never in the database.")}</p>
        </div>
        <button type="button" className="rc-button" onClick={onCancel}>{t("Close wizard")}</button>
      </div>
      <div className="ps-mail-provider-grid">
        {mailProviderPresets.map(item => <button key={item.id} type="button" className="ps-mail-provider-card" onClick={() => pickPreset(item)}>
          <strong>{providerName(item)}</strong>
          <span>{item.subtitle ? t(item.subtitle) : `SMTP · ${item.address} (STARTTLS)`}</span>
        </button>)}
      </div>
    </div>;
  }

  const secretLabel = preset.secretLabel && t(preset.secretLabel);
  return <div className="ps-mail-wizard">
    <div className="ps-mail-wizard-head">
      <div>
        <h3>{t("Configure {provider}", {provider: providerName(preset)})}</h3>
        <p className="ps-mail-note">{t(preset.guidance)}</p>
      </div>
      <div className="ps-mail-actions">
        <button type="button" className="rc-button" onClick={() => setPreset(undefined)}>{t("Change provider")}</button>
        <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
      </div>
    </div>
    <FormTable className="ps-mail-form">
      <FormTableRow label={t("Connection name")} description={t("Used in delivery logs (lowercase letters, digits, hyphens).")}>
        {control => <input {...control} className="form-control" lang="en" spellCheck={false} maxLength={32} value={draft.key} onChange={e => set({key: e.target.value})}/>}
      </FormTableRow>
      {draft.transport === "smtp" && <>
        <FormTableRow label={t("SMTP host and port")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} placeholder="smtp.example.org:587" value={draft.address} onChange={e => set({address: e.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("TLS security")}>
          {control => <select {...control} className="form-select" value={draft.mode} onChange={e => set({mode: e.target.value as SMTPMode})}>
            <option value="starttls">{t("STARTTLS (port 587 — recommended)")}</option>
            <option value="implicit">{t("Implicit TLS (port 465)")}</option>
            <option value="plain">{t("Plaintext (local loopback only)")}</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={t("SMTP username")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} placeholder={preset.usernameHint || "username"} value={draft.username} onChange={e => set({username: e.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={secretLabel}>
          {control => <ManagedSecretField control={control} connectionKey={draft.key} transport="smtp"
            pathValue={draft.passwordFile} placeholder="/run/secrets/smtp-password"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={passwordFile => set({passwordFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </>}
      {draft.transport === "postmark" && <>
        <FormTableRow label={secretLabel}>
          {control => <ManagedSecretField control={control} connectionKey={draft.key} transport="postmark"
            pathValue={draft.tokenFile} placeholder="/run/secrets/postmark-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
        <FormTableRow label={t("Postmark server ID")} description={t("Optional; required for bounce/delivery webhook reporting.")}>
          {control => <input {...control} className="form-control" lang="en" inputMode="numeric" value={draft.eventServerID} onChange={e => set({eventServerID: e.target.value})}/>}
        </FormTableRow>
      </>}
      {draft.transport === "mailgun" && <>
        <FormTableRow label={t("Mailgun region")}>
          {control => <select {...control} className="form-select" value={draft.region} onChange={e => set({region: e.target.value})}>
            <option value="us">US</option><option value="eu">EU</option><option value="au">AU</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Sending domain")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} placeholder="mg.example.org" value={draft.domain} onChange={e => set({domain: e.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={secretLabel}>
          {control => <ManagedSecretField control={control} connectionKey={draft.key} transport="mailgun"
            pathValue={draft.tokenFile} placeholder="/run/secrets/mailgun-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </>}
      {draft.transport === "sendgrid" && <>
        <FormTableRow label={t("SendGrid region")}>
          {control => <select {...control} className="form-select" value={draft.region} onChange={e => set({region: e.target.value})}>
            <option value="us">US</option><option value="eu">EU</option>
          </select>}
        </FormTableRow>
        <FormTableRow label={secretLabel}>
          {control => <ManagedSecretField control={control} connectionKey={draft.key} transport="sendgrid"
            pathValue={draft.tokenFile} placeholder="/run/secrets/sendgrid-token"
            managedSecrets={managedSecrets} secretsDir={secretsDir} secretKeys={secretKeys}
            onPathChange={tokenFile => set({tokenFile})} onSecretSaved={onSecretSaved}/>}
        </FormTableRow>
      </>}
      {draft.transport === "ses" && <>
        <FormTableRow label={t("AWS region")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} placeholder="us-east-1" value={draft.region} onChange={e => set({region: e.target.value})}/>}
        </FormTableRow>
        <FormTableRow label={t("Configuration set")} description={t("Optional.")}>
          {control => <input {...control} className="form-control" lang="en" spellCheck={false} value={draft.configurationSet} onChange={e => set({configurationSet: e.target.value})}/>}
        </FormTableRow>
      </>}
      <FormTableRow label={t("From address override")} description={t("Optional. Leave empty to use the site notification sender.")}>
        {control => <input {...control} className="form-control" type="email" lang="en" placeholder="notifications@example.org" value={draft.fromAddress} onChange={e => set({fromAddress: e.target.value})}/>}
      </FormTableRow>
    </FormTable>
    <ConnectionTestBar connection={draft}/>
    <FormActions>
      <button type="button" className="ps-primary btn btn-primary" disabled={!draft.key.trim()} onClick={() => onApply({...draft, key: draft.key.trim()})}>
        {t("Add connection to routes")}
      </button>
      <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
    </FormActions>
  </div>;
}
