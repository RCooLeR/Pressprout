import {useEffect, useId, useRef, useState} from "react";
import type {KeyboardEvent, ReactNode} from "react";

// A menu button (WAI-ARIA menu pattern): Enter, Space or ArrowDown opens the menu on its first
// item, arrow keys, Home and End move, Escape closes and returns focus, Tab and a click outside
// close it. Product-neutral: an extraction candidate for @rcooler/react-ui.

export interface MenuItem {
  key: string;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  /** A destructive command, drawn in the danger colour after a separator. */
  danger?: boolean;
  /** Keyboard shortcut shown beside the label (display only). */
  shortcut?: string;
  /** Marks the current choice of a set (aria-checked on a menuitemradio). */
  checked?: boolean;
}

export function MenuButton({label, content, items, className, menuLabel, toolbarItem = false, align = "start", disabled = false}: {
  /** The button's accessible name. */
  label: string;
  /** What the button shows; the label when absent. */
  content?: ReactNode;
  items: readonly MenuItem[];
  className?: string;
  /** The menu's accessible name; the button's label when absent. */
  menuLabel?: string;
  /** Takes part in a surrounding RovingToolbar. */
  toolbarItem?: boolean;
  align?: "start" | "end";
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const menuID = useId();
  const focusItem = (which: "first" | "last" | number) => {
    const entries = Array.from(menu.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]:not(:disabled)') ?? []);
    if (!entries.length) return;
    const index = which === "first" ? 0 : which === "last" ? entries.length - 1 : (which + entries.length) % entries.length;
    entries[index].focus();
  };
  useEffect(() => {
    if (!open) return;
    requestAnimationFrame(() => focusItem(pendingFocus.current));
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !menu.current?.contains(event.target) && !button.current?.contains(event.target)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);
  const pendingFocus = useRef<"first" | "last">("first");
  const close = (restore: boolean) => {
    setOpen(false);
    if (restore) button.current?.focus();
  };
  const menuKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const entries = Array.from(menu.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]:not(:disabled)') ?? []);
    const index = entries.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowDown") focusItem(index + 1);
    else if (event.key === "ArrowUp") focusItem(index - 1);
    else if (event.key === "Home") focusItem("first");
    else if (event.key === "End") focusItem("last");
    else if (event.key === "Escape") close(true);
    else if (event.key === "Tab") { setOpen(false); return; }
    else return;
    event.preventDefault();
    event.stopPropagation();
  };
  const plain = items.filter(item => !item.danger), danger = items.filter(item => item.danger);
  const entry = (item: MenuItem) => <button key={item.key} type="button" role={item.checked === undefined ? "menuitem" : "menuitemradio"}
    aria-checked={item.checked} tabIndex={-1} disabled={item.disabled} className={item.danger ? "ps-menu-item ps-menu-danger" : "ps-menu-item"}
    onClick={() => { close(true); item.onSelect(); }}>
    <span>{item.label}</span>{item.shortcut && <kbd aria-hidden="true">{item.shortcut}</kbd>}
  </button>;
  return <div className={className ? `ps-menu-button ${className}` : "ps-menu-button"}>
    <button ref={button} type="button" aria-label={content ? label : undefined} aria-haspopup="menu" aria-expanded={open}
      aria-controls={open ? menuID : undefined} data-toolbar-item={toolbarItem ? "" : undefined} disabled={disabled}
      onClick={() => { pendingFocus.current = "first"; setOpen(!open); }}
      onKeyDown={event => {
        if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          event.preventDefault();
          pendingFocus.current = event.key === "ArrowUp" ? "last" : "first";
          if (open) focusItem(pendingFocus.current); else setOpen(true);
        }
      }}>
      {content ?? label}
    </button>
    {open && <div ref={menu} id={menuID} role="menu" aria-label={menuLabel ?? label} className={`ps-menu ps-menu-${align}`} onKeyDown={menuKeyDown}>
      {plain.map(entry)}
      {danger.length > 0 && plain.length > 0 && <div role="separator" className="ps-menu-separator"/>}
      {danger.map(entry)}
    </div>}
  </div>;
}
