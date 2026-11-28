import {ScreenOptions, usePostBoxLayout} from "@rcooler/react-admin";
import type {PostBoxLayoutState} from "@rcooler/react-admin";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {ColumnBox} from "./ui/postbox-column";

// The edit screen's boxes: one layout for every article type, remembered in this browser like
// the familiar per-screen box settings. Boxes keep their order inside their own column: the
// sidebar ("side"), the field groups under the editor ("normal", inside the draft form) and
// the boxes after them ("advanced").

export const editorBoxStorageKey = "pressprout.desk.editor.boxes";

/** Boxes that start collapsed until the reader opens them: tools and raw data. */
const startCollapsed = ["tools", "field-data"];

export interface EditorBoxes extends PostBoxLayoutState {
  /** Opens a collapsed box, for links and validation that need its contents. */
  expand: (id: string) => void;
}

export function useEditorBoxes(): EditorBoxes {
  const state = usePostBoxLayout({storageKey: editorBoxStorageKey, initial: {collapsed: startCollapsed}});
  return {...state, expand: id => { if (state.isCollapsed(id)) state.toggle(id); }};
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
