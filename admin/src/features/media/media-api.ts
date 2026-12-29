// The media library's API: the private library, its date filter, deletion, library alt text
// and captions, and uploads with progress. Uploads use XMLHttpRequest because fetch cannot
// report upload progress; everything else goes through the desk's api().
import {api, APIError} from "../../api";
import type {MediaVersion} from "../../api";

/** A library row: a version with its attachment state (file view: any version of the file). */
export interface LibraryItem extends MediaVersion {
  sha256?: string;
  attached?: boolean;
  used_by_revision?: boolean;
  used_by_package?: boolean;
  used_by_video?: boolean;
  version_count?: number;
  ready_warning?: string;
}

export interface LibraryPage {items: LibraryItem[]; next?: string}
export interface LibraryMonth {month: string; files: number}
export interface MediaTexts {version_id: string; locale: string; alt: string; caption: string; revision: number}

export const mediaTypes = ["image", "audio", "video", "document", "archive", "other"] as const;
export type MediaType = typeof mediaTypes[number];

/** The server's per-file upload limit. */
export const uploadLimit = 128 * 1024 * 1024;
/** Originals that can become public images: rasters re-encode to JPEG, an SVG is sanitized. */
export const rasterImageTypes = new Set(["image/jpeg", "image/png", "image/gif", "image/webp"]);
export const renditionImageTypes = new Set([...rasterImageTypes, "image/svg+xml"]);
export const isVideo = (item: Pick<MediaVersion, "detected_type">) => item.detected_type === "video/mp4";
export const isImage = (item: Pick<MediaVersion, "detected_type">) => item.detected_type.toLowerCase().startsWith("image/");

export interface LibraryFilter {type?: MediaType | ""; month?: string; unattached?: boolean; prefix?: string; search?: string; garden?: string}

export function libraryPath(filter: LibraryFilter, options: {before?: string; limit?: number; fileID?: string} = {}) {
  const params = new URLSearchParams();
  if (!options.fileID) params.set("view", "files");
  if (filter.garden && filter.garden !== "all") params.set("garden", filter.garden);
  if (filter.type) params.set("type", filter.type);
  if (filter.month) params.set("month", filter.month);
  if (filter.unattached) params.set("unattached", "1");
  if (filter.search) params.set("q", filter.search);
  else if (filter.prefix) params.set("prefix", filter.prefix);
  if (options.limit) params.set("limit", String(options.limit));
  if (options.before) params.set("before", options.before);
  const base = options.fileID ? `/media/files/${encodeURIComponent(options.fileID)}/versions` : "/media/files";
  const query = params.toString();
  return query ? `${base}?${query}` : base;
}

export const readLibrary = (filter: LibraryFilter, options: {before?: string; limit?: number; fileID?: string}, signal?: AbortSignal) =>
  api<LibraryPage>(libraryPath(filter, options), "GET", undefined, undefined, signal);

/** The file's newest upload may have an older ID. Compare creation dates only after all pages arrive. */
export async function readFileVersions(fileID: string, signal: AbortSignal) {
  const versions: LibraryItem[] = [];
  let before = "";
  do {
    const page = await readLibrary({}, {fileID, before, limit: 100}, signal);
    versions.push(...page.items);
    before = page.next ?? "";
  } while (before);
  return versions;
}

export const readMonths = (signal?: AbortSignal, garden?: string) => {
  const path = garden && garden !== "all" ? `/media/files/months?garden=${encodeURIComponent(garden)}` : "/media/files/months";
  return api<{items?: unknown[]}>(path, "GET", undefined, undefined, signal).then(result => (result.items ?? []).filter(
    (entry): entry is LibraryMonth => typeof (entry as LibraryMonth)?.month === "string" && /^\d{4}-\d{2}$/.test((entry as LibraryMonth).month)));
};

export const deleteMediaFile = (fileID: string) => api<null>(`/media/files/${encodeURIComponent(fileID)}`, "DELETE");

export const setMediaGardenSharing = (fileID: string, allGardens: boolean) =>
  api<{file_id: string; garden_id: string; all_gardens: boolean}>(`/media/files/${encodeURIComponent(fileID)}/sharing`, "PUT", {all_gardens: allGardens});

export const moveMediaFileGarden = (fileID: string, gardenID: string) =>
  api<{file_id: string; garden_id: string}>(`/media/files/${encodeURIComponent(fileID)}/garden`, "PUT", {garden_id: gardenID});

const textsPath = (versionID: string, locale: string) =>
  `/media/versions/${encodeURIComponent(versionID)}/texts?locale=${encodeURIComponent(locale)}`;

export const readTexts = (versionID: string, locale: string, signal?: AbortSignal) =>
  api<MediaTexts>(textsPath(versionID, locale), "GET", undefined, undefined, signal);

export const saveTexts = (versionID: string, locale: string, revision: number, alt: string, caption: string) =>
  api<MediaTexts>(textsPath(versionID, locale), "PUT", {alt, caption}, revision);

/** Allowing playback checks the file; the answer then carries its picture size and length. */
export const setPublicVideo = (versionID: string, enabled: boolean) =>
  api<{public_video: boolean; width?: number; height?: number; duration_ms?: number}>(
    `/media/versions/${encodeURIComponent(versionID)}/public-video`, "PUT", {enabled});

export interface VideoSubtitles {version_id: string; locale: string; label: string; kind?: "subtitles" | "captions"}
export interface VideoCompanions {revision: string; poster_version_id: string | null; subtitles: VideoSubtitles[]}
const companionsPath = (versionID: string) => `/media/versions/${encodeURIComponent(versionID)}/video-companions`;
export const readVideoCompanions = (versionID: string, signal?: AbortSignal) =>
  api<VideoCompanions>(companionsPath(versionID), "GET", undefined, undefined, signal);
export const saveVideoCompanions = (versionID: string, companions: VideoCompanions) =>
  api<VideoCompanions>(companionsPath(versionID), "PUT", companions);

/** Names and approvals of up to 100 versions. */
export const readVersions = (versionIDs: string[], signal?: AbortSignal) =>
  api<{items: MediaVersion[]}>(`/media/selections/summaries?ids=${versionIDs.map(encodeURIComponent).join(",")}`, "GET", undefined, undefined, signal)
    .then(page => page.items);

export const setEditorial = (versionID: string, editorial: boolean) =>
  api<{editorial: boolean}>(`/media/versions/${encodeURIComponent(versionID)}/editorial`, "PUT", {editorial});

export type RenditionKind = "featured" | "inline";
export const setRendition = (versionID: string, kind: RenditionKind, enabled: boolean) =>
  api<Pick<MediaVersion, "featured_rendition" | "inline_rendition">>(
    `/media/versions/${encodeURIComponent(versionID)}/${kind}-rendition`, "PUT", {enabled});

export const setPublicImage = (versionID: string, enabled: boolean) =>
  api<Pick<MediaVersion, "featured_rendition" | "inline_rendition">>(
    `/media/versions/${encodeURIComponent(versionID)}/public-image`, "PUT", {enabled});

/** Uploads one file as a new logical file, or as a new version of fileID, reporting progress 0–1. */
export function uploadMediaFile(file: File, options: {fileID?: string; garden?: string; gardenID?: string; ready?: boolean; onProgress?: (fraction: number) => void; signal?: AbortSignal} = {}): Promise<MediaVersion & {ready_warning?: string}> {
  const path = options.fileID ? `/api/v1/media/files/${encodeURIComponent(options.fileID)}/versions` : "/api/v1/media/files";
  const params = new URLSearchParams({name: file.name});
  if (!options.fileID && options.garden && options.garden !== "all") params.set("garden", options.garden);
  else if (!options.fileID && options.gardenID) params.set("garden_id", options.gardenID);
  if (options.ready) params.set("ready", "1");
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    const abort = () => request.abort();
    request.open("POST", `${path}?${params.toString()}`);
    request.withCredentials = true;
    request.setRequestHeader("Content-Type", "application/octet-stream");
    request.setRequestHeader("Accept", "application/json");
    request.upload.onprogress = event => {
      if (event.lengthComputable && event.total > 0) options.onProgress?.(event.loaded / event.total);
    };
    request.onload = () => {
      options.signal?.removeEventListener("abort", abort);
      let payload: unknown = null;
      try { payload = request.responseText ? JSON.parse(request.responseText) : null; } catch { payload = null; }
      if (request.status < 200 || request.status >= 300) {
        const problem = payload as {title?: string; detail?: string} | null;
        reject(new APIError(request.status, problem?.detail ?? problem?.title ?? `Upload failed (${request.status}).`, payload));
        return;
      }
      const receipt = payload as Partial<MediaVersion> | null;
      if (!receipt || typeof receipt.version_id !== "string" || typeof receipt.file_id !== "string" ||
        typeof receipt.name !== "string" || typeof receipt.detected_type !== "string" || typeof receipt.bytes !== "number") {
        reject(new Error("The server returned an invalid upload receipt."));
        return;
      }
      options.onProgress?.(1);
      resolve(payload as MediaVersion);
    };
    request.onerror = () => {
      options.signal?.removeEventListener("abort", abort);
      reject(new Error("The upload was interrupted. Check the connection and try again."));
    };
    request.onabort = () => {
      options.signal?.removeEventListener("abort", abort);
      reject(new DOMException("The upload was canceled.", "AbortError"));
    };
    if (options.signal?.aborted) {
      reject(new DOMException("The upload was canceled.", "AbortError"));
      return;
    }
    options.signal?.addEventListener("abort", abort, {once: true});
    request.send(file);
  });
}

/** "2026-11" in the desk language: "November 2026". */
export function monthLabel(month: string, locale: string) {
  const [year, number] = month.split("-").map(Number);
  if (!year || !number) return month;
  return new Intl.DateTimeFormat(locale, {month: "long", year: "numeric", timeZone: "UTC"}).format(new Date(Date.UTC(year, number - 1, 1)));
}

/** A file size in the desk language's units: "461 KB", "461 КБ". */
export function fileSize(bytes: number, locale: string) {
  const units = ["byte", "kilobyte", "megabyte", "gigabyte"] as const;
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return new Intl.NumberFormat(locale, {style: "unit", unit: units[unit], unitDisplay: "short",
    maximumFractionDigits: unit === 0 || value >= 10 ? 0 : 1}).format(value);
}

/** The file name's extension in capitals, for type tiles: "PDF". */
export function extension(name: string) {
  const dot = name.lastIndexOf(".");
  return dot > 0 && dot < name.length - 1 ? name.slice(dot + 1, dot + 6).toUpperCase() : "";
}
