import { api, origin, read } from "./api";

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const formKey = /^[a-z][a-z0-9-]{0,62}$/;
const encoder = new TextEncoder();
export const formMedia = "application/vnd.pressprout.form+json";
export const discussionMedia = "application/vnd.pressprout.discussion+json";
export type Values = Record<string, string | string[]>;
export type PublicControl = {
  id: string; label: string; kind: string; required: boolean; conditional: boolean;
  multiple: boolean; max_bytes: number; max_length?: number;
  options: { value: string; label: string }[];
};
export type PublicForm = {
  key: string; title: string; locale: string; version: string;
  hosted_url: string; submit_url: string; fields: PublicControl[];
};
export type DiscussionItem = {
  id: string; url: string; author_name: string; body: string; kind: string;
  created_at: string; parent_id?: string; parent_author?: string;
};
export type PublicDiscussion = {
  content_id: string; title: string; locale: string; canonical_url: string;
  hosted_url: string; feed_url: string; open: boolean;
  items: DiscussionItem[]; next_cursor?: string;
};
declare global { interface Window { PRESSPROUT_PUBLIC_FORM_KEY?: string } }

function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid visitor response");
  return value as Record<string, unknown>;
}
function string(value: unknown): string {
  if (typeof value !== "string") throw new Error("Invalid visitor response");
  return value;
}
function boolean(value: unknown): boolean {
  if (typeof value !== "boolean") throw new Error("Invalid visitor response");
  return value;
}
export function validID(value: string): boolean {
  return uuid.test(value) && value !== "00000000-0000-0000-0000-000000000000";
}
export function commandURL(base: string, kind: "form" | "discussion", identity: string, candidate?: string): string {
  if (kind === "form" ? !formKey.test(identity) : !validID(identity)) throw new Error("Invalid visitor target");
  const expected = new URL(`/_pressprout/${kind === "form" ? "forms" : "discussion"}/${identity}`, origin(base));
  const value = new URL(candidate ?? expected.href);
  if (value.href !== expected.href || value.username || value.password || value.search || value.hash) throw new Error("Invalid visitor target");
  return value.href;
}

export function parseForm(value: unknown, base: string, key: string): PublicForm {
  const data = object(value);
  const version = string(data.version);
  if (data.key !== key || !/^[1-9][0-9]{0,18}$/.test(version) || BigInt(version) > 9223372036854775807n || !Array.isArray(data.fields) || data.fields.length < 1 || data.fields.length > 32) throw new Error("Invalid form definition");
  const ids = new Set<string>();
  const fields = data.fields.map((raw): PublicControl => {
    const field = object(raw), id = string(field.id), kind = string(field.kind);
    if (!validID(id) || ids.has(id) || !["text", "integer", "decimal", "date", "boolean", "json", "color"].includes(kind) || field.max_bytes !== 16384 || !Array.isArray(field.options) || field.options.length > 1024) throw new Error("Invalid form control");
    ids.add(id);
    const choices = new Set<string>();
    const options = field.options.map((raw) => {
      const option = object(raw), value = string(option.value), label = string(option.label);
      if (choices.has(value)) throw new Error("Duplicate form option");
      choices.add(value); return { value, label };
    });
    const multiple = boolean(field.multiple);
    if (multiple && !options.length || kind === "json" && !multiple) throw new Error("Invalid choice control");
    const control: PublicControl = { id, label: string(field.label), kind,
      required: boolean(field.required), conditional: boolean(field.conditional),
      multiple, max_bytes: 16384, options };
    if (field.max_length !== undefined) {
      if (!Number.isSafeInteger(field.max_length) || (field.max_length as number) < 1 || (field.max_length as number) > 2 * 1024 * 1024) throw new Error("Invalid character limit");
      control.max_length = field.max_length as number;
    }
    return control;
  });
  return { key, title: string(data.title), locale: string(data.locale), version, fields,
    hosted_url: commandURL(base, "form", key, string(data.hosted_url)),
    submit_url: commandURL(base, "form", key, string(data.submit_url)) };
}
export async function loadForm(base: string, key: string, signal: AbortSignal): Promise<PublicForm> {
  commandURL(base, "form", key);
  return parseForm(await read<unknown>(base, api("forms", { key }), signal, {}), base, key);
}
export function parseDiscussion(value: unknown, base: string, id: string): PublicDiscussion {
  const data = object(value);
  if (data.content_id !== id || !validID(id) || !Array.isArray(data.items) || data.items.length > 100) throw new Error("Invalid discussion page");
  const native = commandURL(base, "discussion", id, string(data.hosted_url));
  const canonical = new URL(string(data.canonical_url));
  if (canonical.origin !== origin(base) || canonical.username || canonical.password || canonical.search || canonical.hash) throw new Error("Invalid discussion article");
  const feed = string(data.feed_url);
  if (feed !== native + "/feed.rss") throw new Error("Invalid discussion feed");
  const items = data.items.map((raw): DiscussionItem => {
    const item = object(raw), commentID = string(item.id), kind = string(item.kind), created = string(item.created_at);
    if (!validID(commentID) || !["comment", "pingback", "trackback"].includes(kind) || !Number.isFinite(Date.parse(created)) || item.url !== native + "/comments/" + commentID) throw new Error("Invalid public comment");
    const result: DiscussionItem = { id: commentID, url: item.url as string, kind,
      author_name: string(item.author_name), body: string(item.body), created_at: created };
    if (item.parent_id !== undefined) {
      const parent = string(item.parent_id); if (!validID(parent)) throw new Error("Invalid public parent");
      result.parent_id = parent; if (item.parent_author !== undefined) result.parent_author = string(item.parent_author);
    }
    return result;
  });
  const result: PublicDiscussion = { content_id: id, title: string(data.title), locale: string(data.locale),
    canonical_url: canonical.href, hosted_url: native, feed_url: feed, open: boolean(data.open), items };
  if (data.next_cursor !== undefined) {
    const cursor = string(data.next_cursor); if (!cursor || cursor.length > 1024) throw new Error("Invalid discussion continuation");
    result.next_cursor = cursor;
  }
  return result;
}
export async function loadDiscussion(base: string, id: string, signal: AbortSignal, after = ""): Promise<PublicDiscussion> {
  commandURL(base, "discussion", id);
  const query: Record<string, string> = { content_id: id, limit: "5" };
  if (after) query.after = after;
  return parseDiscussion(await read<unknown>(base, api("discussion", query), signal, {}), base, id);
}

export class VisitorValidationError extends Error {}
export function utf8Bytes(value: string): number { return encoder.encode(value).byteLength }
export function characterCount(value: string): number { return [...value].length }
function wellFormed(value: string): boolean { return new TextDecoder().decode(encoder.encode(value)) === value }
function nativeChoiceJSON(values: string[]): string {
  return JSON.stringify(values).replace(/[<>&\u2028\u2029]/g, (value) => `\\u${value.charCodeAt(0).toString(16).padStart(4, "0")}`);
}
export type PreparedVisitorCommand = Readonly<{ kind: "form" | "discussion"; url: string; id: string; body: string }>;
export function prepareForm(base: string, form: PublicForm, id: string, values: Values): PreparedVisitorCommand {
  if (!validID(id)) throw new VisitorValidationError("Start a new response.");
  const body = new URLSearchParams({ version: form.version, submission_id: id });
  for (const field of form.fields) {
    const value = values[field.id];
    const emptyOption = field.options.some((option) => option.value === "");
    const absent = value === undefined || Array.isArray(value) && value.length === 0 || value === "" && !emptyOption;
    if (field.required && absent) throw new VisitorValidationError(`Complete ${field.label}.`);
    if (value === undefined) continue;
    const tokens = Array.isArray(value) ? value : [value];
    if (Array.isArray(value) !== field.multiple || tokens.some((token) => !wellFormed(token) || utf8Bytes(token) > field.max_bytes || field.max_length !== undefined && characterCount(token) > field.max_length)) throw new VisitorValidationError(`Check the length of ${field.label}.`);
    if (field.options.length && (new Set(tokens).size !== tokens.length || tokens.some((token) => !field.options.some((option) => option.value === token)))) throw new VisitorValidationError(`Choose an available answer for ${field.label}.`);
    if (field.multiple) {
      if (utf8Bytes(nativeChoiceJSON(tokens)) > field.max_bytes) throw new VisitorValidationError(`Choose fewer answers for ${field.label}.`);
      for (const token of tokens) body.append(field.id + "[]", token);
    } else {
      const scalar = value as string;
      if (!absent && field.kind === "integer" && ((!/^-?[0-9]+$/.test(scalar) || scalar.length > 20) || BigInt(scalar) < -9223372036854775808n || BigInt(scalar) > 9223372036854775807n)) throw new VisitorValidationError(`Enter a whole number for ${field.label}.`);
      if (!absent && field.kind === "decimal" && !/^-?(0|[1-9][0-9]{0,25})(\.[0-9]{1,12})?$/.test(scalar)) throw new VisitorValidationError(`Enter a decimal number for ${field.label}.`);
      if (!absent && field.kind === "color" && !/^#[0-9a-fA-F]{6}$/.test(scalar)) throw new VisitorValidationError(`Enter a six-digit color for ${field.label}.`);
      body.append(field.id, scalar);
    }
  }
  const encoded = body.toString();
  if (utf8Bytes(encoded) > 1585152) throw new VisitorValidationError("This response is too large. Choose fewer answers.");
  return Object.freeze({ kind: "form", url: commandURL(base, "form", form.key, form.submit_url), id, body: encoded });
}
export function prepareDiscussion(base: string, thread: PublicDiscussion, id: string, values: Values): PreparedVisitorCommand {
  if (!validID(id) || !thread.open) throw new VisitorValidationError("This discussion is closed.");
  const author = typeof values.author_name === "string" ? values.author_name : "";
  const text = typeof values.body === "string" ? values.body : "";
  const parent = typeof values.parent_id === "string" ? values.parent_id : "";
  if (parent && !validID(parent)) throw new VisitorValidationError("Choose an approved reply target.");
  if (!wellFormed(author) || !author.trim() || utf8Bytes(author.trim()) > 160 || /[\u0000-\u001f\u007f-\u009f]/.test(author.trim())) throw new VisitorValidationError("Enter a display name of at most 160 UTF-8 bytes.");
  const normalized = text.replace(/\r\n?/g, "\n").trim();
  if (!wellFormed(text) || !normalized || utf8Bytes(normalized) > 8000 || /[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/.test(normalized)) throw new VisitorValidationError("Enter a comment of at most 8,000 UTF-8 bytes.");
  const body = new URLSearchParams({ request_id: id, parent_id: parent, author_name: author, body: text }).toString();
  if (utf8Bytes(body) > 24736) throw new VisitorValidationError("This comment is too large to send.");
  return Object.freeze({ kind: "discussion", url: commandURL(base, "discussion", thread.content_id, thread.hosted_url), id, body });
}

export type VisitorResult =
  | { kind: "received"; receipt: string }
  | { kind: "invalid" | "blocked" | "restart" | "unavailable"; status: number }
  | { kind: "limited"; retryAt: number }
  | { kind: "uncertain" };
export type VisitorState = VisitorResult | { kind: "editing" | "sending" };
export async function sendVisitor(command: PreparedVisitorCommand, signal: AbortSignal): Promise<VisitorResult> {
  try {
    const response = await fetch(command.url, { method: "POST", credentials: "omit", redirect: "error", cache: "no-store",
      signal: AbortSignal.any([signal, AbortSignal.timeout(15000)]), body: command.body,
      headers: { Accept: command.kind === "form" ? formMedia : discussionMedia, "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8" } });
    if (response.status === 200) {
      if (response.headers.get("Content-Type") !== (command.kind === "form" ? formMedia : discussionMedia)) { await response.body?.cancel(); return { kind: "uncertain" } }
      const reader = response.body?.getReader(); if (!reader) return { kind: "uncertain" };
      const chunks: Uint8Array[] = []; let size = 0;
      for (;;) { const { done, value } = await reader.read(); if (done) break; size += value.byteLength; if (size > 1024) { await reader.cancel(); return { kind: "uncertain" } } chunks.push(value) }
      const bytes = new Uint8Array(size); let offset = 0; for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength }
      const result = object(JSON.parse(new TextDecoder().decode(bytes)));
      if (command.kind === "form" ? result.receipt !== command.id || Object.keys(result).length !== 1 : result.accepted !== true || result.request_id !== command.id || Object.keys(result).length !== 2) return { kind: "uncertain" };
      return { kind: "received", receipt: command.id };
    }
    await response.body?.cancel();
    if (response.status === 429) {
      const seconds = response.headers.get("Retry-After") || "60";
      return { kind: "limited", retryAt: Date.now() + (/^[1-9][0-9]{0,2}$/.test(seconds) ? Math.min(Number(seconds), 600) : 60) * 1000 };
    }
    if ([400, 413, 415, 422].includes(response.status)) return { kind: "invalid", status: response.status };
    if (response.status === 403 || response.status === 405) return { kind: "blocked", status: response.status };
    if (response.status === 409) return { kind: "restart", status: 409 };
    if (response.status === 404) return { kind: "unavailable", status: 404 };
    return { kind: "uncertain" };
  } catch { return { kind: "uncertain" } }
}

// A draft lives only in this reader's memory. Interruption never discards the
// immutable command; an explicit retry is the only way to resend it.
export class VisitorDraft {
  id = crypto.randomUUID();
  values: Values = {};
  state: VisitorState = { kind: "editing" };
  prepared: PreparedVisitorCommand | undefined;
  busy = false;
  private attempt = 0;
  get editable(): boolean { return !this.busy && ["editing", "invalid", "limited"].includes(this.state.kind) }
  change(field: string, value: string | string[] | undefined): void { if (this.editable) { this.values = { ...this.values }; if (value === undefined) delete this.values[field]; else this.values[field] = Array.isArray(value) ? [...value] : value } }
  async deliver(build: () => PreparedVisitorCommand, signal: AbortSignal): Promise<void> {
    if (this.busy || !this.editable && this.state.kind !== "uncertain") return;
    if (this.state.kind === "limited" && this.state.retryAt > Date.now()) return;
    const command = this.state.kind === "uncertain" && this.prepared ? this.prepared : build();
    this.prepared = command; this.busy = true; this.state = { kind: "sending" };
    const attempt = ++this.attempt;
    const result = await sendVisitor(command, signal);
    if (attempt !== this.attempt) return;
    this.busy = false; this.state = result;
    if (["invalid", "limited", "blocked"].includes(result.kind)) this.prepared = undefined;
  }
  interrupt(): void { if (this.busy) { this.attempt++; this.busy = false; this.state = { kind: "uncertain" } } }
  restart(): void { if (!this.busy) { this.attempt++; this.id = crypto.randomUUID(); this.values = {}; this.prepared = undefined; this.state = { kind: "editing" } } }
}
