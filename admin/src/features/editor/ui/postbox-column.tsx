import {PostBox} from "@rcooler/react-admin";
import type {PostBoxLabels, PostBoxLayoutState} from "@rcooler/react-admin";
import type {ReactNode} from "react";

// A column of postboxes in the reader's order, like react-admin's PostBoxes, but each box keeps
// its own element id and class (links jump to a box, styles and tests find it) and may put
// controls in its header. Product-neutral: an extraction candidate for @rcooler/react-admin
// (PostBoxes could take `id`, `className` and `actions` per box instead).

export interface ColumnBox {
  id: string;
  title: string;
  render: () => ReactNode;
  /** The box element's id, for links that jump to it. */
  anchor?: string;
  className?: string;
  /** Controls in the header, before the handle buttons (a score, a count). */
  actions?: ReactNode;
}

export function PostBoxColumn({boxes, state, labels, label, className}: {
  boxes: readonly ColumnBox[];
  state: PostBoxLayoutState;
  labels?: Partial<PostBoxLabels>;
  /** Accessible name of the column, such as "Article settings". */
  label?: string;
  className?: string;
}) {
  const ids = boxes.map(box => box.id);
  const visible = state.ordered(ids).filter(id => !state.isHidden(id));
  return <div className={className ? `rc-postboxes ${className}` : "rc-postboxes"} role={label ? "region" : undefined} aria-label={label}>
    {visible.map((id, index) => {
      const box = boxes.find(candidate => candidate.id === id);
      if (!box) return null;
      return <PostBox key={id} id={box.anchor} className={box.className} title={box.title} actions={box.actions}
        collapsed={state.isCollapsed(id)} onToggle={() => state.toggle(id)} movable labels={labels}
        onMoveUp={index > 0 ? () => state.move(id, -1, visible) : undefined}
        onMoveDown={index < visible.length - 1 ? () => state.move(id, 1, visible) : undefined}>
        {box.render()}
      </PostBox>;
    })}
  </div>;
}
