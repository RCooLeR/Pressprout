import {useLayoutEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import {PostBox} from "@rcooler/react-admin";
import type {PostBoxLabels, PostBoxLayoutState} from "@rcooler/react-admin";

// Postboxes in two columns, as on the WordPress dashboard. Product-neutral: an extraction
// candidate for @rcooler/react-admin beside PostBoxes.
//
// Both columns form one sequence in the layout's order, split by a column break that is stored
// like a box. Moving a box up or down swaps it with its visible neighbour, so moving down from
// the bottom of the first column puts it at the top of the second, and the reading order stays
// the order of the boxes. When the screen is narrow the columns stack and the sequence reads the
// same. Hidden boxes keep their places.

export interface ColumnBox {
  id: string;
  title: string;
  render: () => ReactNode;
}

export interface PostBoxColumnsProps {
  /** The boxes of each column in their default order; the reader's layout overrides it. */
  columns: readonly [readonly ColumnBox[], readonly ColumnBox[]];
  state: PostBoxLayoutState;
  /** The id that stands for the column break in the stored order. */
  breakId: string;
  labels?: Partial<PostBoxLabels>;
  /** Accessible names of the two columns. */
  columnLabels: readonly [string, string];
  /** Prefix of each box's element id: `${idPrefix}${box.id}`. */
  idPrefix: string;
  className?: string;
}

/** The stored order of the boxes and the break, with every box the order does not know yet. */
export function columnSequence(state: Pick<PostBoxLayoutState, "ordered">, columns: PostBoxColumnsProps["columns"], breakId: string) {
  return state.ordered([...columns[0].map(box => box.id), breakId, ...columns[1].map(box => box.id)]);
}

/** Splits the visible sequence at the break; a missing break leaves every box in the first column. */
export function splitColumns(sequence: readonly string[], breakId: string, hidden: (id: string) => boolean): [string[], string[]] {
  const visible = sequence.filter(id => id === breakId || !hidden(id));
  const at = visible.indexOf(breakId);
  return at < 0 ? [visible, []] : [visible.slice(0, at), visible.slice(at + 1)];
}

/** How far to move a box in the full sequence to pass its visible neighbour, or 0 at either end. */
export function moveDelta(sequence: readonly string[], id: string, direction: -1 | 1, breakId: string, hidden: (id: string) => boolean) {
  const visible = sequence.filter(item => item === breakId || !hidden(item));
  const at = visible.indexOf(id);
  const neighbour = visible[at + direction];
  if (at < 0 || neighbour === undefined) return 0;
  return sequence.indexOf(neighbour) - sequence.indexOf(id);
}

export function PostBoxColumns({columns, state, breakId, labels, columnLabels, idPrefix, className}: PostBoxColumnsProps) {
  const sequence = columnSequence(state, columns, breakId);
  const boxes = new Map([...columns[0], ...columns[1]].map(box => [box.id, box]));
  const hidden = (id: string) => state.isHidden(id);
  const [first, second] = splitColumns(sequence, breakId, hidden);
  const visible = [...first, ...second];
  // A box that moves to the other column mounts again; its move button keeps the focus.
  const [moved, setMoved] = useState<{id: string; direction: -1 | 1}>();
  const root = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!moved) return;
    const handles = [...root.current?.querySelectorAll<HTMLButtonElement>(`#${CSS.escape(idPrefix + moved.id)} .rc-postbox-handle`) ?? []];
    const preferred = handles[moved.direction < 0 ? 0 : 1];
    (preferred && !preferred.disabled ? preferred : handles.find(handle => !handle.disabled))?.focus();
    setMoved(undefined);
  }, [moved, idPrefix]);
  const move = (id: string, direction: -1 | 1) => {
    const delta = moveDelta(sequence, id, direction, breakId, hidden);
    if (!delta) return;
    state.move(id, delta, sequence);
    setMoved({id, direction});
  };
  const column = (ids: readonly string[], index: 0 | 1) => <div className="rc-postboxes ps-postbox-column" role="region"
    aria-label={columnLabels[index]} data-empty={ids.length === 0 || undefined}>
    {ids.map(id => {
      const box = boxes.get(id);
      if (!box) return null;
      const place = visible.indexOf(id);
      return <PostBox key={id} id={idPrefix + id} title={box.title} labels={labels} collapsed={state.isCollapsed(id)}
        onToggle={() => state.toggle(id)} movable
        onMoveUp={place > 0 ? () => move(id, -1) : undefined}
        onMoveDown={place < visible.length - 1 ? () => move(id, 1) : undefined}>
        {box.render()}
      </PostBox>;
    })}
  </div>;
  return <div ref={root} className={["ps-postbox-columns", className].filter(Boolean).join(" ")}>
    {column(first, 0)}
    {column(second, 1)}
  </div>;
}
