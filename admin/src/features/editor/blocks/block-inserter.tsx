import {useEffect, useId, useRef, useState} from "react";
import type {KeyboardEvent} from "react";
import {useMessages} from "../../../desk-language";
import {BlockIcon} from "./block-icons";
import {blockEditorMessages} from "./block-editor-messages";
import type {BlockEditorMessage} from "./block-editor-messages";
import {matchesSearch} from "./block-model";
import type {BlockPattern, InserterItem, InsertableBlock} from "./block-model";

// The inserter: a search box, then blocks by category and ready-made patterns. Enter in the
// search inserts the first match; arrow keys move between the results; Escape closes and the
// caller returns focus to the control that opened it.

const categories: {key: InserterItem["category"]; label: BlockEditorMessage}[] = [
  {key: "text", label: "Text"}, {key: "media", label: "Media"}, {key: "content", label: "Content"},
];

export function BlockInserter({items, patterns, position, onInsert, onPattern, onClose}: {
  items: readonly InserterItem[];
  patterns: readonly BlockPattern[];
  /** Where blocks go, as a sentence for screen readers ("After block 2: Heading"). */
  position: string;
  onInsert: (key: InsertableBlock) => void;
  onPattern: (pattern: BlockPattern) => void;
  onClose: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const [query, setQuery] = useState("");
  const [tab, setTab] = useState<"blocks" | "patterns">("blocks");
  const search = useRef<HTMLInputElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const id = useId();
  useEffect(() => { search.current?.focus(); }, []);
  // Names (translated and English) and keywords; descriptions would match too loosely.
  const words = (label: BlockEditorMessage, keywords: readonly string[]) => [t(label), label, ...keywords];
  const foundItems = query.trim() ? items.filter(item => matchesSearch(query, words(item.label, item.keywords))) : items;
  const foundPatterns = query.trim() ? patterns.filter(pattern => matchesSearch(query, words(pattern.title, pattern.keywords))) : patterns;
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
      {query.trim() ? <>
        {foundItems.length > 0 && <>{blockList(foundItems)}</>}
        {foundPatterns.length > 0 && <section className="ps-inserter-group" aria-labelledby={`${id}-found-patterns`}>
          <h3 id={`${id}-found-patterns`}>{t("Patterns")}</h3>{foundPatterns.map(patternButton)}
        </section>}
        {!foundItems.length && !foundPatterns.length && <p className="ps-muted" role="status">{t("No results found.")}</p>}
      </> : tab === "blocks" ? blockList(items) : <div className="ps-inserter-patterns">{patterns.map(patternButton)}</div>}
    </div>
  </div>;
}
