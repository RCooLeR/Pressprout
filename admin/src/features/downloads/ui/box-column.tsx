import {PostBox} from "@rcooler/react-admin";
import type {PostBoxLabels, PostBoxLayoutState} from "@rcooler/react-admin";
import type {ReactNode} from "react";

// A column of postboxes in the reader's order whose boxes keep an element id, so an address
// (?box=statistics) can open and reach one. Product-neutral and the same idea as the classic
// editor's PostBoxColumn: both are extraction candidates for @rcooler/react-admin, where
// PostBoxes could take an id per box.

export interface ColumnBox {id: string; title: string; render: () => ReactNode; anchor?: string}

export function BoxColumn({boxes, state, labels, label, className}: {
  boxes: readonly ColumnBox[]; state: PostBoxLayoutState; labels?: Partial<PostBoxLabels>; label: string; className?: string;
}) {
  const visible = state.ordered(boxes.map(box => box.id)).filter(id => !state.isHidden(id));
  return <div className={className ? `rc-postboxes ${className}` : "rc-postboxes"} role="region" aria-label={label}>
    {visible.map((id, index) => {
      const box = boxes.find(candidate => candidate.id === id);
      return box && <PostBox key={id} id={box.anchor} title={box.title} collapsed={state.isCollapsed(id)} onToggle={() => state.toggle(id)}
        movable labels={labels} onMoveUp={index > 0 ? () => state.move(id, -1, visible) : undefined}
        onMoveDown={index < visible.length - 1 ? () => state.move(id, 1, visible) : undefined}>
        {box.render()}
      </PostBox>;
    })}
  </div>;
}
