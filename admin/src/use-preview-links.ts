import {useEffect, useState} from "react";

// Schedule only the next expiry, even when the editor has issued several links.
export function usePreviewLinks<T extends {expires_at: string}>() {
  const [links, setLinks] = useState<T[]>([]);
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
