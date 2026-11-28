import {useLayoutEffect, useRef} from "react";
import type {KeyboardEvent, ReactNode} from "react";

// A WAI-ARIA toolbar: one Tab stop, arrow keys (Home, End) move between its controls. Controls
// take part when they carry data-toolbar-item; the last focused one keeps the Tab stop.
// Product-neutral: an extraction candidate for @rcooler/react-ui.

const itemSelector = "[data-toolbar-item]:not(:disabled)";

export function focusToolbar(toolbar: HTMLElement | null | undefined) {
  const items = toolbar ? Array.from(toolbar.querySelectorAll<HTMLElement>(itemSelector)) : [];
  (items.find(item => item.tabIndex === 0) ?? items[0])?.focus();
}

export function RovingToolbar({label, className, children, vertical = false}: {
  label: string;
  className?: string;
  children: ReactNode;
  vertical?: boolean;
}) {
  const host = useRef<HTMLDivElement>(null);
  const active = useRef<HTMLElement | null>(null);
  // After every render: exactly one enabled item is tabbable (the last focused, else the first).
  useLayoutEffect(() => {
    const items = Array.from(host.current?.querySelectorAll<HTMLElement>(itemSelector) ?? []);
    const current = items.includes(active.current as HTMLElement) ? active.current : items[0];
    for (const item of items) item.tabIndex = item === current ? 0 : -1;
  });
  const keyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const items = Array.from(host.current?.querySelectorAll<HTMLElement>(itemSelector) ?? []);
    const index = items.indexOf(event.target as HTMLElement);
    if (index < 0 || event.altKey || event.ctrlKey || event.metaKey) return;
    const previous = vertical ? "ArrowUp" : "ArrowLeft", next = vertical ? "ArrowDown" : "ArrowRight";
    const to = event.key === previous ? (index - 1 + items.length) % items.length : event.key === next ? (index + 1) % items.length
      : event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : -1;
    if (to < 0) return;
    event.preventDefault();
    items[to].focus();
  };
  return <div ref={host} role="toolbar" aria-label={label} aria-orientation={vertical ? "vertical" : undefined} className={className}
    onKeyDown={keyDown} onFocus={event => {
      const item = (event.target as HTMLElement).closest<HTMLElement>("[data-toolbar-item]");
      if (item && host.current?.contains(item)) {
        active.current = item;
        for (const other of host.current.querySelectorAll<HTMLElement>(itemSelector)) other.tabIndex = other === item ? 0 : -1;
      }
    }}>
    {children}
  </div>;
}
