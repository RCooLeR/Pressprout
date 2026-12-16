import {useEffect, useState} from "react";
import {api, APIError} from "./api";

// Keep the open row, article and theme panels in sync without persisting URLs.
export const previewChanges = new EventTarget();

export async function revokePreview(endpoint: string, id: string) {
  try {
    await api(endpoint + "/" + encodeURIComponent(id), "DELETE");
  } catch (error) {
    if (!(error instanceof APIError && error.status === 404)) throw error;
  }
  previewChanges.dispatchEvent(new CustomEvent("revoked", {detail:id}));
}

// Schedule only the next expiry, even when the editor has issued several links.
export function usePreviewLinks<T extends {id: string; expires_at: string}>() {
  const [links, setLinks] = useState<T[]>([]);
  useEffect(() => {
    const remove = (event: Event) => setLinks(current => current.filter(link => link.id !== (event as CustomEvent<string>).detail));
    previewChanges.addEventListener("revoked", remove);
    return () => previewChanges.removeEventListener("revoked", remove);
  }, []);
  useEffect(() => {
    if (!links.length) return;
    const next = Math.min(...links.map(link => Date.parse(link.expires_at)));
    const timer = window.setTimeout(() => {
      const now = Date.now();
      setLinks(current => current.filter(link => Date.parse(link.expires_at) > now));
    }, next - Date.now());
    return () => window.clearTimeout(timer);
  }, [links]);
  return [links, setLinks] as const;
}
