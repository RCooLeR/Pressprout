// Release details for the cards in view, read once per exact release and kept for the screen's
// lifetime. Releases are immutable, so a cached answer never goes stale.
import {useCallback, useEffect, useRef, useState} from "react";
import {errorText} from "../../api";
import type {ThemeDetails, ThemeRelease} from "./themes-api";
import {loadDetails} from "./themes-api";
import {releaseKey} from "./themes-catalog";

export type DetailsEntry = {details: ThemeDetails} | {problem: string};

export function useThemeDetails(wanted: readonly ThemeRelease[]) {
  const [entries, setEntries] = useState<ReadonlyMap<string, DetailsEntry>>(new Map());
  const requested = useRef(new Set<string>());
  const controller = useRef<AbortController>(null);
  const [attempt, setAttempt] = useState(0);
  const wantedKey = wanted.map(releaseKey).join("\n");

  useEffect(() => {
    controller.current ??= new AbortController();
    const signal = controller.current.signal;
    for (const release of wanted) {
      const key = releaseKey(release);
      if (requested.current.has(key)) continue;
      requested.current.add(key);
      loadDetails(release, signal).then(details => {
        if (!signal.aborted) setEntries(previous => new Map(previous).set(key, {details}));
      }, error => {
        if (!signal.aborted) setEntries(previous => new Map(previous).set(key, {problem: errorText(error)}));
      });
    }
    // wantedKey names the same releases as wanted.
  }, [wantedKey, attempt]);
  useEffect(() => () => {
    controller.current?.abort();
    controller.current = null;
    requested.current.clear();
  }, []);

  const retry = useCallback((release: ThemeRelease) => {
    const key = releaseKey(release);
    requested.current.delete(key);
    setEntries(previous => {
      const next = new Map(previous);
      next.delete(key);
      return next;
    });
    setAttempt(value => value + 1);
  }, []);
  const details = useCallback((release: ThemeRelease | undefined) => {
    const entry = release && entries.get(releaseKey(release));
    return entry && "details" in entry ? entry.details : undefined;
  }, [entries]);
  const problem = useCallback((release: ThemeRelease | undefined) => {
    const entry = release && entries.get(releaseKey(release));
    return entry && "problem" in entry ? entry.problem : undefined;
  }, [entries]);
  return {details, problem, retry};
}
