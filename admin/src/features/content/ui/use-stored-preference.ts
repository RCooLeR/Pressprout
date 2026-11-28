import {useCallback, useState} from "react";

// A screen preference kept in this browser (Screen options: columns, items per page), like the
// menu's folded state. Storage can be unavailable or full; the preference then lasts for the visit.
// Extraction candidate for @rcooler/react-admin beside ScreenOptions.

function readStored(key: string): string | null {
  try { return window.localStorage.getItem(key); }
  catch { return null; }
}

export function useStoredPreference<T>(key: string, parse: (raw: string | null) => T, serialize: (value: T) => string): [T, (value: T) => void] {
  const [value, setValue] = useState<T>(() => parse(readStored(key)));
  const update = useCallback((next: T) => {
    setValue(next);
    try { window.localStorage.setItem(key, serialize(next)); }
    catch { /* The preference applies to this visit only. */ }
  }, [key, serialize]);
  return [value, update];
}
