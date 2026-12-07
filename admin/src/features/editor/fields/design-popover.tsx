// Design settings of a repeater row drawn as a table line, such as a card: the line has no room for
// a Design tab, so a small button at its end opens the same panel in a popover. A dot on the button
// says the row has settings; its title sums them up.
import {useRef, useState} from "react";
import {Popover} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {designSummary} from "./design-model";
import type {Design, DesignCatalog, DesignMedia, DesignTarget} from "./design-model";
import {DesignPanel, designMessages} from "./design-panel";

export function DesignPopover({name, catalog, target, value, disabled, url, media, onChange}: {
  /** The row's name, as its line is read out. */
  name: string;
  catalog: DesignCatalog; target: DesignTarget; value: Design | undefined; disabled: boolean;
  url?: string; media?: DesignMedia;
  onChange: (next: Design | undefined) => void;
}) {
  const t = useMessages(designMessages);
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const label = t("Design of {name}", {name});
  const summary = designSummary(value, catalog);
  return <>
    <button type="button" ref={anchor} className={`ps-row-design${value ? " is-set" : ""}`} aria-label={label} aria-expanded={open}
      title={summary ? `${label}: ${summary}` : label} onClick={() => setOpen(!open)}>
      <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M12 3a9 9 0 1 0 0 18c1.2 0 1.8-.8 1.8-1.7 0-1.3-1.1-1.6-1.1-2.7 0-.9.7-1.6 1.6-1.6H17a4 4 0 0 0 4-4C21 6.6 17 3 12 3z"/>
        <path d="M7.5 11.5h.01M10 7.5h.01M15 7.5h.01"/>
      </svg>
      {value && <span className="ps-row-design-dot" aria-hidden="true"/>}
    </button>
    {/* The media picker opens over the page, outside the popover: a press in it must not close the panel. */}
    <Popover open={open} anchorRef={anchor} className="ps-design-popover" label={label} placement="bottom-end"
      onClose={() => { if (!document.querySelector(".ps-media-picker-host")) setOpen(false); }}>
      <DesignPanel catalog={catalog} target={target} value={value} disabled={disabled} url={url} media={media} onChange={onChange}/>
    </Popover>
  </>;
}
