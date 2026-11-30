// Where a dragged block lands, for the canvas and the list view. Pointer only: keyboard moves go
// through the move buttons and Alt+Shift+arrows.

/** The data type of a block dragged on the canvas. */
export const blockDragType = "application/x-pressprout-block";

/** The gap a pointer at clientY points at: the index of the first item whose middle is below it. */
export function dropIndex(items: readonly Element[], clientY: number): number {
  const index = items.findIndex(item => {
    const box = item.getBoundingClientRect();
    return clientY < box.top + box.height / 2;
  });
  return index < 0 ? items.length : index;
}

/** The new index of an item dragged from `from` into the gap before item `gap`, or undefined when it stays. */
export function droppedAt(from: number, gap: number): number | undefined {
  const to = gap > from ? gap - 1 : gap;
  return to === from ? undefined : to;
}
