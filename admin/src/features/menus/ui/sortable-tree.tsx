import {useCallback, useEffect, useRef, useState} from "react";
import type {PointerEvent as ReactPointerEvent, ReactNode} from "react";
import {applyDrop, dropDepths, flattenTree, planDrop} from "./tree-moves";
import type {DropPlan, TreeNode} from "./tree-moves";

// A tree drawn as one indented list that the pointer can reorder, WordPress style: up and down
// picks the place, left and right the level. Sub items travel with their parent and Escape
// cancels. Product-neutral; the keyboard alternative (move buttons) belongs to the rows.

export interface SortableTreeRow<T> {
  node: T;
  depth: number;
  /** Part of the block being dragged. */
  dragged: boolean;
  /** Spread on the element that starts a drag (the row's bar). */
  dragHandle: {onPointerDown: (event: ReactPointerEvent<HTMLElement>) => void};
}

export interface SortableTreeProps<T extends TreeNode<T>> {
  nodes: T[];
  /** Levels allowed, so 4 allows depths 0 to 3. */
  maxDepth: number;
  /** Pixels per level, for the indentation and for reading the pointer's level. */
  indent: number;
  label: string;
  disabled?: boolean;
  className?: string;
  renderRow: (row: SortableTreeRow<T>) => ReactNode;
  /** The text the floating copy shows while dragging. */
  ghostLabel: (node: T) => string;
  onMove: (nodes: T[], moved: {id: string; depth: number}) => void;
}

interface DragState<T> {
  id: string;
  plan: DropPlan<T>;
  /** Document coordinates of the rows left without the block, captured when the drag starts. */
  rows: {top: number; bottom: number}[];
  listTop: number;
  listLeft: number;
  startX: number;
  startDepth: number;
  gap: number;
  depth: number;
  valid: boolean;
  clientX: number;
  clientY: number;
  grabX: number;
  grabY: number;
  width: number;
}

const threshold = 4;
const edge = 48;

export function SortableTree<T extends TreeNode<T>>({nodes, maxDepth, indent, label, disabled, className, renderRow, ghostLabel, onMove}: SortableTreeProps<T>) {
  const list = useRef<HTMLOListElement>(null);
  const [drag, setDrag] = useState<DragState<T>>();
  const dragRef = useRef<DragState<T>>(undefined);
  const pending = useRef<{id: string; x: number; y: number; grabX: number; grabY: number; width: number}>(undefined);
  const latest = useRef({nodes, maxDepth, indent, onMove});
  latest.current = {nodes, maxDepth, indent, onMove};

  const update = useCallback((next: DragState<T> | undefined) => {
    dragRef.current = next;
    setDrag(next);
  }, []);

  const place = useCallback((state: DragState<T>, clientX: number, clientY: number): DragState<T> => {
    const pageY = clientY + window.scrollY;
    let gap = 0;
    while (gap < state.rows.length && (state.rows[gap].top + state.rows[gap].bottom) / 2 < pageY) gap++;
    const range = dropDepths(state.plan, gap, latest.current.maxDepth);
    const wanted = state.startDepth + Math.round((clientX + window.scrollX - state.startX) / latest.current.indent);
    const depth = range ? Math.min(range.max, Math.max(range.min, wanted)) : state.startDepth;
    return {...state, gap, depth, valid: !!range, clientX, clientY};
  }, []);

  const begin = useCallback((clientX: number, clientY: number) => {
    const start = pending.current;
    const element = list.current;
    if (!start || !element) return;
    const plan = planDrop(latest.current.nodes, start.id);
    if (!plan) return;
    const boxes = new Map<string, DOMRect>();
    for (const row of element.querySelectorAll<HTMLElement>(":scope > [data-tree-id]")) {
      boxes.set(row.dataset.treeId ?? "", row.getBoundingClientRect());
    }
    const listBox = element.getBoundingClientRect();
    const rows = plan.rest.map(item => {
      const box = boxes.get(item.node.id);
      return {top: (box?.top ?? 0) + window.scrollY, bottom: (box?.bottom ?? 0) + window.scrollY};
    });
    update(place({id: start.id, plan, rows, listTop: listBox.top + window.scrollY, listLeft: listBox.left + window.scrollX,
      startX: start.x + window.scrollX, startDepth: plan.block[0].depth, gap: 0, depth: plan.block[0].depth, valid: false,
      clientX, clientY, grabX: start.grabX, grabY: start.grabY, width: start.width}, clientX, clientY));
  }, [place, update]);

  const finish = useCallback((commit: boolean) => {
    const state = dragRef.current;
    pending.current = undefined;
    update(undefined);
    if (!commit || !state || !state.valid) return;
    latest.current.onMove(applyDrop(state.plan, state.gap, state.depth), {id: state.id, depth: state.depth});
  }, [update]);

  useEffect(() => {
    const move = (event: PointerEvent) => {
      const start = pending.current;
      if (!start) return;
      if (!dragRef.current) {
        if (Math.hypot(event.clientX - start.x, event.clientY - start.y) < threshold) return;
        begin(event.clientX, event.clientY);
        return;
      }
      event.preventDefault();
      if (event.clientY < edge) window.scrollBy(0, -16);
      else if (event.clientY > window.innerHeight - edge) window.scrollBy(0, 16);
      update(place(dragRef.current, event.clientX, event.clientY));
    };
    const up = () => { if (pending.current) finish(true); };
    const cancel = () => { if (pending.current) finish(false); };
    const key = (event: KeyboardEvent) => {
      if (event.key === "Escape" && dragRef.current) {
        event.preventDefault();
        finish(false);
      }
    };
    window.addEventListener("pointermove", move, {passive: false});
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", cancel);
      window.removeEventListener("keydown", key);
    };
  }, [begin, finish, place, update]);

  useEffect(() => { if (disabled) finish(false); }, [disabled, finish]);

  const flat = flattenTree(nodes);
  const draggedIDs = new Set(drag?.plan.block.map(item => item.node.id) ?? []);
  const handleFor = (id: string) => ({
    onPointerDown: (event: ReactPointerEvent<HTMLElement>) => {
      if (disabled || event.button !== 0 || (event.target as HTMLElement).closest("button, a, input, select, textarea, label")) return;
      // Touch drags start from the grip only, so a swipe elsewhere still scrolls the page.
      if (event.pointerType === "touch" && !(event.target as HTMLElement).closest("[data-tree-grip]")) return;
      if (event.pointerType === "mouse") event.preventDefault();
      const box = event.currentTarget.getBoundingClientRect();
      pending.current = {id, x: event.clientX, y: event.clientY, grabX: event.clientX - box.left, grabY: event.clientY - box.top, width: box.width};
    },
  });
  const indicator = drag && (() => {
    const before = drag.rows[drag.gap - 1];
    const after = drag.rows[drag.gap];
    const top = after ? after.top - 4 : before ? before.bottom + 2 : 0;
    return {top: top - drag.listTop, left: drag.depth * indent};
  })();
  const dragged = drag && flat.find(item => item.node.id === drag.id);

  return <div className={`rc-sortable-tree${drag ? " is-dragging" : ""}${className ? ` ${className}` : ""}`}>
    <ol ref={list} className="rc-sortable-tree-list" aria-label={label}>
      {flat.map(({node, depth}) => <li key={node.id} data-tree-id={node.id} data-depth={depth}
        className={`rc-sortable-tree-row${draggedIDs.has(node.id) ? " is-dragged" : ""}`}
        style={{marginInlineStart: depth * indent}}>
        {renderRow({node, depth, dragged: draggedIDs.has(node.id), dragHandle: handleFor(node.id)})}
      </li>)}
    </ol>
    {indicator && <div className={`rc-sortable-tree-drop${drag.valid ? "" : " is-invalid"}`} aria-hidden="true"
      style={{top: indicator.top, insetInlineStart: indicator.left, ["--rc-sortable-tree-offset" as string]: `${indicator.left}px`}}/>}
    {drag && dragged && <div className="rc-sortable-tree-ghost" aria-hidden="true"
      style={{left: drag.clientX - drag.grabX, top: drag.clientY - drag.grabY, width: Math.min(drag.width, 420)}}>
      {ghostLabel(dragged.node)}{drag.plan.block.length > 1 && <span className="rc-sortable-tree-ghost-count"> +{drag.plan.block.length - 1}</span>}
    </div>}
  </div>;
}
