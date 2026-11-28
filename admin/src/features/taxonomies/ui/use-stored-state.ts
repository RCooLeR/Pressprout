import {useCallback, useState} from "react";

// Screen options remembered in the browser: the items per page and the hidden columns of a
// list. Storage may be unavailable (private windows, quotas); the value then lasts until the
// screen closes. Product-neutral: an extraction candidate for @rcooler/react-admin.

function readStored(key: string): string | null {
  try { return window.localStorage.getItem(key); } catch { return null; }
}

function writeStored(key: string, value: string) {
  try { window.localStorage.setItem(key, value); } catch { /* kept in memory only */ }
}

export function useStoredNumber(key: string, fallback: number, min: number, max: number): [number, (value: number) => void] {
  const [value, setValue] = useState(() => {
    const stored = Number(readStored(key));
    return Number.isInteger(stored) && stored >= min && stored <= max ? stored : fallback;
  });
  const update = useCallback((next: number) => {
    const clamped = Math.min(max, Math.max(min, Math.round(next)));
    setValue(clamped);
    writeStored(key, String(clamped));
  }, [key, min, max]);
  return [value, update];
}

export function useStoredSet(key: string): [ReadonlySet<string>, (value: ReadonlySet<string>) => void] {
  const [value, setValue] = useState<ReadonlySet<string>>(() => {
    try {
      const stored: unknown = JSON.parse(readStored(key) ?? "[]");
      return new Set(Array.isArray(stored) ? stored.filter((item): item is string => typeof item === "string") : []);
    } catch {
      return new Set();
    }
  });
  const update = useCallback((next: ReadonlySet<string>) => {
    setValue(next);
    writeStored(key, JSON.stringify([...next]));
  }, [key]);
  return [value, update];
}
