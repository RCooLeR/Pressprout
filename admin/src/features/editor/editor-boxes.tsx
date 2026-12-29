import {ScreenOptions} from "@rcooler/react-admin";
import type {PostBoxLayoutState} from "@rcooler/react-admin";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {ColumnBox} from "./ui/postbox-column";
import {defaultLayoutKey, updateEditorPreferences, useEditorPreferences} from "./editor-preferences";
import type {BoxLayout, EditorPreferences} from "./editor-preferences";

// The edit screen's boxes, laid out per account like the familiar per-screen box settings and kept
// on the server: each content type has its own order, collapsed, opened and hidden boxes, and a
// type without its own starts from the account's default layout. Boxes keep their order inside
// their own column: the sidebar ("side"), the field groups after the title or under the editor
// (inside the draft form) and the boxes after them ("advanced").

/** Boxes that start collapsed until the reader opens them: tools, revisions and raw data. */
export const startCollapsed = ["tools", "revisions", "field-data"];

/** Boxes that start hidden until the reader turns them on in Screen options: the raw field values. */
export const startHidden = ["field-data"];

export interface EditorBoxes extends PostBoxLayoutState {
  /** Opens a collapsed box, for links and validation that need its contents. */
  expand: (id: string) => void;
}

const without = (items: readonly string[] | undefined, id: string) => (items ?? []).filter(item => item !== id);
const withItem = (items: readonly string[] | undefined, id: string) => items?.includes(id) ? [...items] : [...(items ?? []), id];

/** The layout a type uses: its own, else the account's default. */
export function typeLayout(preferences: EditorPreferences, typeID: string): BoxLayout {
  return (typeID ? preferences.boxes?.[typeID] : undefined) ?? preferences.boxes?.[defaultLayoutKey] ?? {};
}

/** Pure layout rules, shared by the hook and its tests. */
export function boxLayoutState(layout: BoxLayout, collapsedByDefault: ReadonlySet<string>, change: (next: (layout: BoxLayout) => BoxLayout) => void,
  hiddenByDefault: ReadonlySet<string> = new Set(startHidden)): EditorBoxes {
  const ordered = (ids: readonly string[]) => {
    const known = (layout.order ?? []).filter(id => ids.includes(id));
    return [...known, ...ids.filter(id => !known.includes(id))];
  };
  const isCollapsed = (id: string) => !!layout.collapsed?.includes(id) || (collapsedByDefault.has(id) && !layout.opened?.includes(id));
  const isHidden = (id: string) => !!layout.hidden?.includes(id) || (hiddenByDefault.has(id) && !layout.shown?.includes(id));
  const toggle = (id: string) => change(current => {
    const closed = !!current.collapsed?.includes(id) || (collapsedByDefault.has(id) && !current.opened?.includes(id));
    return closed
      ? {...current, collapsed: without(current.collapsed, id), opened: collapsedByDefault.has(id) ? withItem(current.opened, id) : without(current.opened, id)}
      : {...current, collapsed: withItem(current.collapsed, id), opened: without(current.opened, id)};
  });
  return {
    layout: {order: layout.order ?? [], collapsed: layout.collapsed ?? [], hidden: layout.hidden ?? []},
    ordered,
    toggle,
    move: (id, delta, ids) => change(current => {
      const known = (current.order ?? []).filter(item => ids.includes(item));
      const order = [...known, ...ids.filter(item => !known.includes(item))];
      const from = order.indexOf(id);
      const to = from + delta;
      if (from < 0 || to < 0 || to >= order.length) return current;
      order.splice(from, 1);
      order.splice(to, 0, id);
      return {...current, order: [...order, ...(current.order ?? []).filter(item => !ids.includes(item))]};
    }),
    setHidden: (id, hidden) => change(current => ({...current,
      hidden: hidden && !hiddenByDefault.has(id) ? withItem(current.hidden, id) : without(current.hidden, id),
      shown: !hidden && hiddenByDefault.has(id) ? withItem(current.shown, id) : without(current.shown, id)})),
    isCollapsed,
    isHidden,
    expand: id => { if (isCollapsed(id)) toggle(id); },
  };
}

/**
 * The account's layout for this type. `collapsedByDefault` lists boxes that start closed (the tool
 * boxes and field groups marked collapsed) until the reader opens them.
 */
export function useEditorBoxes(account: string, typeID: string, collapsedByDefault: readonly string[] = []): EditorBoxes {
  const {preferences} = useEditorPreferences(account);
  const layout = typeLayout(preferences, typeID);
  const defaults = new Set([...startCollapsed, ...collapsedByDefault]);
  return boxLayoutState(layout, defaults, next => updateEditorPreferences(current => ({
    ...current, boxes: {...current.boxes, [typeID || defaultLayoutKey]: next(typeLayout(current, typeID))},
  })));
}

/** Opens the box, brings the element with this id into view and, if asked, opens the box's first disclosure. */
export function revealInBox(boxes: EditorBoxes, boxID: string, elementID: string, openDisclosure = false) {
  boxes.expand(boxID);
  requestAnimationFrame(() => {
    const target = document.getElementById(elementID);
    const details = openDisclosure ? target?.querySelector<HTMLDetailsElement>(".rc-postbox-body details") : undefined;
    if (details) details.open = true;
    target?.scrollIntoView({block: "start"});
    (target?.querySelector<HTMLElement>(".rc-postbox-toggle") ?? target)?.focus({preventScroll: true});
  });
}

/** The Screen options tab: a checkbox per box the reader may hide (Publish stays). */
export function EditorScreenOptions({boxes, state}: {boxes: readonly ColumnBox[]; state: EditorBoxes}) {
  const labels = useAdminPatternLabels();
  return <ScreenOptions label={labels.screenOptions} applyLabel={labels.apply} className="ps-editor-screen-options"
    boxes={{legend: labels.boxes, onToggle: (key, checked) => state.setHidden(key, !checked),
      items: boxes.filter(box => box.id !== "publish").map(box => ({key: box.id, label: box.title, checked: !state.isHidden(box.id)}))}}/>;
}
