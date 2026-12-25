// Requests and shapes of the site settings the Settings screens edit. General and Reading share
// GET/PUT /api/v1/site/reading: a PUT that leaves out site_title, tagline, posts_page_id,
// posts_per_page or the feed fields keeps their saved values, so each screen sends only its own.
import {api, APIError} from "../../api";
import type {JSONInteger} from "../../api";
import type {VersionTag} from "./ui/use-versioned-form";

export type FeedMode = "links" | "excerpt" | "full";
export interface LocaleSettings {locale: string; address_code?: string; former_address_codes?: string[]; site_title?: string; tagline?: string; content_id?: string; posts_page_id?: string}
export interface ReadingReceipt {
  version: JSONInteger; default_locale: string; posts_per_page: number; feed_items?: number; feed_content?: FeedMode;
  locales: LocaleSettings[];
}
export interface DiscussionPolicy {version: JSONInteger; client_limit: number; site_limit: number}
/** Whether one editor at a time changes an article (exclusive editing), enforced by the server. */
export interface EditingSettings {version: JSONInteger; exclusive_editing: boolean}
/** The General settings: the site's time zone, date and time formats, week start and administration email. */
export interface GeneralReceipt {
  version: JSONInteger; time_zone: string; date_format: string; time_format: string; week_start: number; admin_email: string; pending_admin_email?: string;
}

export const readingPath = "/site/reading";
export const discussionPath = "/site/discussion";
export const editingPath = "/site/editing";
export const generalPath = "/site/general";

/** A request function for useVersionedForm over one settings path. */
export function settingsRequest<R>(path: string) {
  return (method: "GET" | "PUT", body: unknown, version: VersionTag | undefined, signal: AbortSignal) =>
    api<R>(path, method, body, version === undefined ? undefined : String(version), signal);
}

export const isVersionConflict = (error: unknown) => error instanceof APIError && (error.status === 409 || error.status === 412);

export const profileFields = [
  {key: "site_title", label: "Site title", limit: 120},
  {key: "tagline", label: "Tagline", limit: 280},
] as const;
export type ProfileField = typeof profileFields[number];

export const profileLengthValid = (value: string, limit: number) => Array.from(value).length <= limit;
export const profileTextValid = (value: string) => value === "" ||
  (/[^\p{White_Space}]/u.test(value) && !/[\p{Cc}\p{Cs}\u2028\u2029\ufffe\uffff]/u.test(value));
/** The value to send for a profile field: undefined keeps the saved one, "" clears it. */
export const profileChange = (value?: string, prior?: string) => (value ?? "") === (prior ?? "") ? undefined : value ?? "";
