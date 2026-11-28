import {defineMessages, deskPlural} from "./desk-language-packs";
import type {DeskLocale, PluralCatalog} from "./desk-language-packs";

export const classicReviewMessages = defineMessages({
  "Convert WordPress Classic text": "Перетворити текст WordPress Classic",
  "Native blocks added to the working draft. Use Save draft to keep them.": "Нативні блоки додано до робочої чернетки. Натисніть «Зберегти чернетку», щоб зберегти зміни.",
  "Save or undo changes to the body before previewing conversion.": "Збережіть або скасуйте зміни в тексті, перш ніж переглядати перетворення.",
  "Preview Classic conversion": "Переглянути перетворення Classic",
  "Preparing Classic conversion preview…": "Готуємо попередній перегляд перетворення Classic…",
  "Source held. {reason}": "Джерело залишено без змін. {reason}",
  "The draft requires manual review.": "Чернетку потрібно перевірити вручну.",
  "This draft already has native blocks or lacks retained WordPress source.": "Ця чернетка вже містить нативні блоки або в ній немає збереженого джерела WordPress.",
  "The retained source has no prose to convert.": "У збереженому джерелі немає тексту для перетворення.",
  "This source uses WordPress block editor markup.": "У джерелі використано розмітку блокового редактора WordPress.",
  "This source includes WordPress shortcodes.": "Джерело містить шорткоди WordPress.",
  "Some inline formatting or headings have no equivalent native block.": "Для деякого форматування тексту або заголовків немає відповідного нативного блоку.",
  "An image has a link, surrounding markup or attributes the native image block cannot preserve.": "Зображення містить посилання, навколишню розмітку або атрибути, які нативний блок зображення не може зберегти.",
  "A list uses a structure or formatting the native list editor cannot preserve.": "Список має структуру або форматування, яких не може зберегти нативний редактор списків.",
  "The source has unbalanced tags or nested markup the editor cannot preserve.": "У джерелі є непарні теги або вкладена розмітка, яку редактор не може зберегти.",
  "The source has elements outside the supported Classic text, list and image vocabulary.": "Джерело містить непідтримувані елементи тексту, списків або зображень Classic.",
  "The source uses formatting, link options or attributes the editor cannot preserve.": "Джерело містить форматування, параметри посилань або атрибути, які редактор не може зберегти.",
  "The conversion exceeds native document limits.": "Перетворення перевищує обмеження нативного документа.",
  "One or more image selections are unavailable. Choose an eligible media version for each image.": "Одне або кілька вибраних зображень недоступні. Виберіть придатну версію медіафайлу для кожного зображення.",
  "Could not preview Classic conversion.": "Не вдалося переглянути перетворення Classic.",
  "Source line {line}": "Рядок джерела {line}",
  "Tag": "Тег",
  "Attribute": "Атрибут",
  "Map Classic images": "Зіставити зображення Classic",
  "Choose a media version for each image in source order. Each becomes a separate image block. Review the surrounding paragraphs before applying the conversion.": "Виберіть версію медіафайлу для кожного зображення в порядку джерела. Кожне зображення стане окремим блоком. Перегляньте сусідні абзаци, перш ніж застосовувати перетворення.",
  "No alt text in source": "У джерелі немає альтернативного тексту",
  "Empty alt text (decorative)": "Порожній альтернативний текст (декоративне зображення)",
  "Alt text": "Альтернативний текст",
  "Caption": "Підпис",
  "Image {index}: {filename}": "Зображення {index}: {filename}",
  "An administrator can prepare this version in Media for public use.": "Адміністратор може підготувати цю версію до публікації в медіатеці.",
  "Retry image details": "Повторити завантаження відомостей про зображення",
  "Preview mapped conversion": "Переглянути перетворення із зіставленими зображеннями",
  "Proposed native blocks": "Запропоновані нативні блоки",
  "The original WordPress source stays in the draft.": "Початкове джерело WordPress залишається в чернетці.",
  "Use converted blocks": "Використати перетворені блоки"
}, {pl: {
  "Alt text": "Tekst alternatywny",
  "Caption": "Podpis",
}});

const blockCountMessages = {
  en: {one:"{count} editable block.", other:"{count} editable blocks."},
  uk: {
    one:"{count} редагований блок.",
    few:"{count} редаговані блоки.",
    many:"{count} редагованих блоків.",
    other:"{count} редагованого блока.",
  },
  pl: {
    one:"{count} blok do edycji.",
    few:"{count} bloki do edycji.",
    many:"{count} bloków do edycji.",
    other:"{count} bloku do edycji.",
  },
} satisfies PluralCatalog;

export function editableBlockCount(locale: DeskLocale, count: number) {
  return deskPlural(locale,blockCountMessages,count);
}
