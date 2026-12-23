// Shared hook for loading the site's configured public locales from /site/reading.
// Caches the result for the browser session so language pickers stay instant.
import {useEffect, useState} from "react";
import {api} from "../api";

interface ReadingLocales {
  default_locale?: string;
  locales?: {locale: string}[];
}

let cachedLocales: string[] | undefined;
let readable = true;

/** Reading settings belong to the settings capability: other accounts type a language tag instead. */
export function setSiteLocalesReadable(value: boolean) {
  readable = value;
}

/** Returns the site's configured BCP-47 language codes, or an empty list while loading/unavailable. */
export function useSiteLocales(): readonly string[] {
  const [locales, setLocales] = useState<readonly string[]>(() => cachedLocales ?? []);

  useEffect(() => {
    if (cachedLocales || !readable) return;
    const controller = new AbortController();
    api<ReadingLocales>("/site/reading", "GET", undefined, undefined, controller.signal).then(res => {
      if (controller.signal.aborted) return;
      const list = Array.isArray(res?.locales)
        ? res.locales.map(entry => entry.locale).filter((loc): loc is string => typeof loc === "string" && loc.length > 0)
        : [];
      if (list.length > 0) {
        cachedLocales = list;
        setLocales(list);
      }
    }, () => {
      // Optional enhancement: callers gracefully fall back to manual input if reading settings are inaccessible.
    });
    return () => controller.abort();
  }, []);

  return locales;
}
