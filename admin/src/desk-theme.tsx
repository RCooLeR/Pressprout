import {createContext, useContext, useEffect, useLayoutEffect, useState} from "react";
import type {ReactNode} from "react";
import {useMessages} from "./desk-language";
import {DeskIcon} from "./desk-icons";
import {deskShellMessages} from "./desk-shell-messages";

export type DeskTheme = "light" | "dark";
const preferenceKey = "pressprout.desk.theme";
const darkQuery = "(prefers-color-scheme: dark)";

function systemTheme(): DeskTheme {
  return typeof window.matchMedia === "function" && window.matchMedia(darkQuery).matches ? "dark" : "light";
}

// The choice belongs to this browser and admin origin, like the interface
// language. Without a stored choice the desk follows the operating system.
function storedTheme(): DeskTheme | null {
  try {
    const value = localStorage.getItem(preferenceKey);
    return value === "light" || value === "dark" ? value : null;
  } catch {
    return null;
  }
}

type DeskThemeState = {theme: DeskTheme; setTheme: (theme: DeskTheme) => void};

const ThemeContext = createContext<DeskThemeState>({theme: "light", setTheme: () => {}});

export function DeskThemeProvider({children}: {children: ReactNode}) {
  const [preference, setPreference] = useState(storedTheme);
  const [system, setSystem] = useState(systemTheme);
  const theme = preference ?? system;

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme;
    document.documentElement.dataset.bsTheme = theme;
  }, [theme]);

  useEffect(() => {
    const media = typeof window.matchMedia === "function" ? window.matchMedia(darkQuery) : null;
    const syncSystem = () => setSystem(systemTheme());
    const syncPreference = (event: StorageEvent) => {
      if (event.key !== preferenceKey && event.key !== null) return;
      try {
        if (event.storageArea === localStorage) setPreference(storedTheme());
      } catch { /* Keep the tab's choice when the browser blocks storage. */ }
    };
    media?.addEventListener("change", syncSystem);
    window.addEventListener("storage", syncPreference);
    return () => {
      media?.removeEventListener("change", syncSystem);
      window.removeEventListener("storage", syncPreference);
    };
  }, []);

  const setTheme = (value: DeskTheme) => {
    setPreference(value);
    try { localStorage.setItem(preferenceKey, value); }
    catch { /* The current tab still honors the selection. */ }
  };
  return <ThemeContext.Provider value={{theme, setTheme}}>{children}</ThemeContext.Provider>;
}

export function useDeskTheme() { return useContext(ThemeContext); }

export function DeskThemeToggle() {
  const {theme, setTheme} = useDeskTheme();
  const t = useMessages(deskShellMessages);
  const next: DeskTheme = theme === "dark" ? "light" : "dark";
  const label = t(next === "dark" ? "Switch to dark theme" : "Switch to light theme");
  return <button className="ps-icon-button" type="button" aria-label={label} title={label} onClick={() => setTheme(next)}>
    <DeskIcon name={theme === "dark" ? "sun" : "moon"}/>
  </button>;
}
