import {useState} from "react";
import {api, APIError, errorText, parseJSON, writeJSON} from "./api";
import type {Article, ContentType} from "./api";
import {TransferMappingFields} from "./transfer-mappings";
import type {TransferDependency, TransferMappings} from "./transfer-mappings";

interface Selection {content_id: string; revision: string; base_revision: string;}
interface Entry {content_id: string; revision: number; type_key: string; locale: string; document: {title: string};}
interface Artifact {format: string; version: number; entries: Entry[];}
interface Target {source_content_id: string; type_id: string; content_id?: string; locale: string; path?: string; choices?: Record<string, string>; mappings?: TransferMappings;}
interface Change {path: string; source_changed: boolean; local_changed: boolean; resolution: string;}
interface PlanItem {
  source_content_id: string; content_id: string; action: string; current_revision?: number;
  changes?: Change[]; conflicts?: string[]; local_override_paths?: string[];
  dependencies?: TransferDependency[];
}
interface Plan {fingerprint: string; entries: PlanItem[];}
interface Receipt {entries: {source_content_id: string; content_id: string; revision: number}[];}
interface Link {source_revision: number; content_version: number; local_override_paths?: string[]; detached: boolean; can_detach: boolean;}

const emptySelection = (): Selection => ({content_id: "", revision: "", base_revision: ""});
const packageLimit = 16 << 20;

function openPackage(raw: string): Artifact {
  const value = parseJSON(raw) as Artifact | null;
  if (!value || value.format !== "pressprout.content" || ![1, 2].includes(value.version) ||
    !Array.isArray(value.entries) || value.entries.length < 1 || value.entries.length > 32 ||
    value.entries.some(entry => !entry || typeof entry.content_id !== "string" || typeof entry.locale !== "string" ||
      typeof entry.type_key !== "string" || !Number.isSafeInteger(entry.revision) || typeof entry.document?.title !== "string")) {
    throw new Error("Choose a supported Pressprout content package.");
  }
  if (new Set(value.entries.map(entry => entry.content_id)).size !== value.entries.length) {
    throw new Error("The package repeats a source article.");
  }
  return value;
}

function downloadPackage(artifact: Artifact) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([writeJSON(artifact)], {type: "application/json"}));
  link.download = "pressprout-content.json";
  link.click();
  const url = link.href;
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function ContentPromotionDesk({types, onOpen}: {types: ContentType[]; onOpen: (id: string) => void;}) {
  const [selections, setSelections] = useState<Selection[]>([emptySelection()]);
  const [artifact, setArtifact] = useState<Artifact>();
  const [targets, setTargets] = useState<Target[]>([]);
  const [plan, setPlan] = useState<Plan>();
  const [requestID, setRequestID] = useState("");
  const [receipt, setReceipt] = useState<Receipt>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  const run = async (work: () => Promise<void>) => {
    setBusy(true); setProblem("");
    try { await work(); } catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const updateSelection = (index: number, delta: Partial<Selection>) =>
    setSelections(rows => rows.map((row, i) => i === index ? {...row, ...delta} : row));
  const updateTarget = (index: number, delta: Partial<Target>) => {
    setTargets(rows => rows.map((row, i) => i === index ? {...row, ...delta} : row));
    setRequestID(""); setReceipt(undefined);
  };
  const exportPackage = async () => {
    const chosen = selections.map(row => ({content_id: row.content_id, revision: Number(row.revision),
      ...(row.base_revision ? {base_revision: Number(row.base_revision)} : {})}));
    downloadPackage(await api<Artifact>("/content-packages/export", "POST", {selections: chosen}));
  };
  const choose = async (file?: File) => {
    setArtifact(undefined); setPlan(undefined); setReceipt(undefined); setRequestID("");
    if (!file) return;
    if (file.size > packageLimit) throw new Error("The content package exceeds 16 MiB.");
    const input = openPackage(await file.text());
    setArtifact(input);
    setTargets(input.entries.map(entry => {
      const matching = types.filter(type => type.key === entry.type_key);
      return {source_content_id: entry.content_id, locale: entry.locale, type_id: matching.length === 1 ? matching[0].type_id : ""};
    }));
  };
  const payload = () => ({package: artifact, targets: targets.map(row => ({
    ...row, content_id: row.content_id || undefined, path: row.path || undefined,
  }))});
  const preview = async () => {
    setRequestID(""); setReceipt(undefined);
    setPlan(await api<Plan>("/content-packages/preview", "POST", payload()));
    setRequestID(crypto.randomUUID());
  };
  const apply = async () => {
    if (!plan || !requestID) return;
    try {
      setReceipt(await api<Receipt>("/content-packages/apply", "POST", {...payload(), request_id: requestID, expected_plan: plan.fingerprint}));
    } catch (error) {
      if (error instanceof APIError && (error.status === 412 || error.status === 409)) setRequestID("");
      throw error;
    }
  };

  return <main className="ps-main ps-content-packages" id="main">
    <div className="ps-page-heading"><div><h1>Content packages</h1>
      <p className="ps-muted">Move selected article revisions between installations. Review destination changes before applying drafts.</p>
    </div></div>
    {problem && <p className="ps-notice" role="alert">{problem}</p>}
    <div className="ps-package-workspace">
    <form className="ps-panel ps-package-export" onSubmit={event => { event.preventDefault(); void run(exportPackage); }}>
      <h2>Export selected revisions</h2>
      <p className="ps-muted">Choose up to 32 saved revisions. Include a base revision when the destination should compare later source changes.</p>
      {selections.map((row, index) => <fieldset className="ps-package-selection" key={index} disabled={busy}>
        <legend>Revision selection {index + 1}</legend>
        <div className="ps-package-fields">
        <label className="ps-package-id">Source article ID<input required value={row.content_id} onChange={event => updateSelection(index, {content_id: event.target.value})}/></label>
        <label className="ps-package-revision">Source revision<input required type="number" min={1} value={row.revision} onChange={event => updateSelection(index, {revision: event.target.value})}/></label>
        <label className="ps-package-revision">Base revision (optional)<input type="number" min={1} value={row.base_revision} onChange={event => updateSelection(index, {base_revision: event.target.value})}/></label>
        </div>
        {selections.length > 1 && <button type="button" onClick={() => setSelections(rows => rows.filter((_, i) => i !== index))}>Remove selection</button>}
      </fieldset>)}
      <div className="ps-actions">
        <button type="button" disabled={busy || selections.length >= 32} onClick={() => setSelections(rows => [...rows, emptySelection()])}>Add revision</button>
        <button className="btn btn-primary" type="submit" disabled={busy}>Download package</button>
      </div>
    </form>
    <section className="ps-panel ps-package-import" aria-label="Review destination changes">
      <h2>Review destination changes</h2>
      <p className="ps-muted">Open a content package, choose destinations, then preview the changes. Applying a package creates or updates drafts.</p>
      <label className="ps-package-file">Open package<input type="file" accept=".json,application/json" disabled={busy}
        onChange={event => { const file = event.target.files?.[0]; void run(() => choose(file)); }}/></label>
      {artifact && <form onSubmit={event => { event.preventDefault(); void run(preview); }}>
        {targets.map((target, index) => {
          const entry = artifact.entries[index];
          const item = plan?.entries.find(candidate => candidate.source_content_id === entry.content_id);
          return <fieldset className="ps-package-target" key={entry.content_id} disabled={busy}>
            <legend>{entry.document.title} · Revision {entry.revision}</legend>
            <div className="ps-package-fields">
            <label>Destination type<select required value={target.type_id} onChange={event => updateTarget(index, {type_id: event.target.value})}>
              <option value="">Choose a content type</option>
              {types.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
            </select></label>
            <label className="ps-package-locale">Destination locale<input required value={target.locale} onChange={event => updateTarget(index, {locale: event.target.value})}/></label>
            <label className="ps-package-id">Existing article ID (optional)<input value={target.content_id ?? ""} onChange={event => updateTarget(index, {content_id: event.target.value})}/></label>
            <label>Proposed public path (optional)<input value={target.path ?? ""} onChange={event => updateTarget(index, {path: event.target.value})}/></label>
            </div>
            {item && <section className="ps-package-preview" aria-label={`Changes for ${entry.document.title}`}>
              <p className="ps-package-outcome">{item.action || "Review needed"}{item.current_revision ? ` · Destination revision ${item.current_revision}` : ""}</p>
              <TransferMappingFields dependencies={item.dependencies} mappings={target.mappings} scope={entry.content_id} locale={target.locale} disabled={busy}
                onChange={mappings => updateTarget(index, {mappings})}/>
              {item.conflicts?.map(conflict => <p key={conflict} role="alert">{conflict}</p>)}
              {item.changes?.map(change => <div className="ps-package-change" key={change.path}>
                <p>{change.path} · {[change.source_changed && "Source changed", change.local_changed && "Local changed", change.resolution].filter(Boolean).join(" · ")}</p>
                {change.source_changed && <label>Choice for {change.path}
                  <select value={target.choices?.[change.path] ?? ""} onChange={event => {
                    const choices = {...target.choices};
                    if (event.target.value) choices[change.path] = event.target.value;
                    else delete choices[change.path];
                    updateTarget(index, {choices});
                  }}>
                    <option value="">Use preview rules</option>
                    <option value="local">Keep local</option>
                    <option value="source">Accept source</option>
                  </select>
                </label>}
              </div>)}
            </section>}
          </fieldset>;
        })}
        <div className="ps-actions">
          <button className="btn btn-primary" type="submit" disabled={busy}>Preview package</button>
          {plan && !receipt && <button type="button" disabled={busy || !requestID || plan.entries.some(item => item.conflicts?.length)}
            onClick={() => void run(apply)}>Apply drafts</button>}
        </div>
      </form>}
      {receipt && <div className="ps-notice ps-success ps-package-receipt" role="status">
        <p>Package applied to drafts.</p>
        {receipt.entries.map(entry => <button key={entry.content_id} type="button" onClick={() => onOpen(entry.content_id)}>Open draft revision {entry.revision}</button>)}
      </div>}
    </section>
    </div>
  </main>;
}

export function ArticlePromotionLink({article, disabled}: {article: Article; disabled: boolean;}) {
  const [link, setLink] = useState<Link | null>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const endpoint = `/content/${article.content_id}/promotion-link`;
  const load = async () => {
    setProblem("");
    try { setLink(await api<Link>(endpoint)); }
    catch (error) {
      if (error instanceof APIError && error.status === 404) setLink(null);
      else setProblem(errorText(error));
    }
  };
  const detach = async () => {
    if (!link || !window.confirm("Detach this edition from future source updates?")) return;
    setBusy(true); setProblem("");
    try { setLink(await api<Link>(endpoint, "DELETE", {expected_version: article.version, expected_source_revision: link.source_revision})); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  return <details onToggle={event => { if (event.currentTarget.open) void load(); }}>
    <summary>Source edition</summary>
    {problem && <p role="alert">{problem}</p>}
    {link === null && <p>No source edition is linked.</p>}
    {link && <>
      <p>{link.detached ? "Detached" : "Linked"} · Accepted source revision {link.source_revision}</p>
      {(link.local_override_paths?.length ?? 0) > 0 && <ul>{link.local_override_paths?.map(path => <li key={path}>Kept local · {path}</li>)}</ul>}
      {link.can_detach && <button type="button" disabled={disabled || busy} onClick={() => void detach()}>Detach edition</button>}
    </>}
  </details>;
}

