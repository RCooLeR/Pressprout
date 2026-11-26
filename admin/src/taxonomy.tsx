import {useEffect, useState} from "react";
import {api, errorText} from "./api";

interface Term {
  term_id: string;
  kind: "category" | "tag";
  label: string;
}

interface TermPage {items: Term[]; next?: string;}

export function TaxonomySelector({locale, value, disabled, change, kind: selectionKind}: {
  locale: string; value: string; disabled: boolean; change: (value: string) => void; kind?: Term["kind"];
}) {
  const [expanded, setExpanded] = useState(false);
  const [page, setPage] = useState<TermPage>({items: []});
  const [loading, setLoading] = useState(false);
  const [problem, setProblem] = useState("");
  const selected = new Set(value ? value.split(",") : []);
  const source = `/taxonomy/terms?locale=${encodeURIComponent(locale)}${selectionKind ? `&kind=${selectionKind}` : ""}`;

  useEffect(() => {
    if (!expanded || !locale) return;
    let active = true;
    setPage({items: []}); setProblem(""); setLoading(true);
    api<TermPage>(source).then(result => {if (active) setPage(result);}, error => {
      if (active) setProblem(errorText(error));
    }).finally(() => {if (active) setLoading(false);});
    return () => {active = false;};
  }, [expanded, locale, source]);

  async function more() {
    if (!page.next) return;
    const cursor = page.next;
    setLoading(true); setProblem("");
    try {
      const older = await api<TermPage>(`${source}&after=${encodeURIComponent(cursor)}`);
      setPage(previous => previous.next === cursor ? {items: [...previous.items, ...older.items], next: older.next} : previous);
    } catch (error) { setProblem(errorText(error)); }
    finally { setLoading(false); }
  }

  return <details onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>{selectionKind ? `Choose ${selectionKind}` : "Categories and tags"}{selected.size > 0 ? ` (${selected.size})` : ""}</summary>
    {expanded && !locale && <p>Choose the article locale to see its terms.</p>}
    {expanded && locale && <>
      {problem && <p className="ps-notice" role="alert">{problem}</p>}
      {loading && <p role="status">Loading terms…</p>}
      {!loading && !problem && !page.items.length && <p>No terms in this locale.</p>}
      {(["category", "tag"] as const).map(kind => {
        const terms = page.items.filter(term => term.kind === kind);
        return terms.length > 0 && <fieldset key={kind} disabled={disabled}>
          <legend>{kind === "category" ? "Categories" : "Tags"}</legend>
          {terms.map(term => <label className="ps-checkbox" key={term.term_id}><input type="checkbox" checked={selected.has(term.term_id)} onChange={event => {
            if (event.target.checked && selectionKind) {change(term.term_id); return;}
            if (event.target.checked) selected.add(term.term_id);
            else selected.delete(term.term_id);
            change([...selected].sort().join(","));
          }} />{term.label}</label>)}
        </fieldset>;
      })}
      {page.next && <button type="button" disabled={loading} onClick={() => void more()}>More terms</button>}
    </>}
  </details>;
}
