// An ordered list whose items move one place up or down with icon buttons, announcing each move
// in a polite live region. The caller owns the order and the texts. Product-neutral; an extraction
// candidate for @rcooler/react-admin (keyboard companion to a sortable list).
import {useState} from "react";

export interface ReorderListLabels {
  /** Accessible names of the buttons, also shown as their tooltips. */
  moveUp: (item: string) => string;
  moveDown: (item: string) => string;
  moved: (item: string, position: number) => string;
}

export interface ReorderListProps<Key extends string> {
  items: readonly {key: Key; label: string}[];
  onChange: (keys: Key[]) => void;
  labels: ReorderListLabels;
  disabled?: boolean;
}

function Arrow({up}: {up: boolean}) {
  return <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round"
    strokeLinejoin="round" aria-hidden="true"><path d={up ? "M12 19V5M6 11l6-6 6 6" : "M12 5v14M6 13l6 6 6-6"}/></svg>;
}

export function ReorderList<Key extends string>({items, onChange, labels, disabled}: ReorderListProps<Key>) {
  const [announcement, setAnnouncement] = useState("");
  function move(index: number, direction: -1 | 1) {
    const position = index + direction;
    if (position < 0 || position >= items.length) return;
    const keys = items.map(item => item.key);
    [keys[index], keys[position]] = [keys[position], keys[index]];
    onChange(keys);
    setAnnouncement(labels.moved(items[index].label, position + 1));
  }
  return <>
    <ol className="ps-reorder-list">{items.map((item, index) => <li key={item.key}>
      <span>{item.label}</span>
      <button type="button" className="rc-button" aria-label={labels.moveUp(item.label)} title={labels.moveUp(item.label)}
        aria-disabled={index === 0} disabled={disabled} onClick={() => move(index, -1)}><Arrow up/></button>
      <button type="button" className="rc-button" aria-label={labels.moveDown(item.label)} title={labels.moveDown(item.label)}
        aria-disabled={index === items.length - 1} disabled={disabled} onClick={() => move(index, 1)}><Arrow up={false}/></button>
    </li>)}</ol>
    <p role="status" className="rc-visually-hidden">{announcement}</p>
  </>;
}
