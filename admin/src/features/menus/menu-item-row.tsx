import {useId} from "react";
import type {PointerEvent as ReactPointerEvent} from "react";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {itemProblems} from "./menu-items";
import type {ItemProblems, MenuItem} from "./menu-items";
import {menusMessages} from "./menus-messages";
import type {TreeMove} from "./ui/tree-moves";

// One item of the menu structure: the bar (drag handle, label, type, settings toggle) and, when
// open, its settings with the keyboard moves WordPress offers.

export interface ItemTarget {
  /** "Page", "Category", "Custom link"… */
  type: string;
  /** The linked article's or term's own title. */
  original?: string;
  /** Where the original opens in the desk. */
  href?: string;
  /** The target no longer exists (or is out of reach) in this language. */
  missing?: boolean;
}

export interface RowNeighbours {
  /** The sibling before the item, the target of "Under …". */
  previous?: MenuItem;
  /** The item's parent, the target of "Out from under …". */
  parent?: MenuItem;
}

export function MenuItemRow({item, depth, open, target, moves, neighbours, dragHandle, dragged, locked, showProblems, onToggle, onChange, onMove, onRemove, onCancel}: {
  item: MenuItem;
  depth: number;
  open: boolean;
  target: ItemTarget;
  moves: ReadonlySet<TreeMove>;
  neighbours: RowNeighbours;
  dragHandle: {onPointerDown: (event: ReactPointerEvent<HTMLElement>) => void};
  dragged: boolean;
  locked: boolean;
  showProblems: boolean;
  onToggle: () => void;
  onChange: (values: Partial<MenuItem>) => void;
  onMove: (move: TreeMove) => void;
  onRemove: () => void;
  onCancel: () => void;
}) {
  const t = useMessages(menusMessages);
  const id = useId();
  const label = item.label.trim() || t("(no label)");
  const problems = itemProblems(item);
  const invalid = showProblems && Object.values(problems).some(Boolean);
  const field = (name: keyof ItemProblems) => ({
    id: `${id}-${name}`,
    "aria-invalid": showProblems && !!problems[name],
    "aria-describedby": showProblems && problems[name] ? `${id}-${name}-error` : undefined,
  });
  const error = (name: keyof ItemProblems) => showProblems && problems[name]
    ? <p id={`${id}-${name}-error`} className="ps-menus-error">{t(problems[name] as Exclude<ItemProblems[typeof name], "">)}</p> : null;
  const moveLabels: Record<TreeMove, string> = {
    up: t("Up one"),
    down: t("Down one"),
    under: neighbours.previous ? t("Under {label}", {label: neighbours.previous.label.trim() || t("(no label)")}) : "",
    out: neighbours.parent ? t("Out from under {label}", {label: neighbours.parent.label.trim() || t("(no label)")}) : "",
    top: t("To the top"),
  };
  return <div className={`ps-menus-item${open ? " is-open" : ""}${invalid ? " is-invalid" : ""}${dragged ? " is-dragged" : ""}`} data-menu-item={item.id}>
    <div className="ps-menus-item-bar" {...dragHandle}>
      <span className="ps-menus-grip" data-tree-grip aria-hidden="true">
        <svg width="14" height="18" viewBox="0 0 14 18" fill="currentColor"><circle cx="4" cy="4" r="1.6"/><circle cx="10" cy="4" r="1.6"/><circle cx="4" cy="9" r="1.6"/><circle cx="10" cy="9" r="1.6"/><circle cx="4" cy="14" r="1.6"/><circle cx="10" cy="14" r="1.6"/></svg>
      </span>
      <span className="ps-menus-item-title">
        <span className="ps-menus-item-label">{label}</span>
        {depth > 0 && <span className="ps-menus-item-sub">{t("sub item")}</span>}
        {target.missing && <span className="ps-menus-item-missing">{t("(unavailable)")}</span>}
      </span>
      <span className="ps-menus-item-type">{target.type}</span>
      <button type="button" className="ps-menus-item-toggle" aria-expanded={open} aria-controls={open ? `${id}-settings` : undefined}
        aria-label={t("{label}: item settings", {label})} data-menu-toggle onClick={onToggle}>
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden="true"><path d={open ? "M6 15l6-6 6 6" : "M6 9l6 6 6-6"}/></svg>
      </button>
    </div>
    {open && <fieldset id={`${id}-settings`} className="ps-menus-item-settings" disabled={locked}>
      <legend className="visually-hidden">{t("{label}: item settings", {label})}</legend>
      {item.kind === "url" && <div className="ps-menus-field ps-menus-wide">
        <label htmlFor={`${id}-url`}>{t("URL")}</label>
        <input className="form-control" {...field("url")} value={item.url} inputMode="url" spellCheck={false} onChange={event => onChange({url: event.target.value})}/>
        {error("url")}
      </div>}
      {(item.kind === "article" || item.kind === "term") && <div className="ps-menus-field ps-menus-wide">
        <label htmlFor={`${id}-query`}>{t("Query parameters (optional)")}</label>
        <input className="form-control" {...field("query")} value={item.query} placeholder="?edition=2026" spellCheck={false} onChange={event => onChange({query: event.target.value})}/>
        {error("query")}
      </div>}
      <div className="ps-menus-field ps-menus-wide">
        <label htmlFor={`${id}-label`}>{item.kind === "group" ? t("Group label") : t("Navigation label")}</label>
        <input className="form-control" {...field("label")} value={item.label} onChange={event => onChange({label: event.target.value})}/>
        {error("label")}
      </div>
      {item.kind !== "group" && <>
        <div className="ps-menus-field">
          <label htmlFor={`${id}-title`}>{t("Title attribute")}</label>
          <input className="form-control" {...field("title")} value={item.title} onChange={event => onChange({title: event.target.value})}/>
          {error("title")}
        </div>
        <div className="ps-menus-field">
          <label htmlFor={`${id}-rel`}>{t("Link relationship (XFN)")}</label>
          <input className="form-control" {...field("rel")} value={item.rel} spellCheck={false} onChange={event => onChange({rel: event.target.value})}/>
          {error("rel")}
        </div>
        <label className="ps-menus-check ps-menus-wide">
          <input type="checkbox" className="form-check-input" checked={item.newTab} onChange={event => onChange({newTab: event.target.checked})}/>
          <span>{t("Open link in a new tab")}</span>
        </label>
        {item.kind === "article" && <label className="ps-menus-check ps-menus-wide">
          <input type="checkbox" className="form-check-input" checked={item.fallbackDefaultLocale} onChange={event => onChange({fallbackDefaultLocale: event.target.checked})}/>
          <span>{t("Fall back to default language when untranslated")}</span>
        </label>}
      </>}
      <div className="ps-menus-field ps-menus-wide">
        <label htmlFor={`${id}-className`}>{t("CSS classes (optional)")}</label>
        <input className="form-control" {...field("className")} value={item.className} spellCheck={false} autoComplete="off"
          onChange={event => onChange({className: event.target.value})}/>
        {error("className")}
      </div>
      {showProblems && problems.group && <p className="ps-menus-error ps-menus-wide">{t(problems.group)}</p>}
      {moves.size > 0 && <div className="ps-menus-moves ps-menus-wide" role="group" aria-label={t("Move {label}", {label})}>
        <span className="ps-menus-muted" aria-hidden="true">{t("Move")}</span>
        {(["up", "down", "under", "out", "top"] as const).filter(move => moves.has(move) && moveLabels[move]).map(move =>
          <button key={move} type="button" className="rc-button" data-move={move} onClick={() => onMove(move)}>{moveLabels[move]}</button>)}
      </div>}
      {(target.original || target.missing) && <p className="ps-menus-original ps-menus-wide">
        {t("Original:")} {target.missing ? t("This item no longer links anywhere in this language; readers do not see it.")
          : target.href ? <a href={target.href}>{target.original}</a> : target.original} · {target.type}
      </p>}
      <div className="ps-menus-item-actions ps-menus-wide">
        <button type="button" className="ps-menus-link ps-menus-danger" onClick={onRemove}>{t("Remove")}</button>
        <button type="button" className="ps-menus-link" onClick={onCancel}>{t("Cancel")}</button>
      </div>
    </fieldset>}
  </div>;
}

export function articleHref(contentID: string) { return deskHref(`articles/${contentID}`); }
