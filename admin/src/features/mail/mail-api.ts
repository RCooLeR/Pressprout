import {api, APIError} from "../../api";
import {catalogResponses} from "../../desk/catalog-pages";

// The mail endpoints of the desk: the redacted log, templates per notification and locale, the
// transport health report and test messages to the signed-in operator's own address.

export const mailWorkerStaleAfter = 3 * 60_000;

export type MailState = "queued" | "leased" | "accepted" | "failed" | "unknown";
export type Resolution = "accepted" | "failed" | "resend";
export const mailStates: readonly MailState[] = ["queued", "leased", "accepted", "failed", "unknown"];

export interface MailStatus {
  mail_id: string; state: MailState; attempts: number; outcome_code?: string;
  created_at: string; available_at: string; retain_until: string;
}
/** Which notification queued a message; never its addresses or text. */
export interface MailNotice {action: string; template: string; locale: string;}
export interface MailLogItem extends MailStatus, MailNotice {}
export interface MailLogPage {items: MailLogItem[]; next?: string;}
export interface MailAttempt {
  number: number; started_at: string; finished_at?: string;
  outcome: MailState | "transient" | "started"; outcome_code?: string; connection_key?: string; provider?: "ses" | "postmark" | "mailgun" | "sendgrid"; receipt_available?: boolean;
}
export interface PostmarkEventFact {attempt: number; kind: "delivery" | "bounce" | "complaint"; occurred_at: string; bounce_type?: number;}
export interface MailDecision {decision_id?: string; resolution: Resolution; attempt: number; decided_at: string; actor_id?: string;}
export interface MailDetail extends MailStatus, MailNotice {
  history: MailAttempt[]; decisions?: MailDecision[]; postmark_events?: PostmarkEventFact[];
  /** Failed or unknown, and the retention window still holds the message: it can be queued again. */
  resendable?: boolean;
}

export interface MailLogFilter {state?: MailState | ""; action?: string; q?: string; after?: string;}

export function listMail(filter: MailLogFilter, signal?: AbortSignal) {
  const params = new URLSearchParams({limit: "50"});
  for (const [name, value] of Object.entries(filter)) if (value) params.set(name, value);
  return api<MailLogPage>(`/mail?${params}`, "GET", undefined, undefined, signal);
}
export const mailDetail = (id: string, signal?: AbortSignal) => api<MailDetail>(`/mail/${encodeURIComponent(id)}`, "GET", undefined, undefined, signal);
export const reconcileMail = (id: string, outcome: Resolution, expectedAttempt: number, acceptDuplicate: boolean) =>
  api<MailStatus>(`/mail/${encodeURIComponent(id)}/reconcile`, "POST", {outcome, expected_attempt: expectedAttempt, accept_duplicate: acceptDuplicate});
/** Queues a failed message again; the operator accepts a possible duplicate. */
export const resendMail = (id: string, expectedAttempt: number) =>
  api<MailStatus>(`/mail/${encodeURIComponent(id)}/resend`, "POST", {expected_attempt: expectedAttempt, accept_duplicate: true});
/** Messages to one address, found by its keyed digest. The address goes in the body, never the URL. */
export const searchMail = (recipient: string, filter: Omit<MailLogFilter, "q">, signal?: AbortSignal) =>
  api<MailLogPage>("/mail/search", "POST", {recipient, state: filter.state || undefined, action: filter.action || undefined,
    after: filter.after || undefined, limit: 50}, undefined, signal);

/** The site's notification settings (MailSettings in openapi.json). */
export interface MailSettings {
  version: number; notification_sender: string; desk_origin: string; locale: string;
  admin_email: string; current_desk_origin: string; updated_at?: string; updated_by?: string;
}
export const mailSettings = (signal?: AbortSignal) => api<MailSettings>("/mail/settings", "GET", undefined, undefined, signal);
export const saveMailSettings = (expectedVersion: number, sender: string, locale: string) =>
  api<MailSettings>("/mail/settings", "PUT", {expected_version: expectedVersion, notification_sender: sender, locale});

/** The site's routes document: version 0 without one. */
export interface MailRoutes {
  version: number; document?: RoutesDocument; updated_at?: string; updated_by?: string;
  managed_secrets?: boolean; secrets_dir?: string; secret_keys?: string[];
}
export interface MailSecretMeta {base_version?: number; routes_version?: number; key: string; path: string; exists: boolean; updated_at?: string;}
export interface MailProbeRequest {
  transport: string; address?: string; mode?: string; username?: string; password_file?: string;
  allow_local_plaintext?: boolean; token_file?: string; region?: string; domain?: string;
}
export interface MailProbeResult {ok: boolean; stage: string; detail: string;}
export interface RoutesConnection {
  transport?: "smtp" | "postmark" | "ses" | "mailgun" | "sendgrid"; address?: string; mode?: "starttls" | "implicit" | "plain"; username?: string; password_file?: string;
  allow_local_plaintext?: boolean; from_address?: string; match_return_path?: boolean; use_fallback?: boolean;
  token_file?: string; message_stream?: string; event_server_id?: number; region?: string; domain?: string; configuration_set?: string;
}
export interface RoutesDocument {
  version: 1; default: string; fallback?: string; connections: Record<string, RoutesConnection>; senders?: Record<string, string>;
}
export const mailRoutes = (signal?: AbortSignal) => api<MailRoutes>("/mail/routes", "GET", undefined, undefined, signal);
export const saveMailRoutes = (expectedVersion: number, document: RoutesDocument | null) =>
  api<MailRoutes | null>("/mail/routes", "PUT", {expected_version: expectedVersion, document});
export const reloadMailCredentials = (expectedVersion: number) =>
  api<MailRoutes>("/mail/routes/reload", "POST", {expected_version: expectedVersion});
export const saveMailSecret = (key: string, value: string) =>
  api<MailSecretMeta>(`/mail/secrets/${encodeURIComponent(key)}`, "PUT", {value});
export const deleteMailSecret = (key: string) =>
  api<MailSecretMeta>(`/mail/secrets/${encodeURIComponent(key)}`, "DELETE");
export const testMailConnection = (request: MailProbeRequest) =>
  api<MailProbeResult>("/mail/routes/test-connection", "POST", request);

export interface TemplateVariable {name: string; required?: boolean; body_only?: boolean; sample: string;}
export interface MailPattern {name: string; source: string;}
interface PatternLibrary {version: number; preferences: MailPattern[];}
const patternsPath = "/session/preferences/mail-patterns";
export const mailPatterns = (signal: AbortSignal) => api<PatternLibrary>(patternsPath, "GET", undefined, undefined, signal);
export const saveMailPatterns = (items: MailPattern[], version: number) => api<PatternLibrary>(patternsPath, "PUT", items, version);
export interface TemplateText {subject: string; body: string;}
export interface SavedTemplate extends TemplateText {notification: string; locale: string; version: number; updated_at: string; updated_by?: string;}
export type Audience = "recovery" | "pending-address" | "previous-address" | "account" | "site" | "form";
export interface NotificationSummary {key: string; variables: TemplateVariable[]; audience: Audience; optional?: boolean; built_in_locales: string[]; saved: SavedTemplate[];}
export interface TemplateCatalog {notifications: NotificationSummary[]; locales: string[];}
export type TemplateSource = "site" | "built-in" | "fallback";
export interface TemplateView extends TemplateText {
  notification: string; locale: string; variables: TemplateVariable[]; source: TemplateSource; version: number;
  updated_at?: string; updated_by?: string; default: TemplateText; default_locale: string;
}
export interface TemplateProblem {field: "subject" | "body"; code: string; variable?: string;}
export interface TemplatePreview {subject: string; text: string; html: string; problems: TemplateProblem[];}

const templatePath = (notification: string, locale: string) => `/mail/templates/${encodeURIComponent(notification)}/${encodeURIComponent(locale)}`;
export async function templateCatalog(signal?: AbortSignal): Promise<TemplateCatalog> {
  const notifications = new Map<string, NotificationSummary>();
  const locales = new Set<string>();
  for await (const page of catalogResponses<TemplateCatalog>("/mail/templates", signal)) {
    for (const locale of page.locales) locales.add(locale);
    for (const summary of page.notifications) {
      const prior = notifications.get(summary.key);
      if (prior) prior.saved.push(...summary.saved);
      else notifications.set(summary.key, {...summary, saved: [...summary.saved]});
    }
  }
  return {notifications: [...notifications.values()], locales: [...locales].sort()};
}
export const templateView = (notification: string, locale: string, signal?: AbortSignal) =>
  api<TemplateView>(templatePath(notification, locale), "GET", undefined, undefined, signal);
export const saveTemplate = (notification: string, locale: string, text: TemplateText, expectedVersion: number) =>
  api<TemplateView>(templatePath(notification, locale), "PUT", {...text, expected_version: expectedVersion});
export const resetTemplate = (notification: string, locale: string, expectedVersion: number) =>
  api<TemplateView>(`${templatePath(notification, locale)}?expected_version=${expectedVersion}`, "DELETE");
export const previewTemplate = (notification: string, locale: string, text: TemplateText, signal?: AbortSignal) =>
  api<TemplatePreview>(`${templatePath(notification, locale)}/preview`, "POST", text, undefined, signal);
export const sendTemplateTest = (notification: string, locale: string, text: TemplateText) =>
  api<MailStatus>(`${templatePath(notification, locale)}/test`, "POST", text);

export interface ConnectionHealth {key: string; outcomes: Record<string, number>; last_attempt_at: string; last_outcome: string; last_code?: string;}
export interface ConnectionReport {
  key?: string; transport: "direct" | "smtp" | "postmark" | "ses" | "mailgun" | "sendgrid" | "other"; address?: string; security: string; authentication: boolean; credential_source?: "deployment";
  from_address?: string; match_return_path?: boolean; message_stream?: string; fallback?: string;
}
export interface TransportReport {
  configuration: "routes" | "site" | "smtp" | "none"; default?: string; fallback?: string; sender_routes: number;
  generation?: number; attempted_generation?: number; problem?: string;
  builtin_fallback?: boolean; builtin_fallback_active?: boolean;
  connections: ConnectionReport[]; recovery_key: boolean; failure_alerts: boolean;
}
export interface WorkerReport {worker_id: string; started_at: string; reported_at: string; transport?: TransportReport;}
export interface MailHealth {
  checked_at: string; since: string; counts: Partial<Record<MailState, number>>; oldest_due_at?: string;
  connections: ConnectionHealth[]; workers: WorkerReport[]; test_sender: boolean; address_search?: boolean;
}
export const mailHealth = (signal?: AbortSignal) => api<MailHealth>("/mail/health", "GET", undefined, undefined, signal);
export const sendTransportTest = (locale: string) => api<MailStatus>("/mail/test", "POST", {locale});

/** The problem code of an API error, the part after urn:pressprout:problem:. */
export function problemCode(error: unknown): string {
  const type = error instanceof APIError ? (error.payload as {type?: unknown} | null)?.type : undefined;
  return typeof type === "string" ? type.replace(/^urn:pressprout:problem:/, "") : "";
}
/** The reasons a template text was refused (422 with a problems list). */
export function templateProblems(error: unknown): TemplateProblem[] {
  const problems = error instanceof APIError ? (error.payload as {problems?: unknown} | null)?.problems : undefined;
  return Array.isArray(problems) ? problems as TemplateProblem[] : [];
}
export const isStale = (error: unknown) => error instanceof APIError && error.status === 409 && (problemCode(error) === "conflict" || problemCode(error) === "stale");

/** How a queued message's template version reads: a built-in text, a site version or a test. */
export function templateSource(template: string): {kind: "built-in" | "site" | "test" | "other"; version?: number; notification?: string} {
  const site = /^(.+)\.site-v(\d+)$/.exec(template);
  if (site) return {kind: "site", notification: site[1], version: Number(site[2])};
  if (template === "mail.test") return {kind: "test"};
  const test = /^(.+)\.test$/.exec(template);
  if (test) return {kind: "test", notification: test[1]};
  if (template === "public-form.v1" || /^[a-z_.]+\.v\d+$/.test(template)) return {kind: "built-in"};
  return {kind: "other"};
}

/** Delivery states after which a message does not change without an operator. */
export const settledStates: readonly MailState[] = ["accepted", "failed", "unknown"];
