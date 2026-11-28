import type {ReactNode} from "react";

// The overview's boxes and how the reader's layout is kept. The layout (order, collapsed and
// hidden boxes) lives in this browser under one key, like the edit screen's boxes.

export const overviewLayoutKey = "pressprout.desk.overview.boxes";
/** The column break stored in the layout order between the first and the second column. */
export const columnBreak = "column-break";
/** The Needs attention strip: hidden through Screen options like a box, never moved. */
export const attentionStrip = "attention";

export type OverviewWidgetID = "glance" | "activity" | "draft" | "health" | "analytics";

export interface OverviewWidget {
  id: OverviewWidgetID;
  title: string;
  /** The default column: 0 first, 1 second. */
  column: 0 | 1;
  render: () => ReactNode;
}
