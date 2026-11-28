import {useEffect, useId, useRef, useState} from "react";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {searchDestinations} from "./redirects-api";
import type {Destination} from "./redirects-api";
import {toolsMessages} from "./tools-messages";

// Searches the public articles a redirect can lead to and hands back the chosen one.
export function DestinationSearch({label, onSelect, onCancel, autoFocus}: {
  label: string; onSelect: (destination: Destination) => void; onCancel?: () => void; autoFocus?: boolean;
}) {
  const t = useMessages(toolsMessages);
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const active = useRef<AbortController | null>(null);
  const [term, setTerm] = useState("");
  const [applied, setApplied] = useState("");
  const [results, setResults] = useState<{items: Destination[]; next?: string}>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  useEffect(() => { if (autoFocus) input.current?.focus(); }, [autoFocus]);
  useEffect(() => () => active.current?.abort(), []);

  async function search(query: string, after?: string) {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    setProblem("");
    if (!after) { setResults(undefined); setApplied(query); }
    try {
      const page = await searchDestinations(query, after, controller.signal);
      if (!controller.signal.aborted) setResults(previous => after && previous ? {items: [...previous.items, ...page.items], next: page.next} : page);
    } catch (error) {
      if (!controller.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <div className="ps-destination-search" role="group" aria-label={label}>
    <div className="ps-inline-controls">
      <label htmlFor={id}>{t("Search articles")}</label>
      <input ref={input} id={id} type="search" className="form-control" value={term} maxLength={256} onChange={event => setTerm(event.target.value)}
        onKeyDown={event => { if (event.key === "Enter" && !event.nativeEvent.isComposing) { event.preventDefault(); void search(term.trim()); } }}/>
      <button type="button" className="rc-button" disabled={busy} onClick={() => void search(term.trim())}>{t("Search")}</button>
      {onCancel && <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>}
    </div>
    {busy && <p role="status">{t("Searching articles…")}</p>}
    {problem && <p role="alert" className="rc-form-error">{t("Could not search articles.")} <span lang="en">{problem}</span></p>}
    {results && (results.items.length === 0 ? <p role="status">{t("No matching public articles.")}</p> :
      <ul className="ps-destination-results">{results.items.map(item => <li key={item.content_id}>
        <button type="button" className="rc-button" onClick={() => onSelect(item)}>{t("Select {title} ({locale})", {title: item.title, locale: item.locale})}</button>
        {item.path && <code lang="en">{item.path}</code>}
      </li>)}</ul>)}
    {results?.next && <button type="button" className="rc-button" disabled={busy} onClick={() => void search(applied, results.next)}>{t("More articles")}</button>}
  </div>;
}
