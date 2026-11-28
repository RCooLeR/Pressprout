import {api, APIError} from "../../api";

// The mail endpoints of the desk: the redacted log, templates per notification and locale, the
// transport health report and test messages to the signed-in operator's own address.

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
  outcome: MailState | "transient" | "started"; outcome_code?: string; connection_key?: string;
}
export interface MailDecision {decision_id?: string; resolution: Resolution; attempt: number; decided_at: string; actor_id?: string;}
export interface MailDetail extends MailStatus, MailNotice {history: MailAttempt[]; decisions?: MailDecision[];}

export interface MailLogFilter {state?: MailState | ""; action?: string; q?: string; after?: string;}

export function listMail(filter: MailLogFilter, signal?: AbortSignal) {
  const params = new URLSearchParams({limit: "50"});
  for (const [name, value] of Object.entries(filter)) if (value) params.set(name, value);
  return api<MailLogPage>(`/mail?${params}`, "GET", undefined, undefined, signal);
}
export const mailDetail = (id: string, signal?: AbortSignal) => api<MailDetail>(`/mail/${encodeURIComponent(id)}`, "GET", undefined, undefined, signal);
export const reconcileMail = (id: string, outcome: Resolution, expectedAttempt: number, acceptDuplicate: boolean) =>
  api<MailStatus>(`/mail/${encodeURIComponent(id)}/reconcile`, "POST", {outcome, expected_attempt: expectedAttempt, accept_duplicate: acceptDuplicate});

export interface TemplateVariable {name: string; required?: boolean; body_only?: boolean; sample: string;}
export interface TemplateText {subject: string; body: string;}
export interface SavedTemplate extends TemplateText {notification: string; locale: string; version: number; updated_at: string; updated_by?: string;}
export interface NotificationSummary {key: string; variables: TemplateVariable[]; built_in_locales: string[]; saved: SavedTemplate[];}
export interface TemplateCatalog {notifications: NotificationSummary[]; locales: string[];}
export type TemplateSource = "site" | "built-in" | "fallback";
export interface TemplateView extends TemplateText {
  notification: string; locale: string; variables: TemplateVariable[]; source: TemplateSource; version: number;
  updated_at?: string; updated_by?: string; default: TemplateText; default_locale: string;
}
export interface TemplateProblem {field: "subject" | "body"; code: string; variable?: string;}
export interface TemplatePreview {subject: string; text: string; html: string; problems: TemplateProblem[];}

const templatePath = (notification: string, locale: string) => `/mail/templates/${encodeURIComponent(notification)}/${encodeURIComponent(locale)}`;
export const templateCatalog = (signal?: AbortSignal) => api<TemplateCatalog>("/mail/templates", "GET", undefined, undefined, signal);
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
  key?: string; transport: "smtp" | "postmark" | "other"; address?: string; security: string; authentication: boolean;
  from_address?: string; match_return_path?: boolean; message_stream?: string; fallback?: string;
}
export interface TransportReport {
  configuration: "routes" | "smtp" | "none"; default?: string; fallback?: string; sender_routes: number;
  connections: ConnectionReport[]; recovery_key: boolean; failure_alerts: boolean;
}
export interface WorkerReport {worker_id: string; started_at: string; reported_at: string; transport?: TransportReport;}
export interface MailHealth {
  checked_at: string; since: string; counts: Partial<Record<MailState, number>>; oldest_due_at?: string;
  connections: ConnectionHealth[]; workers: WorkerReport[]; test_sender: boolean;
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
export const isStale = (error: unknown) => error instanceof APIError && error.status === 409 && problemCode(error) === "conflict";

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
