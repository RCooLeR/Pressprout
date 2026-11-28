// Requests and shapes of the SEO section: the site's SEO defaults (GET/PUT /api/v1/site/seo, the
// same versioned settings as `pressprout seo show|set`) and the dashboard counts
// (GET /api/v1/seo/overview). Validation mirrors content.SiteSEO.Validate on the server.
import {api, APIError} from "../../api";
import type {JSONInteger, MediaVersion} from "../../api";

export interface TypeSEO {title_pattern?: string; description?: string}
export interface SiteSEO {
  title_pattern?: string; description?: string;
  social_title?: string; social_description?: string;
  organization_name?: string; organization_url?: string;
  x_username?: string; social_image?: string; organization_logo?: string;
  organization_same_as?: string[];
  types?: Record<string, TypeSEO>;
}
export interface SiteSEOReceipt {version: JSONInteger; settings: SiteSEO}

export interface SEOOverview {
  drafts: number; uneditable: number; missing_title: number; missing_description: number; missing_focus: number;
  noindex: number; never_published: number; pending_changes: number; complete: boolean;
  quality: Record<string, number> | null;
}

export const siteSEOPath = "/site/seo";

export function siteSEORequest(method: "GET" | "PUT", body: unknown, version: {toString(): string} | undefined, signal: AbortSignal) {
  return api<SiteSEOReceipt>(siteSEOPath, method, body, version === undefined ? undefined : String(version), signal);
}

export const loadOverview = (signal: AbortSignal) => api<SEOOverview>("/seo/overview", "GET", undefined, undefined, signal);

/** Name and public-rendition state of the chosen images, for operators who can see every version. */
export async function loadImageSummaries(ids: string[], signal: AbortSignal): Promise<Map<string, MediaVersion>> {
  if (!ids.length) return new Map();
  const page = await api<{items: MediaVersion[]}>(`/media/selections/summaries?ids=${ids.map(encodeURIComponent).join(",")}`,
    "GET", undefined, undefined, signal);
  return new Map(page.items.map(item => [item.version_id, item]));
}

export const isVersionConflict = (error: unknown) => error instanceof APIError && (error.status === 409 || error.status === 412);
export const problemType = (error: unknown) => {
  if (!(error instanceof APIError) || typeof error.payload !== "object" || error.payload === null) return "";
  const type = (error.payload as {type?: unknown}).type;
  return typeof type === "string" ? type.replace("urn:pressprout:problem:", "") : "";
};

/** The form's editable copy: every text member as a string, profiles one per line, types by key. */
export interface SEODraft {
  title_pattern: string; description: string; social_title: string; social_description: string;
  organization_name: string; organization_url: string; x_username: string;
  social_image: string; organization_logo: string; same_as: string;
  types: Record<string, {title_pattern: string; description: string}>;
}

export function toDraft(saved: SiteSEOReceipt): SEODraft {
  const s = saved.settings;
  const types: SEODraft["types"] = {};
  for (const [key, entry] of Object.entries(s.types ?? {})) types[key] = {title_pattern: entry.title_pattern ?? "", description: entry.description ?? ""};
  return {
    title_pattern: s.title_pattern ?? "", description: s.description ?? "", social_title: s.social_title ?? "",
    social_description: s.social_description ?? "", organization_name: s.organization_name ?? "",
    organization_url: s.organization_url ?? "", x_username: s.x_username ?? "", social_image: s.social_image ?? "",
    organization_logo: s.organization_logo ?? "", same_as: (s.organization_same_as ?? []).join("\n"), types,
  };
}

const profiles = (value: string) => value.split("\n").map(line => line.trim()).filter(Boolean);

/** The complete settings object a PUT replaces the saved one with; empty members are left out. */
export function toSettings(draft: SEODraft): SiteSEO {
  const settings: SiteSEO = {};
  const text = (key: Exclude<keyof SiteSEO, "organization_same_as" | "types">, value: string) => {
    const trimmed = value.trim();
    if (trimmed) settings[key] = trimmed;
  };
  text("title_pattern", draft.title_pattern);
  text("description", draft.description);
  text("social_title", draft.social_title);
  text("social_description", draft.social_description);
  text("organization_name", draft.organization_name);
  text("organization_url", draft.organization_url);
  text("x_username", draft.x_username.replace(/^@/, ""));
  text("social_image", draft.social_image);
  text("organization_logo", draft.organization_logo);
  const sameAs = profiles(draft.same_as);
  if (sameAs.length) settings.organization_same_as = sameAs;
  const types: Record<string, TypeSEO> = {};
  for (const [key, entry] of Object.entries(draft.types)) {
    const pattern = entry.title_pattern.trim(), description = entry.description.trim();
    if (!pattern && !description) continue;
    types[key] = {...(pattern ? {title_pattern: pattern} : {}), ...(description ? {description} : {})};
  }
  if (Object.keys(types).length) settings.types = types;
  return settings;
}

const stableJSON = (value: unknown): string => {
  if (Array.isArray(value)) return `[${value.map(stableJSON).join(",")}]`;
  if (value && typeof value === "object") {
    const record = value as Record<string, unknown>;
    return `{${Object.keys(record).sort().map(key => `${JSON.stringify(key)}:${stableJSON(record[key])}`).join(",")}}`;
  }
  return JSON.stringify(value);
};
/** Equal for drafts that save the same settings, whatever the key order or blank entries. */
export const fingerprint = (draft: SEODraft) => stableJSON(toSettings(draft));

const encoder = new TextEncoder();
export const byteLength = (value: string) => encoder.encode(value.trim()).length;
const controls = /[\p{Cc}]/u;

export const limits = {title: 256, description: 512, name: 256, url: 2048} as const;

/** The problem with a text value, as a message key, or undefined when it is valid. */
export function textIssue(value: string, limit: number): "Use at most {limit} bytes." | "Remove line breaks and control characters." | undefined {
  if (controls.test(value.trim())) return "Remove line breaks and control characters.";
  if (byteLength(value) > limit) return "Use at most {limit} bytes.";
  return undefined;
}

export function patternIssue(value: string): "Use {title} exactly once and no other braces." | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const parts = trimmed.split("{title}");
  return parts.length === 2 && !/[{}]/.test(parts.join("")) ? undefined : "Use {title} exactly once and no other braces.";
}

const hostLabel = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/;
/** An HTTPS address without credentials, query or fragment, as the server accepts it. */
export function httpsAddress(value: string): boolean {
  if (/[\\?#\s]/.test(value)) return false;
  let address: URL;
  try { address = new URL(value); } catch { return false; }
  if (address.protocol !== "https:" || !address.hostname || address.username || address.password) return false;
  if (address.hostname.startsWith("[")) return true;
  const name = address.hostname.replace(/\.$/, "");
  return name.length <= 253 && name.split(".").every(label => hostLabel.test(label));
}

export const xUsernameValid = (value: string) => value.trim() === "" || /^@?[A-Za-z0-9_]{1,15}$/.test(value.trim());

export interface DraftIssues {
  title_pattern?: string; description?: string; social_title?: string; social_description?: string;
  organization?: string; organization_url?: string; x_username?: string; same_as?: string; social_image?: string; organization_logo?: string;
  types: Record<string, {title_pattern?: string; description?: string}>;
}

/** Message keys for every invalid member; empty when the draft can be saved. */
export function draftIssues(draft: SEODraft): DraftIssues {
  const issues: DraftIssues = {types: {}};
  const set = <K extends Exclude<keyof DraftIssues, "types">>(key: K, issue: string | undefined) => { if (issue) issues[key] = issue; };
  set("title_pattern", textIssue(draft.title_pattern, limits.title) ?? patternIssue(draft.title_pattern));
  set("description", textIssue(draft.description, limits.description));
  set("social_title", textIssue(draft.social_title, limits.title));
  set("social_description", textIssue(draft.social_description, limits.description));
  const name = draft.organization_name.trim(), url = draft.organization_url.trim();
  set("organization", textIssue(draft.organization_name, limits.name));
  if (name || url) {
    if (!name) set("organization", "Enter the organization's name with its address.");
    if (!httpsAddress(url) || byteLength(url) > limits.url) set("organization_url", "Enter an https:// address without a query or fragment.");
  }
  if (!xUsernameValid(draft.x_username)) set("x_username", "Use 1 to 15 letters, digits or underscores.");
  const sameAs = profiles(draft.same_as);
  if (sameAs.length > 10) set("same_as", "List at most 10 profiles.");
  else if (sameAs.some((profile, index) => !httpsAddress(profile) || sameAs.indexOf(profile) !== index)) {
    set("same_as", "List distinct https:// addresses, one per line.");
  } else if (sameAs.length && !url) set("same_as", "Profiles and a logo need the organization's address.");
  if (draft.organization_logo && !url) set("organization_logo", "Profiles and a logo need the organization's address.");
  for (const [key, entry] of Object.entries(draft.types)) {
    const pattern = textIssue(entry.title_pattern, limits.title) ?? patternIssue(entry.title_pattern);
    const description = textIssue(entry.description, limits.description);
    if (pattern || description) issues.types[key] = {...(pattern ? {title_pattern: pattern} : {}), ...(description ? {description} : {})};
  }
  return issues;
}

export const hasIssues = (issues: DraftIssues) => Object.keys(issues).some(key => key !== "types") || Object.keys(issues.types).length > 0;

/** The search title a pattern gives an example article title. */
export const applyPattern = (pattern: string, title: string) => pattern.trim() ? pattern.trim().replace("{title}", title) : title;
