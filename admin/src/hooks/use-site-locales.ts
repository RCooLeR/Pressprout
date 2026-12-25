// Shared context for the site's configured reader languages from the active session.
// Every authenticated account receives site_languages in /api/v1/session without needing
// the settings capability or an extra /site/reading request.
import {createContext, createElement, useContext, useMemo, type ReactNode} from "react";

const emptyLocales: readonly string[] = [];
const SiteLocalesContext = createContext<readonly string[]>(emptyLocales);

export function SiteLocalesProvider({locales, children}: {locales?: readonly string[]; children: ReactNode}) {
  const value = useMemo<readonly string[]>(() => {
    if (!Array.isArray(locales)) return emptyLocales;
    const list = locales.filter((loc): loc is string => typeof loc === "string" && loc.length > 0);
    return list.length > 0 ? list : emptyLocales;
  }, [locales]);
  return createElement(SiteLocalesContext.Provider, {value}, children);
}

/** Returns the site's configured BCP-47 language codes from the session, or an empty list when unconfigured. */
export function useSiteLocales(): readonly string[] {
  return useContext(SiteLocalesContext);
}
