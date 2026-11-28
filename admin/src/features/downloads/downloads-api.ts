import {api, APIError} from "../../api";
import type {JSONInteger} from "../../api";

// The Downloads endpoints. Every one requires a site-wide operator; the server checks again on
// each request. No response carries a grant token, a digest or a reader's account.

/** Integer fields stay exact: quotas and limits reach 9223372036854775807. */
export type Count = JSONInteger;

export type DownloadState = "active" | "expired" | "revoked";
export const downloadStates: readonly DownloadState[] = ["active", "expired", "revoked"];

export interface DownloadSummary {
  package_id: string;
  label: string;
  grant_quota: Count;
  download_limit?: Count;
  account_download_limit?: Count;
  grants_issued: Count;
  revoked: boolean;
  expires_at?: string;
  version_count: Count;
  transfers: Count;
  terms_required: boolean;
  password_protected: boolean;
  content_id?: string;
  created_at?: string;
}

export interface DownloadVersion {
  version_id: string;
  file_id: string;
  name: string;
  bytes: Count;
  detected_type: string;
  sha256: string;
  uploaded_at: string;
  grants_issued: Count;
  transfers: Count;
}

export interface DownloadDetail extends DownloadSummary {
  terms_version: Count;
  password_version: Count;
  versions: DownloadVersion[];
}

export interface DownloadCounts {all: Count; active: Count; expired: Count; revoked: Count}

export interface DownloadGrant {
  grant_id: string;
  version_id: string;
  file_name: string;
  issued_at?: string;
  expires_at: string;
  revoked: boolean;
  current: boolean;
  download_limit: Count;
  downloads_used: Count;
  account_bound: boolean;
  terms_accepted: Count;
}

export type DownloadEvent = "grant_issued" | "get" | "head" | "grant_revoked" | "package_revoked";
export const downloadEvents: readonly DownloadEvent[] = ["get", "head", "grant_issued", "grant_revoked", "package_revoked"];

export interface DownloadLogEntry {
  occurred_at: string;
  package_id: string;
  label: string;
  grant_id?: string;
  version_id?: string;
  file_name?: string;
  event: DownloadEvent;
  range_requested: boolean;
  status_code?: number;
  bytes_written?: Count;
}

export interface DownloadStatistics {
  package_id: string; from: string; until: string;
  grants_issued: Count; get_requests: Count; head_requests: Count; range_requests: Count; full_responses: Count;
  partial_responses: Count; not_modified: Count; failed_responses: Count; unfinished_requests: Count; bytes_written: Count;
}

export interface DownloadDay {day: string; transfers: Count; bytes: Count}
export interface DownloadDaily {package_id: string; from: string; until: string; days: DownloadDay[]}
export interface PasswordState {package_id: string; enabled: boolean; version: Count}

export interface Page<T> {items: T[]; next?: string}
export interface LogPage extends Page<DownloadLogEntry> {from: string; until: string}

export interface NewDownload {
  label: string;
  version_ids: string[];
  terms?: string;
  quota?: Count;
  download_limit?: Count;
  account_download_limit?: Count;
  expires_at?: string;
}

/** Problems that mean the reader may no longer manage downloads. */
export function accessLost(error: unknown) {
  return error instanceof APIError && (error.status === 401 || error.status === 403);
}

export function query(values: Readonly<Record<string, string | number | undefined>>) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) if (value !== undefined && value !== "") params.set(key, String(value));
  const text = params.toString();
  return text ? "?" + text : "";
}

const packages = "/downloads/packages";
const one = (id: string) => `${packages}/${encodeURIComponent(id)}`;

export const listDownloads = (filter: {status?: DownloadState | ""; s?: string; after?: string; limit: number}, signal?: AbortSignal) =>
  api<Page<DownloadSummary>>(packages + query({...filter, order: "newest"}), "GET", undefined, undefined, signal);
export const countDownloads = (signal?: AbortSignal) =>
  api<DownloadCounts>(packages + "/counts", "GET", undefined, undefined, signal);
export const readDownload = (id: string, signal?: AbortSignal) =>
  api<DownloadDetail>(one(id), "GET", undefined, undefined, signal);
export const createDownload = (input: NewDownload) =>
  api<{package_id: string}>(packages, "POST", input, undefined, AbortSignal.timeout(15_000));
export const addDownloadVersion = (id: string, versionID: string) =>
  api<DownloadDetail>(one(id) + "/files", "POST", {version_id: versionID}, undefined, AbortSignal.timeout(15_000));
export const revokeDownload = (id: string) =>
  api<null>(one(id) + "/revoke", "POST", undefined, undefined, AbortSignal.timeout(15_000));
export const listGrants = (id: string, before: string, limit: number, signal?: AbortSignal) =>
  api<Page<DownloadGrant>>(one(id) + "/grants" + query({before, limit}), "GET", undefined, undefined, signal);
export const revokeGrant = (grantID: string) =>
  api<null>(`/downloads/grants/${encodeURIComponent(grantID)}/revoke`, "POST", undefined, undefined, AbortSignal.timeout(15_000));
export const savePassword = (id: string, version: Count, change: {password: string} | {clear: true}) =>
  api<PasswordState>(one(id) + "/password", "PUT", change, version, AbortSignal.timeout(15_000));
export const readStatistics = (id: string, window: {from: string; until: string}, signal?: AbortSignal) =>
  api<DownloadStatistics>(one(id) + "/statistics" + query(window), "GET", undefined, undefined, signal);
export const readDaily = (id: string, window: {from: string; until: string}, signal?: AbortSignal) =>
  api<DownloadDaily>(one(id) + "/statistics/daily" + query(window), "GET", undefined, undefined, signal);

export interface LogFilter {package?: string; event?: DownloadEvent | ""; from: string; until: string}
export const readLog = (filter: LogFilter & {before?: string; limit: number}, signal?: AbortSignal) =>
  api<LogPage>("/downloads/log" + query({...filter}), "GET", undefined, undefined, signal);
/** The CSV export is a plain authenticated download, so it is a link rather than a fetch. */
export const logExportHref = (filter: LogFilter) => "/api/v1/downloads/log.csv" + query({...filter});
