import {useCallback, useEffect, useMemo, useState} from "react";
import {errorText} from "../../api";
import {loadSiteLanguages, loadTerms, loadTranslations} from "./term-api";
import type {SiteLanguages, Term} from "./term-api";

/** The languages readers can choose, from the reading settings. */
export function useSiteLanguages(gardenKey?: string) {
  const [languages, setLanguages] = useState<SiteLanguages>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    loadSiteLanguages(request.signal, gardenKey).then(setLanguages, error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [attempt, gardenKey]);
  const retry = useCallback(() => setAttempt(previous => previous + 1), []);
  return {languages, problem, retry};
}

export interface TermLibrary {
  /** Every term of the taxonomy in a language; undefined until that language has loaded. */
  terms: (locale: string) => Term[] | undefined;
  /** Each term once, from every loaded language: the hierarchy is shared by all of them. */
  all: readonly Term[];
  pending: boolean;
  problem: string;
  reload: () => void;
}

/** One taxonomy's terms in each of the given languages, loaded together. */
export function useTermLibrary(kind: string, locales: readonly string[], gardenKey?: string): TermLibrary {
  const key = locales.join(" ");
  const [byLocale, setByLocale] = useState<ReadonlyMap<string, Term[]>>(() => new Map());
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!key) return;
    const request = new AbortController();
    setPending(true);
    setProblem("");
    Promise.all(key.split(" ").map(async locale => [locale, await loadTerms(kind, locale, request.signal, gardenKey)] as const))
      .then(entries => { if (!request.signal.aborted) setByLocale(new Map(entries)); },
        error => { if (!request.signal.aborted) setProblem(errorText(error)); })
      .finally(() => { if (!request.signal.aborted) setPending(false); });
    return () => request.abort();
  }, [kind, key, revision, gardenKey]);
  const reload = useCallback(() => setRevision(previous => previous + 1), []);
  const all = useMemo(() => {
    const seen = new Map<string, Term>();
    for (const terms of byLocale.values()) for (const term of terms) if (!seen.has(term.term_id)) seen.set(term.term_id, term);
    return [...seen.values()];
  }, [byLocale]);
  const terms = useCallback((locale: string) => byLocale.get(locale), [byLocale]);
  return {terms, all, pending, problem, reload};
}

/** Every localization of one term; missing is true once the API says the term does not exist. */
export function useTermTranslations(termID: string, revision: number) {
  const [translations, setTranslations] = useState<Term[]>();
  const [missing, setMissing] = useState(false);
  const [problem, setProblem] = useState("");
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    setMissing(false);
    loadTranslations(termID, request.signal).then(items => { if (!request.signal.aborted) setTranslations(items); }, error => {
      if (request.signal.aborted) return;
      if (error instanceof Error && "status" in error && (error as {status: number}).status === 404) {
        setTranslations([]);
        setMissing(true);
      } else setProblem(errorText(error));
    });
    return () => request.abort();
  }, [termID, revision]);
  return {translations, missing, problem};
}
