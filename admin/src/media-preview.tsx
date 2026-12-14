// Image previews are fetched only after the user opens one immutable version.
import {useEffect, useState} from "react";
import type {MediaVersion} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {isMediaPreviewMessage, mediaPreviewMessages, type MediaPreviewLabel} from "./media-preview-messages";

const previewByteLimit = 2 * 1024 * 1024;
const previewProblems: Record<number, string> = {
  401:"Your session ended. Sign in again to preview this image.",
  403:"Your account can no longer open this preview. The server refused access.",
  404:"This image version is no longer available.",
  422:"This image version could not be decoded for preview.",
  429:"Image preview capacity is busy. Wait a moment, then retry the preview.",
  503:"Image previews are temporarily unavailable. Try again shortly.",
};

// The server sends a stripped JPEG, or for an SVG original the sanitized document approval would publish.
const previewTypes = new Set(["image/jpeg", "image/svg+xml"]);

async function previewData(response: Response, signal: AbortSignal): Promise<string> {
  const type = response.headers.get("Content-Type")?.split(";", 1)[0].trim().toLowerCase() ?? "";
  if (!previewTypes.has(type)) {
    await response.body?.cancel();
    throw new Error("The server returned an unsupported preview image.");
  }
  const declared = Number(response.headers.get("Content-Length"));
  if (declared > previewByteLimit || !response.body) {
    await response.body?.cancel();
    throw new Error("The image preview exceeds the 2 MiB display limit.");
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  let bytes = 0;
  try {
    while (true) {
      const {done, value} = await reader.read();
      if (done) break;
      bytes += value.byteLength;
      if (bytes > previewByteLimit) {
        await reader.cancel();
        throw new Error("The image preview exceeds the 2 MiB display limit.");
      }
      chunks.push(new Uint8Array(value));
    }
  } finally { reader.releaseLock(); }
  const blob = new Blob(chunks, {type});
  // The admin CSP permits data images, but deliberately excludes blob URLs.
  return new Promise((resolve, reject) => {
    const file = new FileReader();
    const abort = () => file.abort();
    file.onload = () => resolve(String(file.result));
    file.onerror = () => reject(new Error("The preview image could not be read."));
    file.onabort = () => reject(new Error("The preview request was canceled."));
    file.onloadend = () => signal.removeEventListener("abort", abort);
    if (signal.aborted) {reject(new Error("The preview request was canceled.")); return;}
    signal.addEventListener("abort", abort, {once:true});
    file.readAsDataURL(blob);
  });
}

export function MediaPreview({version, path, label = "Private image preview"}: {
  version: Pick<MediaVersion, "version_id" | "name">; path?: `/content/${string}`; label?: MediaPreviewLabel;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(mediaPreviewMessages);
  const [image, setImage] = useState("");
  const [problem, setProblem] = useState<string | {status:number}>("");
  const [attempt, setAttempt] = useState(0);
  const endpoint = path ?? `/media/versions/${encodeURIComponent(version.version_id)}/preview`;
  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(35_000)]);
    setImage(""); setProblem("");
    void (async () => {
      try {
        const response = await fetch(`/api/v1${endpoint}`, {
          method:"GET", credentials:"same-origin", cache:"no-store", redirect:"error", headers:{Accept:"image/jpeg, image/svg+xml"}, signal,
        });
        if (!response.ok) {
          await response.body?.cancel();
          if (!request.signal.aborted) setProblem(signal.aborted ? "The image preview timed out. Try again."
            : previewProblems[response.status] ?? {status:response.status});
          return;
        }
        const data = await previewData(response, signal);
        if (!signal.aborted) setImage(data);
      } catch (error) {
        if (!request.signal.aborted) setProblem(signal.aborted ? "The image preview timed out. Try again." :
          error instanceof Error ? error.message : "The image preview could not be loaded. Try again.");
      }
    })();
    return () => request.abort();
  }, [endpoint, attempt]);

  return <section id={`media-preview-${version.version_id}`} className="ps-media-preview" lang={locale}
    aria-label={t("{label} of {name}, version {version}", {label:t(label), name:version.name, version:version.version_id})}>
    {!image && !problem && <p role="status">{t(label === "Approved image preview" ? "Loading approved image preview…" : "Loading private image preview…")}</p>}
    {image && <figure><img src={image} alt={t("Preview of {name}", {name:version.name})} onError={() => {
      setImage(""); setProblem("The preview image could not be displayed. Try again.");
    }}/><figcaption>{t(label)}</figcaption></figure>}
    {problem && <><p role="alert">{typeof problem !== "string" ? t("The image preview could not be loaded ({status}). Try again.", {status:problem.status}) :
      isMediaPreviewMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}</p>
      <button type="button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry image preview")}</button></>}
  </section>;
}
