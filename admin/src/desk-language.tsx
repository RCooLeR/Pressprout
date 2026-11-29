import {createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useReducer, useState} from "react";
import type {ReactNode} from "react";
import {catalogTranslation, defineMessages, deskLocaleReady, deskLocales, fillDeskMessage, languageName, loadDeskLocale, pickDeskLocale, sourceLocale} from "./desk-language-packs";
import type {DeskLocale} from "./desk-language-packs";

export type {DeskLocale} from "./desk-language-packs";
const preferenceKey = "pressprout.desk.language";

// A catalog translates the last message only while its language covers part of the desk.
const coverageNote = "Sign-in, navigation and basic editing are available in this language. Other tools may show English text.";
const languageMessages = defineMessages("desk-language", [
  "Pressprout Admin",
  "Interface language",
  "Browser default",
  "Sign-in, navigation and basic editing are available in this language. Other tools may show English text.",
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
  setLocale: (locale: DeskLocale | null) => void;
};

const LanguageContext = createContext<DeskLanguage>({locale: sourceLocale, preference: null, setLocale: () => {}});

export function DeskLanguageProvider({children}: {children: ReactNode}) {
  const [preference, setPreference] = useState(storedLocale);
  const [detected, setDetected] = useState(browserLocale);
  const [shown, setShown] = useState<DeskLocale>(sourceLocale);
  const [, loaded] = useReducer((count: number) => count + 1, 0);
  const wanted = preference ?? detected;
  const ready = deskLocaleReady(wanted);
  // Keep the last complete language on screen while another one's catalogs load.
  const locale = ready ? wanted : shown;

  useEffect(() => {
    if (ready) { setShown(wanted); return; }
    let live = true;
    loadDeskLocale(wanted).then(() => { if (live) loaded(); }, () => { /* Stay in the language on screen. */ });
    return () => { live = false; };
  }, [wanted, ready]);

  useLayoutEffect(() => {
    document.documentElement.lang = locale;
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
  return <LanguageContext.Provider value={{locale, preference, setLocale}}>{children}</LanguageContext.Provider>;
}

export function useDeskLanguage() { return useContext(LanguageContext); }

/** The document title of the desk in a language. */
export function deskTitle(locale: DeskLocale) {
  return translateMessage(locale, languageMessages, "Pressprout Admin");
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
  const {locale, preference, setLocale} = useDeskLanguage();
  const t = useMessages(languageMessages);
  const id = useId();
  const coverage = catalogTranslation(locale, languageMessages, coverageNote);
  return <div className="ps-desk-language" data-desk-language-control>
    <label htmlFor={id}>{t("Interface language")}</label>
    <select id={id} aria-describedby={coverage ? id+"-coverage" : undefined} value={preference ?? "auto"} onChange={event => {
      setLocale(pickDeskLocale([event.currentTarget.value]) ?? null);
    }}>
      <option value="auto">{t("Browser default")}</option>
      {deskLocales.map(language=><option key={language} value={language} lang={language}>{languageName(language)}</option>)}
    </select>
    {coverage && <small id={id+"-coverage"} className="ps-muted">{coverage}</small>}
  </div>;
}
