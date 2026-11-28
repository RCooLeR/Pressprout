import {defineMessages} from "../../desk-language-packs";

// Deleting articles permanently from Trash (site operators).
export const trashMessages = defineMessages({
  "Delete permanently": "Видалити назавжди",
  "Delete “{title}” permanently": "Видалити «{title}» назавжди",
  "Delete this article permanently?": "Видалити цю статтю назавжди?",
  "Delete {count} articles permanently?": "Видалити статті назавжди ({count})?",
  "This cannot be undone. The articles below are deleted with all their revisions, comments, reviews, schedules and redirects. Menu items that link to them are removed and download packages pinned to them are revoked. Only a record that they existed is kept.":
    "Цю дію не можна скасувати. Наведені статті буде видалено разом з усіма редакціями, коментарями, рецензіями, розкладами та переспрямуваннями. Пункти меню, що ведуть на них, буде прибрано, а пакети завантажень, прив’язані до них, відкликано. Залишиться лише запис про те, що вони існували.",
  "Articles to delete": "Статті для видалення",
  "Cancel": "Скасувати",
  "Close": "Закрити",
  "Deleting…": "Видалення…",
  "Article deleted permanently.": "Статтю видалено назавжди.",
  "{count} articles deleted permanently.": "Видалено назавжди статей: {count}.",
  "Menu items removed: {count}.": "Прибрано пунктів меню: {count}.",
  "Other articles still embed this section, or a worker is delivering its events. Try again later.":
    "Інші статті ще вбудовують цей розділ, або обробник доставляє його події. Спробуйте пізніше.",
} as const, {pl: {
  "Delete permanently": "Usuń trwale",
  "Delete “{title}” permanently": "Usuń trwale „{title}”",
  "Delete this article permanently?": "Usunąć ten artykuł trwale?",
  "Delete {count} articles permanently?": "Usunąć artykuły trwale ({count})?",
  "This cannot be undone. The articles below are deleted with all their revisions, comments, reviews, schedules and redirects. Menu items that link to them are removed and download packages pinned to them are revoked. Only a record that they existed is kept.":
    "Tej operacji nie można cofnąć. Poniższe artykuły zostaną usunięte wraz ze wszystkimi wersjami, komentarzami, recenzjami, harmonogramami i przekierowaniami. Pozycje menu prowadzące do nich zostaną usunięte, a przypięte do nich pakiety do pobrania unieważnione. Zostanie tylko zapis, że istniały.",
  "Articles to delete": "Artykuły do usunięcia",
  "Cancel": "Anuluj",
  "Close": "Zamknij",
  "Deleting…": "Usuwanie…",
  "Article deleted permanently.": "Artykuł usunięto trwale.",
  "{count} articles deleted permanently.": "Usunięto trwale artykuły: {count}.",
  "Menu items removed: {count}.": "Usunięte pozycje menu: {count}.",
  "Other articles still embed this section, or a worker is delivering its events. Try again later.":
    "Inne artykuły nadal osadzają tę sekcję albo proces roboczy dostarcza jej zdarzenia. Spróbuj później.",
}});
