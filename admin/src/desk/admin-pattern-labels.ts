import {useMemo} from "react";
import type {ListTableLabels, PaginationLabels, PostBoxLabels} from "@rcooler/react-admin";
import {useDeskLanguage, useMessages} from "../desk-language";
import {defineMessages, deskPlural} from "../desk-language-packs";
import type {PluralCatalog} from "../desk-language-packs";

// The texts of the @rcooler/react-admin components in the desk's languages. Screens pass the
// objects useAdminPatternLabels returns to ListTable, Pagination, BulkActions, PostBox, Notice
// and ScreenOptions instead of translating the same controls again.
export const adminPatternMessages = defineMessages({
  "Bulk actions": "Масові дії",
  "Apply": "Застосувати",
  "Select all": "Вибрати все",
  "Select {name}": "Вибрати «{name}»",
  "Show more details": "Показати подробиці",
  "Loading…": "Завантаження…",
  "First page": "Перша сторінка",
  "Previous page": "Попередня сторінка",
  "Next page": "Наступна сторінка",
  "Last page": "Остання сторінка",
  "Current page": "Поточна сторінка",
  "of {count}": "з {count}",
  "Page {page}": "Сторінка {page}",
  "Dismiss this notice": "Закрити повідомлення",
  "Screen options": "Налаштування екрана",
  "Columns": "Стовпці",
  "Boxes": "Блоки",
  "Pagination": "Посторінковий перегляд",
  "Number of items per page": "Записів на сторінці",
  "Toggle panel: {title}": "Згорнути або розгорнути блок «{title}»",
  "Move {title} box up": "Перемістити блок «{title}» вище",
  "Move {title} box down": "Перемістити блок «{title}» нижче",
} as const, {pl: {
  "Bulk actions": "Działania zbiorcze",
  "Apply": "Zastosuj",
  "Select all": "Zaznacz wszystko",
  "Select {name}": "Zaznacz „{name}”",
  "Show more details": "Pokaż szczegóły",
  "Loading…": "Wczytywanie…",
  "First page": "Pierwsza strona",
  "Previous page": "Poprzednia strona",
  "Next page": "Następna strona",
  "Last page": "Ostatnia strona",
  "Current page": "Bieżąca strona",
  "of {count}": "z {count}",
  "Page {page}": "Strona {page}",
  "Dismiss this notice": "Zamknij powiadomienie",
  "Screen options": "Opcje ekranu",
  "Columns": "Kolumny",
  "Boxes": "Bloki",
  "Pagination": "Stronicowanie",
  "Number of items per page": "Liczba elementów na stronie",
  "Toggle panel: {title}": "Zwiń lub rozwiń blok „{title}”",
  "Move {title} box up": "Przesuń blok „{title}” wyżej",
  "Move {title} box down": "Przesuń blok „{title}” niżej",
}});

const itemCounts: PluralCatalog = {
  en: {one: "{count} item", other: "{count} items"},
  uk: {one: "{count} запис", few: "{count} записи", many: "{count} записів", other: "{count} запису"},
  pl: {one: "{count} element", few: "{count} elementy", many: "{count} elementów", other: "{count} elementu"},
};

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
