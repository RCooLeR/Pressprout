import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {canViewAnalytics} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";

/** The "Stats" row action other lists add for an article, or undefined when the reader may not see statistics. */
export function useAnalyticsRowAction(session: Session) {
  const t = useMessages(analyticsMessages);
  const allowed = canViewAnalytics(session);
  return (contentID: string, title: string) => allowed
    ? {key: "stats", label: t("Stats"), href: deskHref("analytics/articles/" + contentID), ariaLabel: t("Statistics for “{title}”", {title})}
    : undefined;
}
