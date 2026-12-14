// Thumbnails for the grid and the picker. Operators see the private preview (a JPEG of at most
// 480 px); other readers see the version's approved public rendition (featured, else inline),
// which the server sends only for versions shared with editors, never the original. The server
// decodes two originals at a time and answers 429 when busy, so thumbnails load two at a time,
// only once visible, retry after the server's delay, and stay cached by version ID for the
// session (versions are immutable). The admin CSP allows data: images but not blob: URLs, so
// each image becomes a data URL.
import {useEffect, useRef, useState} from "react";
import type {RefObject} from "react";
import {extension, renditionImageTypes} from "./media-api";
import type {LibraryItem} from "./media-api";

const cache = new Map<string, string>();
const failed = new Set<string>();
const waiting: Array<() => void> = [];
let running = 0;
const slots = 2;
const byteLimit = 2 * 1024 * 1024;

function acquire(signal: AbortSignal): Promise<void> {
  if (running < slots) {
    running++;
    return Promise.resolve();
  }
  return new Promise((resolve, reject) => {
    const start = () => {
      signal.removeEventListener("abort", cancel);
      running++;
      resolve();
    };
    const cancel = () => {
      const index = waiting.indexOf(start);
      if (index >= 0) waiting.splice(index, 1);
      reject(new DOMException("Canceled", "AbortError"));
    };
    waiting.push(start);
    signal.addEventListener("abort", cancel, {once: true});
  });
}

function release() {
  running--;
  waiting.shift()?.();
}

const delay = (ms: number, signal: AbortSignal) => new Promise<void>((resolve, reject) => {
  const timer = window.setTimeout(() => {
    signal.removeEventListener("abort", cancel);
    resolve();
  }, ms);
  const cancel = () => {
    window.clearTimeout(timer);
    reject(new DOMException("Canceled", "AbortError"));
  };
  signal.addEventListener("abort", cancel, {once: true});
});

/** Where a thumbnail comes from: the operator's private preview or the approved rendition. */
export type ThumbnailSource = "preview" | "thumbnail";

async function loadThumbnail(versionID: string, source: ThumbnailSource, signal: AbortSignal): Promise<string> {
  for (let attempt = 0; attempt < 6; attempt++) {
    await acquire(signal);
    let retryAfter = 0;
    try {
      const response = await fetch(`/api/v1/media/versions/${encodeURIComponent(versionID)}/${source}`, {
        credentials: "same-origin", cache: "no-store", redirect: "error", headers: {Accept: "image/jpeg, image/svg+xml"}, signal,
      });
      if (response.status === 429 || response.status === 503) {
        retryAfter = Math.min(10, Number(response.headers.get("Retry-After")) || 2) * 1000;
        await response.body?.cancel();
      } else {
        const type = response.headers.get("Content-Type")?.split(";", 1)[0].trim().toLowerCase();
        if (!response.ok || (type !== "image/jpeg" && type !== "image/svg+xml") || Number(response.headers.get("Content-Length")) > byteLimit) {
          await response.body?.cancel();
          throw new Error("preview unavailable");
        }
        const blob = await response.blob();
        if (blob.size > byteLimit) throw new Error("preview too large");
        return await new Promise<string>((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(String(reader.result));
          reader.onerror = () => reject(new Error("preview unreadable"));
          reader.readAsDataURL(blob);
        });
      }
    } finally {
      release();
    }
    await delay(retryAfter, signal);
  }
  throw new Error("preview busy");
}

/** The thumbnail's data URL once loaded; "" while loading or when unavailable. */
export function useThumbnail(versionID: string, enabled: boolean, target: RefObject<HTMLElement | null>, source: ThumbnailSource = "preview") {
  const key = `${source}:${versionID}`;
  const [image, setImage] = useState(() => cache.get(key) ?? "");
  const [unavailable, setUnavailable] = useState(() => failed.has(key));
  useEffect(() => {
    setImage(cache.get(key) ?? "");
    setUnavailable(failed.has(key));
    if (!enabled || cache.has(key) || failed.has(key)) return;
    const request = new AbortController();
    let observer: IntersectionObserver | undefined;
    const start = () => {
      observer?.disconnect();
      loadThumbnail(versionID, source, request.signal).then(data => {
        cache.set(key, data);
        if (!request.signal.aborted) setImage(data);
      }, error => {
        if (request.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
        failed.add(key);
        setUnavailable(true);
      });
    };
    const element = target.current;
    if (element && "IntersectionObserver" in window) {
      observer = new IntersectionObserver(entries => {
        if (entries.some(entry => entry.isIntersecting)) start();
      }, {rootMargin: "200px"});
      observer.observe(element);
    } else {
      start();
    }
    return () => {
      observer?.disconnect();
      request.abort();
    };
  }, [key, enabled, target]);
  return {image, unavailable};
}

function TypeIcon({item}: {item: Pick<LibraryItem, "detected_type">}) {
  const type = item.detected_type.toLowerCase();
  const path = type.startsWith("image/") ? "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM3 16l5-5 5 5 3-3 5 5"
    : type.startsWith("audio/") ? "M9 18V5l11-2v13M9 18a3 3 0 1 1-6 0a3 3 0 1 1 6 0zM20 16a3 3 0 1 1-6 0a3 3 0 1 1 6 0z"
      : type.startsWith("video/") ? "M4 6h11a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1zM16 10l5-3v10l-5-3"
        : "M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8zM14 3v5h5";
  return <svg viewBox="0 0 24 24" width="36" height="36" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round"
    strokeLinejoin="round" aria-hidden="true"><path d={path}/></svg>;
}

/**
 * A tile picture: the private preview for operators' decodable images (JPEG, PNG, GIF, WebP), else the approved rendition
 * when the version has one, else the type icon with the extension and file name. `withPreview` is false for readers who may
 * not open private previews; `withRendition` (default: without a preview) allows the approved rendition.
 */
export function MediaThumbnail({item, withPreview, withRendition = !withPreview, showName = true}: {
  item: Pick<LibraryItem, "version_id" | "detected_type" | "name" | "featured_rendition" | "inline_rendition">;
  withPreview: boolean; withRendition?: boolean; showName?: boolean;
}) {
  const box = useRef<HTMLSpanElement>(null);
  const decodable = renditionImageTypes.has(item.detected_type.toLowerCase());
  const rendition = !withPreview && withRendition && decodable && !!(item.featured_rendition || item.inline_rendition);
  const {image, unavailable} = useThumbnail(item.version_id, (withPreview && decodable) || rendition, box, withPreview ? "preview" : "thumbnail");
  return <span ref={box} className="ps-media-thumb">
    {image && !unavailable ? <img src={image} alt="" decoding="async"/> : <span className="ps-media-thumb-type">
      <TypeIcon item={item}/>
      {extension(item.name) && <b>{extension(item.name)}</b>}
      {showName && <span className="ps-media-thumb-name">{item.name}</span>}
    </span>}
  </span>;
}
