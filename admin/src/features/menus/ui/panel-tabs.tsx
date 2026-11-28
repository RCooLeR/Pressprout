import {useId, useRef} from "react";
import type {KeyboardEvent, ReactNode} from "react";

// Tabs that switch a small panel in place ("Most recent · View all · Search"), with the ARIA
// tab pattern: arrow keys move between tabs, Home and End jump. Product-neutral.

export interface PanelTab {
  key: string;
  label: ReactNode;
}

export function PanelTabs({label, tabs, current, onSelect, children, className}: {
  label: string;
  tabs: readonly PanelTab[];
  current: string;
  onSelect: (key: string) => void;
  children: ReactNode;
  className?: string;
}) {
  const id = useId();
  const buttons = useRef<(HTMLButtonElement | null)[]>([]);
  const keyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const last = tabs.length - 1;
    const next = event.key === "ArrowRight" ? (index === last ? 0 : index + 1)
      : event.key === "ArrowLeft" ? (index === 0 ? last : index - 1)
        : event.key === "Home" ? 0 : event.key === "End" ? last : -1;
    if (next < 0) return;
    event.preventDefault();
    onSelect(tabs[next].key);
    buttons.current[next]?.focus();
  };
  return <div className={`rc-panel-tabs${className ? ` ${className}` : ""}`}>
    <div className="rc-panel-tabs-list" role="tablist" aria-label={label}>
      {tabs.map((tab, index) => {
        const selected = tab.key === current;
        return <button key={tab.key} ref={button => { buttons.current[index] = button; }} type="button" role="tab"
          id={`${id}-tab-${tab.key}`} aria-selected={selected} aria-controls={`${id}-panel`} tabIndex={selected ? 0 : -1}
          className="rc-panel-tab" onClick={() => onSelect(tab.key)} onKeyDown={event => keyDown(event, index)}>{tab.label}</button>;
      })}
    </div>
    <div id={`${id}-panel`} className="rc-panel-tabs-panel" role="tabpanel" aria-labelledby={`${id}-tab-${current}`}>{children}</div>
  </div>;
}
