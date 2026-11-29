import {useMemo} from "react";
import type {ListTableLabels, PaginationLabels, PostBoxLabels} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../desk-language";
import {defineMessages, definePlural, deskPlural} from "../desk-language-packs";
import type {PluralCatalog} from "../desk-language-packs";

// The texts of the @rcooler/react-admin components in the desk's languages. Screens pass the
// objects useAdminPatternLabels returns to ListTable, Pagination, BulkActions, PostBox, Notice
// and ScreenOptions instead of translating the same controls again.
export const adminPatternMessages = defineMessages("desk/admin-pattern-labels", [
  "Bulk actions",
  "Apply",
  "Select all",
  "Select {name}",
  "Show more details",
  "Loading…",
  "First page",
  "Previous page",
  "Next page",
  "Last page",
  "Current page",
  "of {count}",
  "Page {page}",
  "Dismiss this notice",
  "Screen options",
  "Columns",
  "Boxes",
  "Pagination",
  "Number of items per page",
  "Toggle panel: {title}",
  "Move {title} box up",
  "Move {title} box down",
]);

const itemCounts: PluralCatalog = definePlural("desk/admin-pattern-labels", {one: "{count} item", other: "{count} items"});

export interface AdminPatternLabels {
  bulkActions: string;
  apply: string;
  dismiss: string;
  screenOptions: string;
  columns: string;
  boxes: string;
  pagination: string;
  perPage: string;
  listTable: ListTableLabels;
  paginationLabels: PaginationLabels;
  postBox: PostBoxLabels;
}

export function useAdminPatternLabels(): AdminPatternLabels {
  const {locale} = useDeskLanguage();
  const t = useMessages(adminPatternMessages);
  return useMemo(() => ({
    bulkActions: t("Bulk actions"),
    apply: t("Apply"),
    dismiss: t("Dismiss this notice"),
    screenOptions: t("Screen options"),
    columns: t("Columns"),
    boxes: t("Boxes"),
    pagination: t("Pagination"),
    perPage: t("Number of items per page"),
    listTable: {
      selectAll: t("Select all"),
      selectRow: name => t("Select {name}", {name}),
      showDetails: t("Show more details"),
      loading: t("Loading…"),
    },
    paginationLabels: {
      first: t("First page"),
      previous: t("Previous page"),
      next: t("Next page"),
      last: t("Last page"),
      currentPage: t("Current page"),
      of: count => t("of {count}", {count}),
      page: page => t("Page {page}", {page}),
      items: count => deskPlural(locale, itemCounts, count),
    },
    postBox: {
      toggle: title => t("Toggle panel: {title}", {title}),
      moveUp: title => t("Move {title} box up", {title}),
      moveDown: title => t("Move {title} box down", {title}),
    },
  }), [t, locale]);
}
