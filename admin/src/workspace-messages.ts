import {deskPlural} from "./desk-language-packs";
import type {DeskLocale, PluralCatalog} from "./desk-language-packs";

export const workspaceMessages = {
  "Skip to content": "Перейти до вмісту",
  "Workspace": "Робочий простір",
  "Refresh events": "Оновити події",
  "Aegrail Gate": "Aegrail Gate",
  "Overview": "Огляд",
  "Articles": "Статті",
  "All articles": "Усі статті",
  "Return to editor": "Повернутися до редактора",
  "All content types": "Усі типи вмісту",
  "Unpublished changes": "Є неопубліковані зміни",
  "Title": "Назва",
  "Content type": "Тип вмісту",
  "Language": "Мова",
  "Status": "Статус",
  "Reviews": "Рецензування",
  "Contributions": "Внески читачів",
  "Calendar": "Календар",
  "Quality": "Якість",
  "SEO drafts": "Чернетки SEO",
  "Content packages": "Пакети вмісту",
  "Trash": "Кошик",
  "Content types": "Типи вмісту",
  "Navigation": "Навігація",
  "Reading settings": "Налаштування читання",
  "Site options": "Параметри сайту",
  "Categories and tags": "Категорії та теги",
  "Diagnostics": "Діагностика",
  "404 report": "Звіт про помилки 404",
  "Media": "Медіа",
  "Media rights": "Права на медіа",
  "Downloads": "Завантаження",
  "Mail": "Пошта",
  "Users": "Користувачі",
  "Writing guides": "Редакційні настанови",
  "Themes": "Теми",
  "Network": "Мережа",
  "Export my account": "Експортувати дані облікового запису",
  "Sign out": "Вийти",
  "Could not load content types.": "Не вдалося завантажити типи вмісту.",
  "Could not sign out.": "Не вдалося вийти з облікового запису.",
  "Article moved to Trash.": "Статтю переміщено до кошика.",
  "This article is no longer available in Articles.": "Ця стаття більше не доступна в розділі «Статті».",
  "View publication event": "Переглянути подію публікації",
  "New article": "Нова стаття",
  "Search drafts": "Пошук чернеток",
  "Search": "Шукати",
  "Clear search": "Очистити пошук",
  "Could not load articles.": "Не вдалося завантажити статті.",
  "Could not load more articles.": "Не вдалося завантажити наступні статті.",
  "Untitled article": "Стаття без назви",
  "Published": "Опубліковано",
  "Private": "Приватна",
  "Draft": "Чернетка",
  "Loading articles…": "Завантаження статей…",
  "No matching drafts.": "Чернеток за цим запитом не знайдено.",
  "No articles yet.": "Статей ще немає.",
  "Load more": "Завантажити ще",
  "Publishing desk": "Редакційна панель",
  "Choose an article to edit its draft or manage its publication.": "Виберіть статтю, щоб відредагувати чернетку або керувати її публікацією.",
  "Could not load the article.": "Не вдалося завантажити статтю.",
  "Retry article": "Повторити завантаження статті",
  "Loading article…": "Завантаження статті…",
  "Leave without saving your changes?": "Вийти без збереження змін?"
};

export type ArticleRemovalNotice = "Article moved to Trash." | "This article is no longer available in Articles.";

const articleCounts = {
  en: {
    one: "Showing {count} article",
    other: "Showing {count} articles",
  },
  uk: {
    one: "Показано {count} статтю",
    few: "Показано {count} статті",
    many: "Показано {count} статей",
    other: "Показано {count} статті",
  },
  pl: {
    one: "Wyświetlono {count} artykuł",
    few: "Wyświetlono {count} artykuły",
    many: "Wyświetlono {count} artykułów",
    other: "Wyświetlono {count} artykułu",
  },
} satisfies PluralCatalog;

export function displayedArticleCount(locale: DeskLocale, count: number) {
  return deskPlural(locale,articleCounts,count);
}
