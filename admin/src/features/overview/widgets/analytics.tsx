import type {Session} from "../../../api";
import type {OverviewWidget} from "../overview-widgets";

// Analytics widget hook.
//
// The wave 4 Analytics session documents a summary endpoint for this overview, planned as
// GET /api/v1/analytics/summary: views for the last 7 UTC days, the previous 7 days' total,
// the top 3 articles and whether collection is enabled, for readers with site.operate. Until that
// endpoint is merged the hook returns null: the overview requests nothing, draws no box and
// lists nothing in Screen options. It never shows sample numbers.
//
// To connect it once the endpoint exists:
// 1. Describe the response in overview-api.ts and add its address to overviewPaths().
// 2. Render it in a component that reads the address with useSummary(path) and shows
//    LoadProblem with Retry when the request fails, like the other widgets.
// 3. Return {id: "analytics", title, column: 1, render} here when the reader may see analytics
//    (session.can_operate today), and null otherwise. The overview places the box at the end of
//    the second column, and the reader's layout keeps it wherever they move it.
export function analyticsWidget(session: Session, title: string): OverviewWidget | null {
  void session;
  void title;
  return null;
}
