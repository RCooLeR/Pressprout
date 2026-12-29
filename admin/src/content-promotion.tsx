import {useEffect, useState} from "react";
import {api, APIError, errorText, parseJSON, writeJSON} from "./api";
import type {Article, ContentType} from "./api";
import {TransferMappingFields} from "./transfer-mappings";
import {ContentPromotionTranslation, ContentPromotionConflict} from "./content-promotion-translation";
import type {TranslationSource} from "./content-promotion-translation";
import {ContentPackageIntroduction, ContentPackageSource, supportedPackageSource} from "./content-package-source";
import type {PackageSource} from "./content-package-source";
import type {TransferDependency, TransferMappings} from "./transfer-mappings";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("content-promotion#screen", [
  "Detach this edition from future source updates?",
  "Choose a supported Pressprout content package.",
  "The package repeats a source article.",
  "The content package exceeds {limit} MiB.",
  "Changes for {title}",
  "Destination revision {revision}",
  "Source changed",
  "Local draft",
  "Incoming text",
  "Local changed",
  "Content packages",
  "Move selected article revisions between installations. Review destination changes before applying drafts.",
  "Export selected revisions",
  "Choose up to {limit} saved revisions. Include a base revision when the destination should compare later source changes.",
  "Revision selection {number}",
  "Source article ID",
  "Source revision",
  "Base revision (optional)",
  "Remove selection",
  "Add revision",
  "Download package",
  "Review destination changes",
  "Open a content package, choose destinations, then preview the changes. Applying a package creates or updates drafts.",
  "Open package",
  "{title} · Revision {revision}",
  "Destination type",
  "Choose a content type",
  "Destination locale",
  "Existing article ID (optional)",
  "Proposed public path (optional)",
  "Review needed",
  "Choice for {path}",
  "Use preview rules",
  "Keep local",
  "Accept source",
  "Preview package",
  "Apply drafts",
  "Package applied to drafts.",
  "Open draft revision {revision}",
  "Source edition",
  "No source edition is linked.",
  "Detached",
  "Linked",
  "· Accepted source revision {source_revision}",
  "Kept local · {path}",
  "Detach edition",
  "Find an article by title…",
  "Pick an article to fill its ID and revision",
]);

interface Selection {content_id: string; revision: string; base_revision: string; title?: string;}
interface Entry {content_id: string; revision: number; type_key: string; locale: string; document: {title: string};}
interface Artifact extends PackageSource {format: string; version: number; entries: Entry[];}
interface Target {source_content_id: string; type_id: string; content_id?: string; locale: string; path?: string; choices?: Record<string, string>; mappings?: TransferMappings; translation_source?: TranslationSource;}
interface Change {path: string; source_changed: boolean; local_changed: boolean; resolution: string; incoming_excerpt?: string; local_excerpt?: string;}
interface PlanItem {
  source_content_id: string; content_id: string; action: string; current_revision?: number;
  changes?: Change[]; conflicts?: string[]; local_override_paths?: string[];
  dependencies?: TransferDependency[];
}
interface Plan {fingerprint: string; entries: PlanItem[];}
interface Receipt {entries: {source_content_id: string; content_id: string; revision: number}[];}
interface Link extends PackageSource {source_revision: number; content_version: number; local_override_paths?: string[]; detached: boolean; can_detach: boolean;}

const emptySelection = (): Selection => ({content_id: "", revision: "", base_revision: ""});
const packageLimit = 128 << 20;
const packageMaxEntries = 500;

function openPackage(raw: string): Artifact {
  const value = parseJSON(raw) as Artifact | null;
  if (!value || value.format !== "pressprout.content" || !supportedPackageSource(value) ||
    !Array.isArray(value.entries) || value.entries.length < 1 || value.entries.length > packageMaxEntries ||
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

interface PackageArticleHit {
  content_id: string;
  title: string;
  locale: string;
  type_key?: string;
  draft_revision?: number;
  published_revision?: number;
}

function ArticleSelectionPicker({disabled, onPick}: {disabled: boolean; onPick: (id: string, revision: string, title: string) => void}) {
  const t = useMessages(screenMessages);
  const [query, setQuery] = useState("");
  const [hits, setHits] = useState<PackageArticleHit[]>([]);

  useEffect(() => {
    const trimmed = query.trim();
    if (trimmed.length < 2) { setHits([]); return; }
    const controller = new AbortController();
    const timer = setTimeout(() => {
      api<{items?: PackageArticleHit[]}>(`/content?q=${encodeURIComponent(trimmed)}&limit=6`, "GET", undefined, undefined, controller.signal).then(res => {
        if (!controller.signal.aborted) setHits(Array.isArray(res?.items) ? res.items : []);
      }, () => {
        if (!controller.signal.aborted) setHits([]);
      });
    }, 200);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [query]);

  return <div className="ps-package-picker">
    <input type="search" className="form-control" value={query} disabled={disabled}
      placeholder={t("Find an article by title…")} aria-label={t("Pick an article to fill its ID and revision")}
      onChange={event => setQuery(event.target.value)}/>
    {hits.length > 0 && <ul className="ps-package-picker-hits">
      {hits.map(hit => {
        const rev = hit.published_revision || hit.draft_revision || 1;
        return <li key={hit.content_id}>
          <button type="button" className="rc-button" disabled={disabled} onClick={() => {
            onPick(hit.content_id, String(rev), hit.title || hit.content_id);
            setQuery("");
            setHits([]);
          }}>
            <span><strong>{hit.title || hit.content_id}</strong></span>
            <span className="ps-muted">{[hit.type_key, hit.locale, `rev ${rev}`].filter(Boolean).join(" · ")}</span>
          </button>
        </li>;
      })}
    </ul>}
  </div>;
}

export function ContentPromotionDesk({types, onOpen}: {types: ContentType[]; onOpen: (id: string) => void;}) {
  const t = useMessages(screenMessages);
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
    const changesIdentity = Object.hasOwn(delta, "type_id") || Object.hasOwn(delta, "locale") || Object.hasOwn(delta, "content_id");
    setTargets(rows => rows.map((row, i) => i === index ? {...row, ...delta,
      ...(changesIdentity ? {translation_source: undefined, choices: undefined} : {})} : row));
    if (changesIdentity || Object.hasOwn(delta, "translation_source")) setPlan(undefined);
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
    if (file.size > packageLimit) throw new Error(t("The content package exceeds {limit} MiB.", {limit: packageLimit >> 20}));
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
    <div className="ps-page-heading"><div><h1>{t("Content packages")}</h1>
      <ContentPackageIntroduction/>
    </div></div>
    {problem && <p className="ps-notice" role="alert">{Object.hasOwn(screenMessages, problem) ? t(problem as keyof typeof screenMessages) : problem}</p>}
    <div className="ps-package-workspace">
    <form className="ps-panel ps-package-export" onSubmit={event => { event.preventDefault(); void run(exportPackage); }}>
      <h2>{t("Export selected revisions")}</h2>
      <p className="ps-muted">{t("Choose up to {limit} saved revisions. Include a base revision when the destination should compare later source changes.", {limit: 100})}</p>
      {selections.map((row, index) => <fieldset className="ps-package-selection" key={index} disabled={busy}>
        <legend>{t("Revision selection {number}", {number: index + 1})}</legend>
        <ArticleSelectionPicker disabled={busy} onPick={(id, rev, title) => updateSelection(index, {content_id: id, revision: rev, title})}/>
        {row.title && <p className="ps-package-picked"><strong>{row.title}</strong></p>}
        <div className="ps-package-fields">
        <label className="ps-package-id">{t("Source article ID")}<input required value={row.content_id} lang="en" spellCheck={false} onChange={event => updateSelection(index, {content_id: event.target.value, title: undefined})}/></label>
        <label className="ps-package-revision">{t("Source revision")}<input required type="number" min={1} value={row.revision} onChange={event => updateSelection(index, {revision: event.target.value})}/></label>
        <label className="ps-package-revision">{t("Base revision (optional)")}<input type="number" min={1} value={row.base_revision} onChange={event => updateSelection(index, {base_revision: event.target.value})}/></label>
        </div>
        {selections.length > 1 && <button type="button" onClick={() => setSelections(rows => rows.filter((_, i) => i !== index))}>{t("Remove selection")}</button>}
      </fieldset>)}
      <div className="ps-actions">
        <button type="button" disabled={busy || selections.length >= packageMaxEntries} onClick={() => setSelections(rows => [...rows, emptySelection()])}>{t("Add revision")}</button>
        <button className="btn btn-primary" type="submit" disabled={busy}>{t("Download package")}</button>
      </div>
    </form>
    <section className="ps-panel ps-package-import" aria-label={t("Review destination changes")}>
      <h2>{t("Review destination changes")}</h2>
      <p className="ps-muted">{t("Open a content package, choose destinations, then preview the changes. Applying a package creates or updates drafts.")}</p>
      <label className="ps-package-file">{t("Open package")}<input type="file" accept=".json,application/json" disabled={busy}
        onChange={event => { const file = event.target.files?.[0]; void run(() => choose(file)); }}/></label>
      {artifact && <form onSubmit={event => { event.preventDefault(); void run(preview); }}>
        <ContentPackageSource value={artifact}/>
        {targets.map((target, index) => {
          const entry = artifact.entries[index];
          const item = plan?.entries.find(candidate => candidate.source_content_id === entry.content_id);
          return <fieldset className="ps-package-target" key={entry.content_id} disabled={busy}>
            <legend>{t("{title} · Revision {revision}", {title: entry.document.title, revision: entry.revision})}</legend>
            <div className="ps-package-fields">
            <label>{t("Destination type")}<select required value={target.type_id} onChange={event => updateTarget(index, {type_id: event.target.value})}>
              <option value="">{t("Choose a content type")}</option>
              {types.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}
            </select></label>
            <label className="ps-package-locale">{t("Destination locale")}<input required value={target.locale} onChange={event => updateTarget(index, {locale: event.target.value})}/></label>
            <label className="ps-package-id">{t("Existing article ID (optional)")}<input value={target.content_id ?? ""} onChange={event => updateTarget(index, {content_id: event.target.value})}/></label>
            <label>{t("Proposed public path (optional)")}<input value={target.path ?? ""} onChange={event => updateTarget(index, {path: event.target.value})}/></label>
            </div>
            <ContentPromotionTranslation key={`${entry.content_id}:${target.type_id}:${target.locale}:${target.content_id ?? ""}`}
              typeID={target.type_id} typeKey={types.find(type => type.type_id === target.type_id)?.key ?? ""}
              locale={target.locale} value={target.translation_source} disabled={busy}
              excludedIDs={new Set(targets.map(row => row.content_id).filter((id): id is string => !!id))}
              onChange={translation_source => updateTarget(index, {translation_source})}/>
            {item && <section className="ps-package-preview" aria-label={t("Changes for {title}", {title: entry.document.title})}>
              <p className="ps-package-outcome">{item.action || t("Review needed")}{item.current_revision ? " · " + t("Destination revision {revision}", {revision: item.current_revision}) : ""}</p>
              <TransferMappingFields dependencies={item.dependencies} mappings={target.mappings} scope={entry.content_id} locale={target.locale} disabled={busy}
                onChange={mappings => updateTarget(index, {mappings})}/>
              {item.conflicts?.map(conflict => <ContentPromotionConflict key={conflict} code={conflict}/>)}
              {item.changes?.map(change => <div className="ps-package-change" key={change.path}>
                <p>{change.path} · {[change.source_changed && t("Source changed"), change.local_changed && t("Local changed"), change.resolution].filter(Boolean).join(" · ")}</p>
                {(change.local_excerpt || change.incoming_excerpt) && <dl>
                  <dt>{t("Local draft")}</dt><dd dir="auto">{change.local_excerpt || "—"}</dd>
                  <dt>{t("Incoming text")}</dt><dd dir="auto">{change.incoming_excerpt || "—"}</dd>
                </dl>}
                {change.source_changed && <label>{t("Choice for {path}", {path: change.path})}<select value={target.choices?.[change.path] ?? ""} onChange={event => {
                    const choices = {...target.choices};
                    if (event.target.value) choices[change.path] = event.target.value;
                    else delete choices[change.path];
                    updateTarget(index, {choices});
                  }}>
                    <option value="">{t("Use preview rules")}</option>
                    <option value="local">{t("Keep local")}</option>
                    <option value="source">{t("Accept source")}</option>
                  </select>
                </label>}
              </div>)}
            </section>}
          </fieldset>;
        })}
        <div className="ps-actions">
          <button className="btn btn-primary" type="submit" disabled={busy}>{t("Preview package")}</button>
          {plan && !receipt && <button type="button" disabled={busy || !requestID || plan.entries.some(item => item.conflicts?.length)}
            onClick={() => void run(apply)}>{t("Apply drafts")}</button>}
        </div>
      </form>}
      {receipt && <div className="ps-notice ps-success ps-package-receipt" role="status">
        <p>{t("Package applied to drafts.")}</p>
        {receipt.entries.map(entry => <button key={entry.content_id} type="button" onClick={() => onOpen(entry.content_id)}>{t("Open draft revision {revision}", {revision: entry.revision})}</button>)}
      </div>}
    </section>
    </div>
  </main>;
}

export function ArticlePromotionLink({article, disabled}: {article: Article; disabled: boolean;}) {
  const t = useMessages(screenMessages);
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
    if (!link || !window.confirm(t("Detach this edition from future source updates?"))) return;
    setBusy(true); setProblem("");
    try { setLink(await api<Link>(endpoint, "DELETE", {expected_version: article.version, expected_source_revision: link.source_revision})); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  return <details onToggle={event => { if (event.currentTarget.open) void load(); }}>
    <summary>{t("Source edition")}</summary>
    {problem && <p role="alert">{Object.hasOwn(screenMessages, problem) ? t(problem as keyof typeof screenMessages) : problem}</p>}
    {link === null && <p>{t("No source edition is linked.")}</p>}
    {link && <>
      <ContentPackageSource value={link}/>
      <p>{link.detached ? t("Detached") : t("Linked")} {t("· Accepted source revision {source_revision}", {source_revision: link.source_revision})}</p>
      {(link.local_override_paths?.length ?? 0) > 0 && <ul>{link.local_override_paths?.map(path => <li key={path}>{t("Kept local · {path}", {path})}</li>)}</ul>}
      {link.can_detach && <button type="button" disabled={disabled || busy} onClick={() => void detach()}>{t("Detach edition")}</button>}
    </>}
  </details>;
}

