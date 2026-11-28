// Drag-and-drop upload: a drop zone with a file button, a queue that uploads a few files at a
// time with per-file progress, retry and dismissal, and a hook that turns any element into a
// drop target. Product-neutral (the app supplies the upload function and every text);
// an extraction candidate for @rcooler/react-admin.
import {useCallback, useEffect, useId, useRef, useState} from "react";
import type {RefObject} from "react";

export type UploadState = "queued" | "uploading" | "done" | "failed";

export interface UploadItem<T> {
  id: number;
  file: File;
  state: UploadState;
  /** 0–1 while uploading. */
  progress: number;
  error?: string;
  result?: T;
}

export type UploadFunction<T> = (file: File, onProgress: (fraction: number) => void, signal: AbortSignal) => Promise<T>;

export interface UploadQueueOptions<T> {
  concurrency?: number;
  /** Files above this size fail at once with tooLarge(file). */
  maxBytes?: number;
  tooLarge?: (file: File) => string;
  errorText?: (error: unknown) => string;
  onUploaded?: (result: T, file: File) => void;
}

export function useUploadQueue<T>(upload: UploadFunction<T>, options: UploadQueueOptions<T> = {}) {
  const [items, setItems] = useState<UploadItem<T>[]>([]);
  const next = useRef(1);
  const controllers = useRef(new Map<number, AbortController>());
  const latest = useRef({upload, options});
  latest.current = {upload, options};
  const concurrency = options.concurrency ?? 2;

  useEffect(() => () => {
    for (const controller of controllers.current.values()) controller.abort();
  }, []);

  // Start queued files while fewer than `concurrency` are uploading.
  useEffect(() => {
    const running = items.filter(item => item.state === "uploading").length;
    const waiting = items.filter(item => item.state === "queued").slice(0, Math.max(0, concurrency - running));
    if (!waiting.length) return;
    const ids = new Set(waiting.map(item => item.id));
    setItems(previous => previous.map(item => ids.has(item.id) ? {...item, state: "uploading", progress: 0, error: undefined} : item));
    for (const item of waiting) {
      const controller = new AbortController();
      controllers.current.set(item.id, controller);
      const progress = (fraction: number) => setItems(previous => previous.map(entry =>
        entry.id === item.id && entry.state === "uploading" ? {...entry, progress: Math.min(1, Math.max(entry.progress, fraction))} : entry));
      latest.current.upload(item.file, progress, controller.signal).then(result => {
        controllers.current.delete(item.id);
        setItems(previous => previous.map(entry => entry.id === item.id ? {...entry, state: "done", progress: 1, result} : entry));
        latest.current.options.onUploaded?.(result, item.file);
      }, error => {
        controllers.current.delete(item.id);
        if (controller.signal.aborted) return;
        const text = latest.current.options.errorText?.(error) ?? (error instanceof Error ? error.message : String(error));
        setItems(previous => previous.map(entry => entry.id === item.id ? {...entry, state: "failed", error: text} : entry));
      });
    }
  }, [items, concurrency]);

  const add = useCallback((files: Iterable<File>) => {
    const {maxBytes, tooLarge} = latest.current.options;
    const added: UploadItem<T>[] = [];
    for (const file of files) {
      const id = next.current++;
      if (maxBytes !== undefined && file.size > maxBytes) {
        added.push({id, file, state: "failed", progress: 0, error: tooLarge?.(file) ?? "The file is too large."});
      } else {
        added.push({id, file, state: "queued", progress: 0});
      }
    }
    if (added.length) setItems(previous => [...previous, ...added]);
  }, []);
  const retry = useCallback((id: number) => setItems(previous => previous.map(item =>
    item.id === id && item.state === "failed" && (latest.current.options.maxBytes === undefined || item.file.size <= latest.current.options.maxBytes)
      ? {...item, state: "queued", progress: 0, error: undefined} : item)), []);
  const dismiss = useCallback((id: number) => {
    controllers.current.get(id)?.abort();
    controllers.current.delete(id);
    setItems(previous => previous.filter(item => item.id !== id));
  }, []);
  const clearFinished = useCallback(() => setItems(previous => previous.filter(item => item.state === "queued" || item.state === "uploading")), []);
  const busy = items.some(item => item.state === "queued" || item.state === "uploading");
  return {items, add, retry, dismiss, clearFinished, busy};
}

/** Reports files dropped on the element; `dragging` is true while files are held over it. */
export function useFileDrop(target: RefObject<HTMLElement | null>, onFiles: (files: File[]) => void, enabled = true) {
  const [dragging, setDragging] = useState(false);
  const callback = useRef(onFiles);
  callback.current = onFiles;
  useEffect(() => {
    const element = target.current;
    if (!element || !enabled) return;
    let depth = 0;
    const carriesFiles = (event: DragEvent) => !!event.dataTransfer && [...event.dataTransfer.types].includes("Files");
    const enter = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      depth++;
      setDragging(true);
    };
    const over = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";
    };
    const leave = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setDragging(false);
    };
    const drop = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      depth = 0;
      setDragging(false);
      const files = [...(event.dataTransfer?.files ?? [])];
      if (files.length) callback.current(files);
    };
    element.addEventListener("dragenter", enter);
    element.addEventListener("dragover", over);
    element.addEventListener("dragleave", leave);
    element.addEventListener("drop", drop);
    return () => {
      element.removeEventListener("dragenter", enter);
      element.removeEventListener("dragover", over);
      element.removeEventListener("dragleave", leave);
      element.removeEventListener("drop", drop);
      setDragging(false);
    };
  }, [target, enabled]);
  return dragging;
}

export interface DropZoneLabels {
  region: string;
  title: string;
  or: string;
  select: string;
  /** Accessible name of the file input. */
  input: string;
  hint?: string;
}

export function DropZone({labels, onFiles, multiple = true, disabled, accept}: {
  labels: DropZoneLabels; onFiles: (files: File[]) => void; multiple?: boolean; disabled?: boolean; accept?: string;
}) {
  const zone = useRef<HTMLElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const inputID = useId();
  const dragging = useFileDrop(zone, onFiles, !disabled);
  return <section ref={zone} className={"ps-drop-zone" + (dragging ? " is-dragging" : "")} aria-label={labels.region}>
    <p className="ps-drop-zone-title">{labels.title}</p>
    <p>{labels.or}</p>
    <label className="rc-button rc-button-primary" htmlFor={inputID}>{labels.select}</label>
    <input ref={input} id={inputID} className="rc-visually-hidden" type="file" multiple={multiple} disabled={disabled}
      accept={accept} aria-label={labels.input} onChange={event => {
        const files = [...(event.currentTarget.files ?? [])];
        event.currentTarget.value = "";
        if (files.length) onFiles(files);
      }}/>
    {labels.hint && <p className="ps-drop-zone-hint">{labels.hint}</p>}
  </section>;
}

export interface UploadListLabels<T> {
  list: string;
  /** Status text for one item: "Uploading 40%", "Uploaded", the error. */
  status: (item: UploadItem<T>) => string;
  /** Accessible name of the progress bar. */
  progress: (item: UploadItem<T>) => string;
  retry: string;
  dismiss: string;
  /** Accessible names that say which file: "Retry photo.jpg". */
  retryName: (item: UploadItem<T>) => string;
  dismissName: (item: UploadItem<T>) => string;
  size: (bytes: number) => string;
}

export function UploadList<T>({items, labels, onRetry, onDismiss}: {
  items: readonly UploadItem<T>[]; labels: UploadListLabels<T>; onRetry: (id: number) => void; onDismiss: (id: number) => void;
}) {
  if (!items.length) return null;
  return <ul className="ps-upload-list" aria-label={labels.list}>
    {items.map(item => <li key={item.id} className={"is-" + item.state}>
      <span className="ps-upload-name"><strong>{item.file.name}</strong> · {labels.size(item.file.size)}</span>
      {item.state === "failed" ? <span className="ps-upload-error" role="alert">{labels.status(item)}</span>
        : <progress max={100} value={Math.round(item.progress * 100)} aria-label={labels.progress(item)}/>}
      <span className="ps-upload-status">
        {item.state !== "failed" && <span role={item.state === "done" ? "status" : undefined}>{labels.status(item)}</span>}
        {item.state === "failed" && <button type="button" className="rc-button" aria-label={labels.retryName(item)} onClick={() => onRetry(item.id)}>{labels.retry}</button>}
        {item.state !== "uploading" && item.state !== "queued" &&
          <button type="button" className="rc-button" aria-label={labels.dismissName(item)} onClick={() => onDismiss(item.id)}>{labels.dismiss}</button>}
      </span>
    </li>)}
  </ul>;
}
