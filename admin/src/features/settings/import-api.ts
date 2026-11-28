// The desk's WordPress import requests. Both upload a multipart form with XMLHttpRequest, which
// reports upload progress; apply then answers with NDJSON (progress lines, then a report or an
// error line) that is read while it arrives.
import {APIError} from "../../api";

// The server limits, in binary units as the server counts them; the desk names them 64, 2 and 16 MB.
export const maxExportBytes = 64 * 1024 * 1024;
export const maxACFBytes = 2 * 1024 * 1024;
export const maxMappingBytes = 16 * 1024 * 1024;

export interface ImportInventory {
  items: number;
  types: Record<string, number>;
  statuses: Record<string, number>;
  locales: Record<string, number>;
  shortcodes: Record<string, number>;
  unsupported: Record<string, number>;
  discussion?: {comments: number; items_with_comments: number};
}
export interface InventoryResult {inventory: ImportInventory; problem?: "duplicate_post_ids" | "unreconciled"}

export interface ImportDetail {external_id: number; outcome: string; reason?: string; result?: {content_id?: string; action?: string}}
export interface ImportReport {
  source_key: string; outcomes: Record<string, number>; published: number; details: ImportDetail[]; omitted_details: number; complete: boolean;
}
export type ImportLine =
  | {type: "progress"; items: number}
  | {type: "report"; items: number; report: ImportReport; unreconciled?: boolean}
  | {type: "error"; items: number; title: string; detail?: string};

export interface ImportFiles {wxr: File; acf?: File; mapping?: File; publish?: boolean}

/** Splits complete NDJSON lines from text read so far; returns them and the offset consumed. */
export function readImportLines(text: string, offset: number): {lines: ImportLine[]; offset: number} {
  const lines: ImportLine[] = [];
  let start = offset;
  for (let end = text.indexOf("\n", start); end >= 0; end = text.indexOf("\n", start)) {
    const line = text.slice(start, end).trim();
    start = end + 1;
    if (!line) continue;
    const value = JSON.parse(line) as Partial<ImportLine> | null;
    if (!value || (value.type !== "progress" && value.type !== "report" && value.type !== "error") || typeof value.items !== "number") {
      throw new Error("The server sent an unexpected import line.");
    }
    lines.push(value as ImportLine);
  }
  return {lines, offset: start};
}

function form(files: ImportFiles) {
  const data = new FormData();
  data.append("wxr", files.wxr, files.wxr.name);
  if (files.acf) data.append("acf", files.acf, files.acf.name);
  if (files.mapping) data.append("mapping", files.mapping, files.mapping.name);
  if (files.publish !== undefined) data.append("publish", files.publish ? "true" : "false");
  return data;
}

function problemOf(request: XMLHttpRequest): APIError {
  let payload: {title?: string; detail?: string} | null = null;
  try { payload = request.responseText ? JSON.parse(request.responseText) : null; } catch { payload = null; }
  const message = [payload?.title, payload?.detail].filter(Boolean).join(" ") || `Request failed (${request.status}).`;
  return new APIError(request.status, message, payload);
}

function send(path: string, data: FormData, options: {onUpload?: (fraction: number) => void; onText?: (text: string) => void; signal?: AbortSignal}) {
  return new Promise<XMLHttpRequest>((resolve, reject) => {
    const request = new XMLHttpRequest();
    const abort = () => request.abort();
    request.open("POST", path);
    request.withCredentials = true;
    request.setRequestHeader("Accept", "application/json, application/x-ndjson");
    request.upload.onprogress = event => {
      if (event.lengthComputable && event.total > 0) options.onUpload?.(event.loaded / event.total);
    };
    request.upload.onload = () => options.onUpload?.(1);
    request.onprogress = () => {
      if (request.status === 200) options.onText?.(request.responseText);
    };
    request.onload = () => {
      options.signal?.removeEventListener("abort", abort);
      if (request.status < 200 || request.status >= 300) reject(problemOf(request));
      else {
        options.onText?.(request.responseText);
        resolve(request);
      }
    };
    request.onerror = () => {
      options.signal?.removeEventListener("abort", abort);
      reject(new Error("The connection was interrupted. Check it and try again."));
    };
    request.onabort = () => {
      options.signal?.removeEventListener("abort", abort);
      reject(new DOMException("The request was canceled.", "AbortError"));
    };
    if (options.signal?.aborted) {
      reject(new DOMException("The request was canceled.", "AbortError"));
      return;
    }
    options.signal?.addEventListener("abort", abort, {once: true});
    request.send(data);
  });
}

/** Uploads the export (and the optional ACF JSON and mapping) and returns its inventory. */
export async function checkExport(files: ImportFiles, onUpload: (fraction: number) => void, signal: AbortSignal): Promise<InventoryResult> {
  const request = await send("/api/v1/import/wordpress/inventory", form({...files, publish: undefined}), {onUpload, signal});
  const result = JSON.parse(request.responseText) as InventoryResult;
  if (!result?.inventory || typeof result.inventory.items !== "number") throw new Error("The server returned an invalid inventory.");
  return result;
}

/** Runs the import and reports each line; resolves with the last (report or error) line. */
export async function applyImport(files: ImportFiles & {mapping: File}, onUpload: (fraction: number) => void,
  onLine: (line: ImportLine) => void, signal: AbortSignal): Promise<ImportLine> {
  let offset = 0;
  let last: ImportLine | undefined;
  const read = (text: string) => {
    const result = readImportLines(text, offset);
    offset = result.offset;
    for (const line of result.lines) {
      last = line;
      onLine(line);
    }
  };
  await send("/api/v1/import/wordpress/apply", form({publish: false, ...files}), {onUpload, onText: read, signal});
  if (!last || last.type === "progress") throw new Error("The import ended without a report. Run it again to resume.");
  return last;
}
