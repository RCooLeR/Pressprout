import {createContext, useCallback, useContext, useEffect, useId, useLayoutEffect, useState} from "react";
import type {ReactNode} from "react";
import {deskLanguagePacks, deskLocales, fillDeskMessage, pickDeskLocale} from "./desk-language-packs";
import type {DeskLocale} from "./desk-language-packs";

export type {DeskLocale} from "./desk-language-packs";
const preferenceKey = "pressprout.desk.language";

function browserLocale(): DeskLocale {
  return pickDeskLocale(navigator.languages.length ? navigator.languages : [navigator.language]) ?? "en";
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

type DeskLanguage = {
  locale: DeskLocale;
  preference: DeskLocale | null;
  setLocale: (locale: DeskLocale | null) => void;
};

const LanguageContext = createContext<DeskLanguage>({locale: "en", preference: null, setLocale: () => {}});

export function DeskLanguageProvider({children}: {children: ReactNode}) {
  const [preference, setPreference] = useState(storedLocale);
  const [detected, setDetected] = useState(browserLocale);
  const locale = preference ?? detected;

  useLayoutEffect(() => {
    document.documentElement.lang = locale;
    document.title = deskLanguagePacks[locale].title;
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

type MessageCatalog = Readonly<Record<string, string>>;
type MessageValues = Readonly<Record<string, string | number>>;
export function translateMessage<C extends MessageCatalog>(locale: DeskLocale, catalog: C, key: Extract<keyof C, string>, values?: MessageValues): string {
  const pack = deskLanguagePacks[locale];
  const messages = "messages" in pack ? pack.messages : undefined;
  const template = locale === "uk" ? catalog[key] : messages && Object.hasOwn(messages,key) ? messages[key] : key;
  return fillDeskMessage(template,values);
}

// Using the English source as the key keeps partial module translations typed
// and lets components mounted outside the desk render in their source language.
export function useMessages<C extends MessageCatalog>(catalog: C) {
  const {locale} = useDeskLanguage();
  return useCallback((key: Extract<keyof C, string>, values?: MessageValues) => translateMessage(locale, catalog, key, values), [locale, catalog]);
}

export function DeskLanguageSelect() {
  const {locale, preference, setLocale} = useDeskLanguage();
  const id = useId();
  const pack = deskLanguagePacks[locale];
  const coverage = "coverage" in pack ? pack.coverage : undefined;
  return <div className="ps-desk-language" data-desk-language-control>
    <label htmlFor={id}>{pack.languageLabel}</label>
    <select id={id} aria-describedby={coverage ? id+"-coverage" : undefined} value={preference ?? "auto"} onChange={event => {
      setLocale(pickDeskLocale([event.currentTarget.value]) ?? null);
    }}>
      <option value="auto">{pack.auto}</option>
      {deskLocales.map(language=><option key={language} value={language} lang={language}>{deskLanguagePacks[language].name}</option>)}
    </select>
    {coverage && <small id={id+"-coverage"} className="ps-muted">{coverage}</small>}
  </div>;
}
