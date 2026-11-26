import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {Article, ArticleSummary} from "./api";

interface Edition {edition_id: string; created_at: string; schema_version: number;}

export function Translations({article, editableAcrossLocales, disabled, open, create, adopted}: {
  article: Article; editableAcrossLocales: boolean; disabled: boolean;
  open: (id: string) => void; create: () => void; adopted: (value: Article) => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const [siblings, setSiblings] = useState<ArticleSummary[]>([]);
  const [editions, setEditions] = useState<Edition[]>([]);
  const [next, setNext] = useState("");
  const [choice, setChoice] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const base = `/content/${article.content_id}`;
  useEffect(() => {
    if (!expanded) return;
    let active = true;
    setLoading(true); setError(""); setNext(""); setEditions([]); setSiblings([]);
    // Group navigation only reads sibling labels permitted by the grant.
    // Shared editions can span private drafts in other locales.
    const list = api<{items: ArticleSummary[]; next?: string}>(base+"/translations");
    const versions = editableAcrossLocales ? api<{items: Edition[]}>(base+"/shared-editions") : Promise.resolve({items: []});
    Promise.all([list, versions]).then(([page, history]) => {
      if (!active) return;
      setSiblings(page.items); setNext(page.next ?? ""); setEditions(history.items);
      setChoice("");
    }, e => {if (active) setError(errorText(e));}).finally(() => {if (active) setLoading(false);});
    return () => {active=false;};
  }, [base, article.version, expanded, editableAcrossLocales]);

  async function more() {
    setLoading(true); setError("");
    try {
      const page = await api<{items: ArticleSummary[]; next?: string}>(base+"/translations?after="+encodeURIComponent(next));
      setSiblings(previous => [...previous, ...page.items]); setNext(page.next ?? "");
    } catch (e) { setError(errorText(e)); }
    finally { setLoading(false); }
  }
  async function adopt() {
    setLoading(true); setError("");
    try { adopted(await api<Article>(base+"/shared-editions", "POST", {edition_id:choice}, article.version)); }
    catch (e) { setError(errorText(e)); }
    finally { setLoading(false); }
  }
  return <details onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>Translations</summary>
    {error && <p role="alert" className="ps-notice">{error}</p>}
    {loading && <p role="status">Loading translations…</p>}
    {siblings.length > 0 && <ul>{siblings.map(item => <li key={item.content_id}>
      <button type="button" disabled={disabled} onClick={()=>open(item.content_id)}>{item.title} · {item.locale}</button>
    </li>)}</ul>}
    {!loading && !error && !siblings.length && <p>No other translations visible.</p>}
    {next && <button type="button" disabled={loading} onClick={()=>void more()}>More translations</button>}
    {editableAcrossLocales && <button type="button" disabled={disabled} onClick={create}>Create translation</button>}
    {editions.some(e => e.edition_id !== article.shared_edition_id) && <div>
      <label>Shared field edition<select value={choice} onChange={event=>setChoice(event.target.value)} disabled={disabled || loading}>
        <option value="">Select an edition</option>{editions.filter(e=>e.edition_id!==article.shared_edition_id).map(e=>
          <option key={e.edition_id} value={e.edition_id}>{new Date(e.created_at).toLocaleString()} · {e.edition_id.slice(0,8)}</option>)}
      </select></label>
      <button type="button" disabled={!choice || disabled || loading} onClick={()=>void adopt()}>Adopt in this draft</button>
    </div>}
  </details>;
}
