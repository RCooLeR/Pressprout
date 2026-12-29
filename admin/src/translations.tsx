import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {Article, ArticleSummary} from "./api";
import {formatDeskDateTime} from "./desk-time";

const messages = defineMessages("translations", [
  "Translations",
  "Could not load translations.",
  "Loading translations…",
  "No other translations visible.",
  "More translations",
  "Create translation",
  "Shared field edition",
  "Select an edition",
  "Edition {number} · {date}",
  "Adopts the shared field values saved at this point across translations.",
  "Adopt in this draft"
]);

interface Edition {edition_id: string; created_at: string; schema_version: number;}

export function Translations({article, editableAcrossLocales, hasSharedFields = true, canCreate, disabled, open, create, adopt}: {
  article: Article; editableAcrossLocales: boolean; hasSharedFields?: boolean; canCreate: boolean; disabled: boolean;
  open: (id: string) => void; create: () => void; adopt: (editionID: string) => void;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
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
    const versions = editableAcrossLocales && hasSharedFields ? api<{items: Edition[]}>(base+"/shared-editions") : Promise.resolve({items: []});
    Promise.all([list, versions]).then(([page, history]) => {
      if (!active) return;
      setSiblings(page.items); setNext(page.next ?? ""); setEditions(history.items);
      setChoice("");
    }, e => {if (active) setError(errorText(e));}).finally(() => {if (active) setLoading(false);});
    return () => {active=false;};
  }, [base, article.version, expanded, editableAcrossLocales, hasSharedFields]);

  async function more() {
    setLoading(true); setError("");
    try {
      const page = await api<{items: ArticleSummary[]; next?: string}>(base+"/translations?after="+encodeURIComponent(next));
      setSiblings(previous => [...previous, ...page.items]); setNext(page.next ?? "");
    } catch (e) { setError(errorText(e)); }
    finally { setLoading(false); }
  }
  return <details onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>{t("Translations")}</summary>
    {error && <p role="alert" className="ps-notice">{t("Could not load translations.")} <span lang="en">{error}</span></p>}
    {loading && <p role="status">{t("Loading translations…")}</p>}
    {siblings.length > 0 && <ul>{siblings.map(item => <li key={item.content_id}>
      <button type="button" disabled={disabled} onClick={()=>open(item.content_id)}><bdi lang={item.locale}>{item.title}</bdi> · <bdi>{item.locale}</bdi></button>
    </li>)}</ul>}
    {!loading && !error && !siblings.length && <p>{t("No other translations visible.")}</p>}
    {next && <button type="button" disabled={loading} onClick={()=>void more()}>{t("More translations")}</button>}
    {editableAcrossLocales && <button type="button" disabled={disabled || !canCreate} onClick={create}>{t("Create translation")}</button>}
    {hasSharedFields && editions.some(e => e.edition_id !== article.shared_edition_id) && <div>
      <label>{t("Shared field edition")}<select value={choice} onChange={event=>setChoice(event.target.value)} disabled={disabled || loading}>
        <option value="">{t("Select an edition")}</option>{editions.filter(e=>e.edition_id!==article.shared_edition_id).map((e, index)=>
          <option key={e.edition_id} value={e.edition_id}>{t("Edition {number} · {date}", {number: String(index + 1), date: formatDeskDateTime(e.created_at, locale)})}</option>)}
      </select></label>
      <p className="ps-muted">{t("Adopts the shared field values saved at this point across translations.")}</p>
      <button type="button" disabled={!choice || disabled || loading} onClick={()=>adopt(choice)}>{t("Adopt in this draft")}</button>
    </div>}
  </details>;
}
