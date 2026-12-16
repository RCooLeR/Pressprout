// Global command palette (Ctrl+K / Cmd+K) for jumping to any visible admin screen,
// quick action, or matching article from anywhere in the desk.
import {useEffect, useId, useLayoutEffect, useMemo, useRef, useState} from "react";
import type {KeyboardEvent as ReactKeyboardEvent} from "react";
import {createPortal} from "react-dom";
import {api} from "../api";
import {DeskIcon} from "../desk-icons";
import type {DeskIconName} from "../desk-icons";
import {useDeskLanguage, useMessages} from "../desk-language";
import {deskShellMessages} from "../desk-shell-messages";
import {deskHref, navigate} from "./router";

export interface PaletteCommand {
  key: string;
  label: string;
  section: string;
  href: string;
  icon: DeskIconName;
}

interface ArticleHit {
  content_id: string;
  title: string;
  locale: string;
  type_key?: string;
}

export function CommandPalette({commands}: {commands: readonly PaletteCommand[]}) {
  const t = useMessages(deskShellMessages);
  const {locale} = useDeskLanguage();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const [hits, setHits] = useState<{query: string; items: ArticleHit[]}>();
  const listID = useId();
  const closeRef = useRef<HTMLButtonElement>(null);
  const [searching, setSearching] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setOpen(previous => !previous);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useLayoutEffect(() => {
    if (!open) {
      setQuery("");
      setHits(undefined);
      setActiveIndex(0);
      return;
    }
    const previous = document.activeElement;
    inputRef.current?.focus();
    return () => { if (previous instanceof HTMLElement) previous.focus(); };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const trimmed = query.trim();
    if (trimmed.length < 2) {
      setHits(undefined);
      setSearching(false);
      return;
    }
    const controller = new AbortController();
    const timer = setTimeout(() => {
      setSearching(true);
      api<{items?: ArticleHit[]}>(`/content?q=${encodeURIComponent(trimmed)}&limit=8`, "GET", undefined, undefined, controller.signal).then(res => {
        if (!controller.signal.aborted) {
          setHits({query: trimmed, items: Array.isArray(res?.items) ? res.items : []});
          setSearching(false);
        }
      }, () => {
        if (!controller.signal.aborted) {
          setHits(undefined);
          setSearching(false);
        }
      });
    }, 180);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [open, query]);

  const matchedCommands = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return commands.slice(0, 14);
    return commands.filter(cmd =>
      `${cmd.label} ${cmd.section} ${cmd.href}`.toLowerCase().includes(needle)
    ).slice(0, 12);
  }, [commands, query]);

  const allItems = useMemo(() => {
    const list: {key: string; label: string; meta: string; href: string; icon: DeskIconName; group: "screen" | "article"}[] = [];
    for (const cmd of matchedCommands) {
      list.push({key: `cmd:${cmd.key}`, label: cmd.label, meta: cmd.section, href: cmd.href, icon: cmd.icon, group: "screen"});
    }
    for (const item of hits?.query === query.trim() ? hits.items : []) {
      list.push({
        key: `art:${item.content_id}`,
        label: item.title || item.content_id,
        meta: [item.type_key, item.locale].filter(Boolean).join(" · "),
        href: deskHref(`articles/${encodeURIComponent(item.content_id)}`),
        icon: "articles",
        group: "article",
      });
    }
    return list;
  }, [matchedCommands, hits, query]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query, allItems.length]);

  const activeID = allItems[activeIndex] ? `${listID}-${activeIndex}` : undefined;
  useLayoutEffect(() => {
    if (open && activeID) document.getElementById(activeID)?.scrollIntoView({block: "nearest"});
  }, [open, activeID, allItems]);

  const choose = (href: string) => {
    setOpen(false);
    navigate(href);
  };

  const onDialogKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      setOpen(false);
    } else if (event.key === "Tab") {
      // Only the combobox and Close are tab stops, so both directions switch controls.
      event.preventDefault();
      (event.target === inputRef.current ? closeRef : inputRef).current?.focus();
    }
  };

  const onInputKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActiveIndex(i => (allItems.length ? (i + 1) % allItems.length : 0));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActiveIndex(i => (allItems.length ? (i - 1 + allItems.length) % allItems.length : 0));
    } else if (event.key === "Enter" && allItems[activeIndex]) {
      event.preventDefault();
      choose(allItems[activeIndex].href);
    }
  };

  const screenItems = allItems.filter(item => item.group === "screen");
  const articleItems = allItems.filter(item => item.group === "article");

  return <>
    <button type="button" className="ps-palette-trigger" onClick={() => setOpen(true)} aria-label={t("Quick jump")} title={`${t("Quick jump")} (Ctrl+K)`}>
      <DeskIcon name="search" size={14}/>
      <span className="ps-palette-trigger-text">{t("Quick jump…")}</span>
      <kbd className="ps-palette-kbd" aria-hidden="true">Ctrl K</kbd>
    </button>
    {/* Rendered on <body> (the .ps-admin root) so the top bar's button styles do not reach the results. */}
    {open && createPortal(<div className="ps-palette-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) setOpen(false); }}>
      <div className="ps-palette-dialog" role="dialog" aria-modal="true" aria-label={t("Quick jump")} lang={locale} onKeyDown={onDialogKeyDown}>
        <div className="ps-palette-search">
          <DeskIcon name="search" size={16}/>
          <input ref={inputRef} type="search" role="combobox" aria-expanded="true" aria-autocomplete="list"
            aria-controls={listID} aria-activedescendant={activeID} value={query} placeholder={t("Search screens, actions, and articles…")}
            aria-label={t("Search screens, actions, and articles…")} onChange={event => setQuery(event.target.value)} onKeyDown={onInputKeyDown}/>
          <button type="button" ref={closeRef} className="ps-palette-close" aria-label={t("Close menu")} onClick={() => setOpen(false)}>
            <DeskIcon name="close" size={16}/>
          </button>
        </div>
        <div id={listID} className="ps-palette-results" role="listbox" aria-label={t("Quick jump")}>
          {screenItems.length > 0 && <div className="ps-palette-group">
            <div className="ps-palette-group-label">{t("Screens & actions")}</div>
            {screenItems.map((item, idx) => <button key={item.key} type="button" role="option" id={`${listID}-${idx}`} tabIndex={-1} aria-selected={activeIndex === idx}
              className={`ps-palette-option${activeIndex === idx ? " is-active" : ""}`}
              onMouseMove={() => setActiveIndex(idx)} onClick={() => choose(item.href)}>
              <DeskIcon name={item.icon} size={15}/>
              <span className="ps-palette-option-label">{item.label}</span>
              <span className="ps-palette-option-meta">{item.meta}</span>
            </button>)}
          </div>}
          {articleItems.length > 0 && <div className="ps-palette-group">
            <div className="ps-palette-group-label">{t("Articles")}</div>
            {articleItems.map((item, offset) => {
              const idx = screenItems.length + offset;
              return <button key={item.key} type="button" role="option" id={`${listID}-${idx}`} tabIndex={-1} aria-selected={activeIndex === idx}
                className={`ps-palette-option${activeIndex === idx ? " is-active" : ""}`}
                onMouseMove={() => setActiveIndex(idx)} onClick={() => choose(item.href)}>
                <DeskIcon name={item.icon} size={15}/>
                <span className="ps-palette-option-label">{item.label}</span>
                <span className="ps-palette-option-meta">{item.meta}</span>
              </button>;
            })}
          </div>}
          {!allItems.length && !searching && <p className="ps-palette-empty">{t("No matching screens or articles.")}</p>}
        </div>
        <div className="ps-palette-foot">{t("Press ↑↓ to navigate, Enter to open, Esc to close.")}</div>
      </div>
    </div>, document.body)}
  </>;
}
