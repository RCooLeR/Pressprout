// A responsive grid of square tiles. Each tile opens its item, or, in selection mode, toggles a
// checkbox. Product-neutral (the app draws each tile's picture and supplies every text); an
// extraction candidate for @rcooler/react-admin.
import type {ReactNode} from "react";

export interface TileGridProps<Item> {
  label: string;
  items: readonly Item[];
  itemKey: (item: Item) => string;
  itemLabel: (item: Item) => string;
  /** The tile's picture: a thumbnail or a type icon. */
  renderTile: (item: Item) => ReactNode;
  /** Selection mode: tiles are checkboxes. */
  selecting?: boolean;
  selected?: ReadonlySet<string>;
  onToggle?: (key: string, selected: boolean) => void;
  /** Normal mode: a tile is a link (href) or a button (onOpen). */
  href?: (item: Item) => string;
  onOpen?: (item: Item) => void;
  /** The tile that should show as current (the open item). */
  current?: string;
  disabled?: (item: Item) => boolean;
  /** Visible name under the picture. */
  showName?: boolean;
  className?: string;
}

export function TileGrid<Item>({label, items, itemKey, itemLabel, renderTile, selecting, selected, onToggle, href, onOpen,
  current, disabled, showName, className}: TileGridProps<Item>) {
  return <ul className={["ps-tile-grid", className].filter(Boolean).join(" ")} aria-label={label}>
    {items.map(item => {
      const key = itemKey(item);
      const name = itemLabel(item);
      const isSelected = !!selected?.has(key);
      const isDisabled = !!disabled?.(item);
      const picture = <>
        <span className="ps-tile-picture">{renderTile(item)}</span>
        {showName && <span className="ps-tile-name">{name}</span>}
        {isSelected && <span className="ps-tile-check" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="3"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>
        </span>}
      </>;
      const classes = ["ps-tile", isSelected ? "is-selected" : "", current === key ? "is-current" : ""].filter(Boolean).join(" ");
      return <li key={key}>
        {selecting ? <label className={classes}>
          <input type="checkbox" className="rc-visually-hidden" checked={isSelected} disabled={isDisabled} aria-label={name}
            onChange={event => onToggle?.(key, event.currentTarget.checked)}/>
          {picture}
        </label> : href ? <a className={classes} href={href(item)} aria-label={name} aria-current={current === key ? "true" : undefined}
          onClick={onOpen ? event => {
            if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            onOpen(item);
          } : undefined}>{picture}</a>
          : <button type="button" className={classes} aria-label={name} aria-pressed={selected ? isSelected : undefined} disabled={isDisabled}
            onClick={() => onOpen?.(item)}>{picture}</button>}
      </li>;
    })}
  </ul>;
}
