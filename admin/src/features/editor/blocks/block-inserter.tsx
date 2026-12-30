import {useEffect, useId, useRef, useState} from "react";
import type {KeyboardEvent} from "react";
import {useMessages} from "../../../desk-language";
import {BlockIcon} from "./block-icons";
import type {IconName} from "./block-icons";
import {blockEditorMessages} from "./block-editor-messages";
import type {BlockEditorMessage} from "./block-editor-messages";
import {matchesSearch} from "./block-model";
import type {BlockPattern, InserterItem, InsertableBlock} from "./block-model";
import {APIError, errorText} from "../../../api";
import {SectionControl, copySection} from "../../../sections";
import type {SectionPin} from "../../../sections";
import {patternTitleLimit, savedPatternsAPI} from "./saved-patterns";
import type {SavedPattern, SavedPatternDocument, SavedPatternSummary, SavedPatternsControl} from "./saved-patterns";
import {MenuButton} from "./ui/menu-button";

export type {SavedPatternsControl} from "./saved-patterns";

// The inserter: a search box, then blocks by category and patterns (the account's saved ones,
// then the built-in ones). Enter in the search inserts the first match; arrow keys move between
// the results; Escape closes and the caller returns focus to the control that opened it.

const categories: {key: InserterItem["category"]; label: BlockEditorMessage}[] = [
  {key: "text", label: "Text"}, {key: "media", label: "Media"}, {key: "content", label: "Content"},
];

const typeIcons: Record<string, IconName> = {
  "core.paragraph": "paragraph", "core.heading": "heading", "core.rich-text": "rich-text", "core.list": "list", "core.image": "image", "core.section": "section",
};

export function BlockInserter({items, patterns, saved, position, onInsert, onPattern, onSavedPattern, onClose}: {
  items: readonly InserterItem[];
  patterns: readonly BlockPattern[];
  saved?: SavedPatternsControl;
  /** Where blocks go, as a sentence for screen readers ("After block 2: Heading"). */
  position: string;
  onInsert: (key: InsertableBlock) => void;
  onPattern: (pattern: BlockPattern) => void;
  onSavedPattern: (document: SavedPatternDocument) => void;
  onClose: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const [query, setQuery] = useState("");
  const [tab, setTab] = useState<"blocks" | "patterns">("blocks");
  const search = useRef<HTMLInputElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const id = useId();
  useEffect(() => { search.current?.focus(); }, []);
  const load = saved?.load;
  const showSaved = tab === "patterns" || !!query.trim();
  useEffect(() => { if (showSaved) load?.(); }, [showSaved, load]);
  const [replacement, setReplacement] = useState<{pattern: SavedPattern; index: number}>();
  const [problem, setProblem] = useState("");
  const checking = useRef<AbortController | null>(null);
  useEffect(() => {
    setReplacement(undefined);
    return () => checking.current?.abort();
  }, [saved?.locale]);
  const insertSaved = async (entry: SavedPatternSummary, retry?: SavedPattern) => {
    if (!saved) return;
    checking.current?.abort();
    const controller = new AbortController();
    checking.current = controller;
    const {signal} = controller;
    setProblem("");
    setReplacement(undefined);
    try {
      const pattern = retry ?? await savedPatternsAPI.read(entry.id, signal);
      // Check exact revisions, including older pins and nested sections. Keep all
      // replacements in the fetched copy until every block can be inserted.
      for (const [index, block] of pattern.document.blocks.entries()) {
        if (block.type !== "core.section") continue;
        try {
          await copySection(block.attrs as SectionPin, saved.locale, signal);
        } catch (error) {
          if (signal.aborted) return;
          if (!(error instanceof APIError && [400, 403, 404, 422].includes(error.status))) throw error;
          setReplacement({pattern, index});
          return;
        }
      }
      if (!signal.aborted) onSavedPattern(pattern.document);
    } catch (error) {
      if (signal.aborted) return;
      setProblem(errorText(error));
      saved.load();
    }
  };
  // Names (translated and English) and keywords; descriptions would match too loosely.
  const words = (label: BlockEditorMessage, keywords: readonly string[]) => [t(label), label, ...keywords];
  const foundItems = query.trim() ? items.filter(item => matchesSearch(query, words(item.label, item.keywords))) : items;
  const foundPatterns = query.trim() ? patterns.filter(pattern => matchesSearch(query, words(pattern.title, pattern.keywords))) : patterns;
  const foundSaved = !saved ? [] : query.trim() ? saved.items.filter(pattern => matchesSearch(query, [pattern.title])) : saved.items;
  const entries = () => Array.from(results.current?.querySelectorAll<HTMLElement>("[data-inserter-item]") ?? []);
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const list = entries();
    const index = list.indexOf(event.target as HTMLElement);
    if (index < 0) return;
    if (event.key === "ArrowDown" || event.key === "ArrowRight") list[Math.min(index + 1, list.length - 1)].focus();
    else if (event.key === "ArrowUp" || event.key === "ArrowLeft") (index ? list[index - 1] : search.current)?.focus();
    else if (event.key === "Home") list[0].focus();
    else if (event.key === "End") list[list.length - 1].focus();
    else return;
    event.preventDefault();
  };
  const blockButton = (item: InserterItem) => <button key={item.key} type="button" className="ps-inserter-block" data-inserter-item=""
    title={t(item.description)} onClick={() => onInsert(item.key)}>
    <BlockIcon name={item.key}/><span>{t(item.label)}</span>
  </button>;
  const patternButton = (pattern: BlockPattern) => <button key={pattern.key} type="button" className="ps-inserter-pattern" data-inserter-item=""
    onClick={() => onPattern(pattern)}>
    <span className="ps-inserter-pattern-preview" aria-hidden="true">{pattern.parts.map((part, index) => <BlockIcon key={index} name={part} size={16}/>)}</span>
    <strong>{t(pattern.title)}</strong><span className="ps-muted">{t(pattern.description)}</span>
  </button>;
  const blockList = (list: readonly InserterItem[]) => categories.map(category => {
    const inCategory = list.filter(item => item.category === category.key);
    return inCategory.length ? <section key={category.key} className="ps-inserter-group" aria-labelledby={`${id}-${category.key}`}>
      <h3 id={`${id}-${category.key}`}>{t(category.label)}</h3>
      <div className="ps-inserter-blocks">{inCategory.map(blockButton)}</div>
    </section> : null;
  });
  const savedSection = (list: readonly SavedPatternSummary[], searching: boolean) => saved && (!searching || list.length > 0 || saved.state !== "ready") &&
    <section className="ps-inserter-group ps-inserter-saved" aria-labelledby={`${id}-saved`}>
      <h3 id={`${id}-saved`}>{t("My patterns")}</h3>
      {saved.state === "ready" && <button type="button" className="ps-link-button" onClick={saved.load}>{t("Refresh patterns")}</button>}
      {saved.state === "loading" && <p className="ps-muted" role="status">{t("Loading your patterns…")}</p>}
      {saved.state === "failed" && <p role="alert">{t("Could not load your patterns.")} <button type="button" className="ps-link-button" onClick={saved.load}>{t("Try again")}</button></p>}
      {saved.state === "ready" && !list.length && <p className="ps-muted">{t("No saved patterns yet. Choose “Create pattern…” in a block’s options to save blocks for reuse.")}</p>}
      {list.map(pattern => <SavedPatternRow key={pattern.id} pattern={pattern} saved={saved} onInsert={() => void insertSaved(pattern)}/>)}
    </section>;
  const builtIn = (list: readonly BlockPattern[]) => list.length > 0 && <section className="ps-inserter-group" aria-labelledby={`${id}-patterns`}>
    <h3 id={`${id}-patterns`}>{t(saved ? "Built-in patterns" : "Patterns")}</h3>{list.map(patternButton)}
  </section>;
  return <div className="ps-block-inserter-panel" role="dialog" aria-label={t("Add block")} aria-describedby={`${id}-position`}
    onKeyDown={event => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onClose();
    }}>
    <div className="ps-inserter-head">
      <label className="visually-hidden" htmlFor={`${id}-search`}>{t("Search blocks and patterns")}</label>
      <input ref={search} id={`${id}-search`} type="search" value={query} placeholder={t("Search")} autoComplete="off"
        onChange={event => setQuery(event.target.value)}
        onKeyDown={event => {
          if (event.key === "ArrowDown") { event.preventDefault(); entries()[0]?.focus(); }
          if (event.key === "Enter") {
            event.preventDefault();
            if (!query.trim()) return;
            if (foundItems[0]) onInsert(foundItems[0].key);
            else if (foundSaved[0]) void insertSaved(foundSaved[0]);
            else if (foundPatterns[0]) onPattern(foundPatterns[0]);
          }
        }}/>
      <button type="button" className="ps-icon-button" aria-label={t("Close the inserter")} onClick={onClose}><BlockIcon name="close"/></button>
    </div>
    <p id={`${id}-position`} className="visually-hidden">{position}</p>
    {!query.trim() && <div role="tablist" aria-label={t("Inserter")} className="ps-inserter-tabs" onKeyDown={event => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      event.preventDefault();
      const next = tab === "blocks" ? "patterns" : "blocks";
      setTab(next);
      requestAnimationFrame(() => document.getElementById(`${id}-tab-${next}`)?.focus());
    }}>
      {(["blocks", "patterns"] as const).map(key => <button key={key} id={`${id}-tab-${key}`} type="button" role="tab" aria-selected={tab === key}
        aria-controls={`${id}-panel`} tabIndex={tab === key ? 0 : -1} onClick={() => setTab(key)}>{t(key === "blocks" ? "Blocks" : "Patterns")}</button>)}
    </div>}
    <div ref={results} id={`${id}-panel`} className="ps-inserter-results" role={query.trim() ? undefined : "tabpanel"}
      aria-labelledby={query.trim() ? undefined : `${id}-tab-${tab}`} onKeyDown={move}>
      {problem && <p role="alert">{problem}</p>}
      {replacement && saved && <div className="ps-inserter-group">
        <p role="alert">{t("Block {number} in “{title}” links to a reusable block unavailable here. Choose a replacement to insert the pattern.",
          {number: replacement.index + 1, title: replacement.pattern.title})}</p>
        <SectionControl locale={saved.locale} disabled={false} link={pin => {
          replacement.pattern.document.blocks[replacement.index].attrs = pin;
          void insertSaved(replacement.pattern, replacement.pattern);
        }}/>
        <button type="button" onClick={() => setReplacement(undefined)}>{t("Cancel")}</button>
      </div>}
      {query.trim() ? <>
        {foundItems.length > 0 && <>{blockList(foundItems)}</>}
        {savedSection(foundSaved, true)}
        {builtIn(foundPatterns)}
        {!foundItems.length && !foundPatterns.length && !foundSaved.length && (!saved || saved.state === "ready") && <p className="ps-muted" role="status">{t("No results found.")}</p>}
      </> : tab === "blocks" ? blockList(items) : <div className="ps-inserter-patterns">{savedSection(foundSaved, false)}{builtIn(patterns)}</div>}
    </div>
  </div>;
}

/** One saved pattern: insert it, or rename or delete it when this account may. */
function SavedPatternRow({pattern, saved, onInsert}: {pattern: SavedPatternSummary; saved: SavedPatternsControl; onInsert: () => void}) {
  const t = useMessages(blockEditorMessages);
  const [mode, setMode] = useState<"view" | "rename" | "delete">("view");
  const [title, setTitle] = useState(pattern.title);
  const [base, setBase] = useState(pattern);
  const changed = base.version !== pattern.version;
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const id = useId();
  const row = useRef<HTMLDivElement>(null);
  const back = () => {
    setMode("view");
    setProblem("");
    requestAnimationFrame(() => row.current?.querySelector<HTMLElement>("[data-inserter-item]")?.focus());
  };
  const keep = (event: KeyboardEvent) => {
    // Escape leaves the form, not the inserter.
    if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); back(); }
  };
  const rename = async (overwrite = false) => {
    if (changed && !overwrite) return;
    const trimmed = title.trim();
    if (!trimmed || trimmed === pattern.title || busy) { if (trimmed === pattern.title) back(); return; }
    setBusy(true);
    const failure = await saved.rename(overwrite ? pattern : base, trimmed);
    setBusy(false);
    if (failure) setProblem(failure);
    else back();
  };
  const remove = async () => {
    if (busy) return;
    setBusy(true);
    const failure = await saved.remove(pattern);
    setBusy(false);
    if (failure) setProblem(failure);
  };
  return <div ref={row} className="ps-inserter-saved-row">
    {mode === "rename" ? <div className="ps-inserter-saved-form" role="group" aria-label={t("Rename pattern")} onKeyDown={keep}>
      <label htmlFor={`${id}-title`}>{t("Pattern name")}</label>
      <input id={`${id}-title`} autoFocus value={title} maxLength={patternTitleLimit} onChange={event => setTitle(event.target.value)}
        onKeyDown={event => { if (event.key === "Enter") { event.preventDefault(); void rename(); } }}/>
      {changed && <p role="alert">{t("Current name: {title}", {title:pattern.title})}</p>}
      <button type="button" className="btn btn-sm btn-primary" disabled={busy || !title.trim() || saved.state !== "ready"}
        onClick={() => void rename(changed)}>{changed ? t("Overwrite current name") : t("Save")}</button>
      <button type="button" className="btn btn-sm" onClick={back}>{t("Cancel")}</button>
    </div> : mode === "delete" ? <div className="ps-inserter-saved-form" role="group" aria-label={t("Delete pattern")} onKeyDown={keep}>
      <p>{t("Delete “{title}”? Articles that used it keep their blocks.", {title: pattern.title})}</p>
      <button type="button" className="btn btn-sm btn-danger" autoFocus disabled={busy} onClick={() => void remove()}>{t("Delete")}</button>
      <button type="button" className="btn btn-sm" onClick={back}>{t("Cancel")}</button>
    </div> : <>
      <button type="button" className="ps-inserter-pattern" data-inserter-item="" onClick={onInsert}>
        <span className="ps-inserter-pattern-preview" aria-hidden="true">
          {pattern.block_types.slice(0, 6).map((type, index) => <BlockIcon key={index} name={typeIcons[type] ?? "extension"} size={16}/>)}
        </span>
        <strong>{pattern.title}</strong>
      </button>
      {pattern.can_manage && <MenuButton className="ps-inserter-saved-menu" label={t("Pattern options: {title}", {title: pattern.title})}
        content={<BlockIcon name="more" size={16}/>} align="end" items={[
          {key: "rename", label: t("Rename"), onSelect: () => { setBase(pattern); setTitle(pattern.title); setMode("rename"); }},
          {key: "delete", label: t("Delete"), danger: true, onSelect: () => setMode("delete")},
        ]}/>}
    </>}
    {problem && <p role="alert">{problem}</p>}
  </div>;
}
