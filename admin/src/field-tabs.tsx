// Present adjacent fields as tabs within one field scope.
import {useId, useRef, useState} from "react";
import type {KeyboardEvent, ReactNode} from "react";
import type {Field, FieldTab} from "./api";
import {useMessages} from "./desk-language";
import {fieldMessages} from "./custom-field-messages";

interface Tab extends FieldTab {fields: Field[];}
type FieldSection = {field: Field} | {tabs: Tab[]};

/** Partition siblings before applying visibility so hiding a field cannot join tab groups. */
export function fieldSections(fields: Field[]): FieldSection[] {
  const sections: FieldSection[] = [];
  for (const field of fields) {
    const metadata = field.editor_tab;
    if (!metadata) {
      sections.push({field});
      continue;
    }
    const previous = sections.at(-1);
    const previousTabs = previous && "tabs" in previous ? previous.tabs : undefined;
    if (!previousTabs || previousTabs[0].group_id !== metadata.group_id) {
      sections.push({tabs: [{...metadata, fields: [field]}]});
      continue;
    }
    const tab = previousTabs.find(candidate => candidate.id === metadata.id);
    if (tab) tab.fields.push(field);
    else previousTabs.push({...metadata, fields: [field]});
  }
  return sections;
}

/** Keep inactive panels mounted so in-progress input stays with its field. */
export function FieldTabs({tabs}: {tabs: (Tab & {content: ReactNode[]})[]}) {
  const t = useMessages(fieldMessages);
  const prefix = useId();
  const [selected, setSelected] = useState("");
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  const available = tabs.filter(tab => tab.content.some(content => content !== null));
  const active = available.find(tab => tab.id === selected) ?? available[0];
  if (!active) return null;
  const left = tabs[0].placement === "left";
  const tabID = (tab: Tab) => `${prefix}-tab-${tab.id}`;
  const panelID = (tab: Tab) => `${prefix}-panel-${tab.id}`;

  const navigate = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const previous = left ? "ArrowUp" : "ArrowLeft";
    const next = left ? "ArrowDown" : "ArrowRight";
    let target: Tab;
    if (event.key === "Home") target = available[0];
    else if (event.key === "End") target = available[available.length - 1];
    else if (event.key === previous) target = available[(index + available.length - 1) % available.length];
    else if (event.key === next) target = available[(index + 1) % available.length];
    else return;
    event.preventDefault();
    setSelected(target.id);
    buttons.current.get(target.id)?.focus();
  };

  return <div className={left ? "ps-field-tabs-left" : undefined}>
    <div className="ps-field-tab-list" role="tablist" aria-label={t("Field tabs")} aria-orientation={left ? "vertical" : "horizontal"}>
      {available.map((tab, index) => <button type="button" key={tab.id} id={tabID(tab)} role="tab"
        ref={node => {if (node) buttons.current.set(tab.id, node); else buttons.current.delete(tab.id);}}
        aria-selected={tab.id === active.id} aria-controls={panelID(tab)} tabIndex={tab.id === active.id ? 0 : -1}
        className={`ps-field-tab${tab.id === active.id ? " is-active" : ""}`}
        onClick={() => setSelected(tab.id)} onKeyDown={event => navigate(event, index)}>{tab.label}</button>)}
    </div>
    <div className="ps-field-tab-panels">
      {available.map(tab => <div key={tab.id} id={panelID(tab)} role="tabpanel" aria-labelledby={tabID(tab)}
        tabIndex={0} hidden={tab.id !== active.id}
        onInvalid={event => {
          if (tab.id !== active.id && isFirstInvalidControl(event.target)) setSelected(tab.id);
        }}>
        {tab.content}
      </div>)}
    </div>
  </div>;
}

/** Match the first invalid form control in document order, excluding fieldsets. */
export function isFirstInvalidControl(target: EventTarget): target is HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement {
  return (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement || target instanceof HTMLSelectElement) &&
    target.form?.querySelector("input:invalid, textarea:invalid, select:invalid") === target;
}
