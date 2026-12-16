import {createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useReducer, useRef, useState} from "react";
import type {ReactNode} from "react";
import {catalogTranslation, defineMessages, deskLocaleReady, deskLocales, fillDeskMessage, languageName, loadDeskLocale, pickDeskLocale, sourceLocale} from "./desk-language-packs";
import type {DeskLocale} from "./desk-language-packs";

export type {DeskLocale} from "./desk-language-packs";
const preferenceKey = "pressprout.desk.language";

const languageMessages = defineMessages("desk-language", [
  "Pressprout Admin",
  "Interface language",
  "Browser default",
  "Loading {language}…",
  "Could not load {language}.",
  "Retry",
]);

function browserLocale(): DeskLocale {
  return pickDeskLocale(navigator.languages.length ? navigator.languages : [navigator.language]) ?? sourceLocale;
}

// The preference belongs to this browser and admin origin. An unavailable
// storage area must still allow a translator to switch languages for this tab.
function storedLocale(): DeskLocale | null {
  try {
    const value = localStorage.getItem(preferenceKey);
    return value ? pickDeskLocale([value]) ?? null : null;
  } catch {
    return null;
  }
}

/** The language the desk opens in; main.tsx loads its catalogs before the first render. */
export function initialDeskLocale(): DeskLocale {
  return storedLocale() ?? browserLocale();
}

type DeskLanguage = {
  locale: DeskLocale;
  preference: DeskLocale | null;
  loading?: DeskLocale;
  failed?: DeskLocale;
  retry?: () => void;
  setLocale: (locale: DeskLocale | null) => void;
};

const LanguageContext = createContext<DeskLanguage>({locale: sourceLocale, preference: null, setLocale: () => {}});

export function DeskLanguageProvider({children}: {children: ReactNode}) {
  const [preference, setPreference] = useState(storedLocale);
  const [detected, setDetected] = useState(browserLocale);
  const [shown, setShown] = useState<DeskLocale>(sourceLocale);
  const [, loaded] = useReducer((count: number) => count + 1, 0);
  const [failure, setFailure] = useState<DeskLocale>();
  const [attempt, retry] = useReducer((count: number) => count + 1, 0);
  const wanted = preference ?? detected;
  const ready = deskLocaleReady(wanted);
  // Keep the last complete language on screen while another one's catalogs load.
  const locale = ready ? wanted : shown;

  useEffect(() => {
    setFailure(undefined);
    if (ready) { setShown(wanted); return; }
    let live = true;
    loadDeskLocale(wanted).then(() => { if (live) loaded(); }, () => { if (live) setFailure(wanted); });
    return () => { live = false; };
  }, [wanted, ready, attempt]);

  useLayoutEffect(() => {
    document.documentElement.lang = locale;
    document.documentElement.dir = ["Arab", "Hebr"].includes(new Intl.Locale(locale).maximize().script ?? "") ? "rtl" : "ltr";
    document.title = translateMessage(locale, languageMessages, "Pressprout Admin");
  }, [locale]);

  useEffect(() => {
    const syncBrowser = () => setDetected(browserLocale());
    const syncPreference = (event: StorageEvent) => {
      if (event.key !== preferenceKey && event.key !== null) return;
      try {
        if (event.storageArea === localStorage) setPreference(storedLocale());
      } catch { /* Keep the tab's preference when the browser blocks storage. */ }
    };
    window.addEventListener("languagechange", syncBrowser);
    window.addEventListener("storage", syncPreference);
    return () => {
      window.removeEventListener("languagechange", syncBrowser);
      window.removeEventListener("storage", syncPreference);
    };
  }, []);

  const setLocale = (value: DeskLocale | null) => {
    setPreference(value);
    try {
      if (value) localStorage.setItem(preferenceKey, value);
      else localStorage.removeItem(preferenceKey);
    } catch { /* The current tab still honors the selection. */ }
  };
  const failed = !ready && failure === wanted ? wanted : undefined;
  return <LanguageContext.Provider value={{locale, preference, setLocale, failed, retry, loading: !ready && !failed ? wanted : undefined}}>{children}</LanguageContext.Provider>;
}

export function useDeskLanguage() { return useContext(LanguageContext); }

/** The document title of the desk in a language. */
export function deskTitle(locale: DeskLocale) {
  return translateMessage(locale, languageMessages, "Pressprout Admin");
}

/**
 * Names the browser tab after what a screen shows ("Редагувати сторінку: Features ‹ …") instead of the
 * screen's menu name. The workspace titles a screen as it opens; this runs after it.
 */
export function useDocumentTitle(title: string | undefined) {
  const {locale} = useDeskLanguage();
  useEffect(() => {
    if (!title) return;
    const timer = window.setTimeout(() => { document.title = `${title} ‹ ${deskTitle(locale)}`; });
    return () => window.clearTimeout(timer);
  }, [title, locale]);
}

type MessageCatalog = Readonly<Record<string, string>>;
type MessageValues = Readonly<Record<string, string | number>>;

/** A message in the given locale: its catalog's translation along the fallback chain, or the English key. */
export function translateMessage<C extends MessageCatalog>(locale: DeskLocale, catalog: C, key: Extract<keyof C, string>, values?: MessageValues): string {
  return fillDeskMessage(catalogTranslation(locale, catalog, key) ?? key, values);
}

// Using the English source as the key keeps partial module translations typed
// and lets components mounted outside the desk render in their source language.
export function useMessages<C extends MessageCatalog>(catalog: C) {
  const {locale} = useDeskLanguage();
  return useCallback((key: Extract<keyof C, string>, values?: MessageValues) => translateMessage(locale, catalog, key, values), [locale, catalog]);
}

export function DeskLanguageSelect() {
  const {locale, preference, setLocale, failed, retry, loading} = useDeskLanguage();
  const choice = useRef<HTMLSelectElement>(null);
  const t = useMessages(languageMessages);
  const id = useId();
  return <div className="ps-desk-language" data-desk-language-control>
    <label htmlFor={id}>{t("Interface language")}</label>
    <select ref={choice} id={id} value={failed ? locale : preference ?? "auto"} onChange={event => {
      setLocale(pickDeskLocale([event.currentTarget.value]) ?? null);
    }}>
      <option value="auto">{t("Browser default")}</option>
      {deskLocales.map(language=><option key={language} value={language} lang={language}>{languageName(language)}</option>)}
    </select>
    {loading && <span role="status">{t("Loading {language}…", {language: languageName(loading)})}</span>}
    {failed && <span role="alert">
      {t("Could not load {language}.", {language: languageName(failed)})}{" "}
      <button type="button" className="rc-button" onClick={() => { choice.current?.focus(); retry?.(); }}>{t("Retry")}</button>
    </span>}
  </div>;
}
