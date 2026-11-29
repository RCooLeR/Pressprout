import {useEffect, useState} from "react";

// Loads one report for the current inputs, aborting the previous request when they change and
// when the screen closes. A later answer never replaces a newer one.

export interface ReportState<T> {
  data?: T;
  error?: unknown;
  pending: boolean;
  retry: () => void;
}

export function useReport<T>(load: (signal: AbortSignal) => Promise<T>, inputs: readonly unknown[]): ReportState<T> {
  const [state, setState] = useState<{data?: T; error?: unknown; pending: boolean}>({pending: true});
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(20_000)]);
    setState(previous => ({data: previous.data, pending: true}));
    load(signal).then(data => {
      if (!request.signal.aborted) setState({data, pending: false});
    }, error => {
      if (!request.signal.aborted) setState(previous => ({data: previous.data, error, pending: false}));
    });
    return () => request.abort();
    // The inputs name everything the load depends on.
  }, [...inputs, attempt]);
  return {...state, retry: () => setAttempt(value => value + 1)};
}
