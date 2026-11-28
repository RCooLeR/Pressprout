import {richHTMLLimits} from "./rich-html";
import {defineMessages} from "./desk-language-packs";

const {maxSourceBytes, maxNodes, maxDepth} = richHTMLLimits;
export const sizeProblem = `The HTML would exceed ${maxSourceBytes / 1024} KiB.` as const;
export const nodesProblem = `The field would exceed ${maxNodes.toLocaleString("en-US")} content nodes.` as const;
export const depthProblem = `The formatting would exceed ${maxDepth} levels of HTML nesting.` as const;
export type RichHTMLLimitProblem = typeof sizeProblem | typeof nodesProblem | typeof depthProblem;

export const richEditorMessages = defineMessages({
  "Paragraph text":"Текст абзацу",
  "Quotation text": "Текст цитати",
  "Rich text": "Форматований текст",
  "Item text": "Текст пункту",
  "Heading text": "Текст заголовка",
  "This text uses formatting that the visual editor does not display.": "Цей текст містить форматування, якого немає у візуальному редакторі.",
  "This text uses formatting that the visual editor cannot edit. Use Edit JSON to inspect or update it.": "Візуальний редактор не підтримує форматування цього тексту. Скористайтеся командою «Редагувати JSON», щоб переглянути або змінити його.",
  "Empty": "Порожньо",
  "Enter text": "Введіть текст",
  "Loading text editor…": "Завантажуємо текстовий редактор…",
  "The text editor could not load. Use HTML source to continue editing, or save your changes and reload the desk.": "Не вдалося завантажити текстовий редактор. Продовжте редагування у вихідному HTML або збережіть зміни й оновіть сторінку.",
  "The text editor could not load. Use Edit JSON to continue editing, or save your changes and reload the desk.": "Не вдалося завантажити текстовий редактор. Скористайтеся командою «Редагувати JSON» або збережіть зміни й оновіть сторінку.",
  "Bold": "Жирний",
  "Italic": "Курсив",
  "Strikethrough": "Закреслений",
  "Code": "Код",
  "Superscript": "Верхній індекс",
  "Subscript": "Нижній індекс",
  "Link": "Посилання",
  "Hard break": "Розрив рядка",
  "Undo": "Скасувати дію",
  "Redo": "Повторити дію",
  "{label} formatting": "Форматування — {label}",
  "{label} structure": "Структура — {label}",
  "{label} editing mode": "Режим редагування — {label}",
  "{label} · HTML source": "{label} · Вихідний HTML",
  "Edit link": "Редагування посилання",
  "Link URL": "Адреса посилання",
  "Apply link": "Застосувати посилання",
  "Remove link": "Видалити посилання",
  "Cancel": "Скасувати",
  "Enter a safe link URL.": "Введіть безпечну адресу посилання.",
  "Open link in": "Відкривати посилання",
  "Browser default": "Як налаштовано в браузері",
  "Current tab": "У поточній вкладці",
  "New tab": "У новій вкладці",
  "Link relationship": "Зв’язок посилання",
  "Separate relationship names with spaces. Start each name with an ASCII letter or digit. Use only ASCII letters, digits, dots, underscores, or hyphens. Remove opener.": "Розділяйте назви зв’язків пробілами. Починайте кожну назву з латинської літери або цифри. Використовуйте лише латинські літери, цифри, крапки, підкреслення або дефіси. Видаліть opener.",
  "List start": "Початковий номер списку",
  "Apply list start": "Застосувати початковий номер",
  "Enter a whole number from -2,147,483,648 to 2,147,483,647.": "Введіть ціле число від −2 147 483 648 до 2 147 483 647.",
  "Text style": "Стиль тексту",
  "Paragraph": "Абзац",
  "Heading {level}": "Заголовок {level}",
  "Block quote": "Блок цитати",
  "Bulleted list": "Маркований список",
  "Numbered list": "Нумерований список",
  "Add list item": "Додати пункт списку",
  "Indent list item": "Збільшити відступ пункту",
  "Outdent list item": "Зменшити відступ пункту",
  "Visual": "Візуальний редактор",
  "HTML source": "Вихідний HTML",
  "This HTML has content that the visual editor cannot preserve. Edit the HTML source to use the visual editor.": "Цей HTML містить елементи, які візуальний редактор не може зберегти. Відредагуйте вихідний HTML, щоб скористатися візуальним редактором.",
  "Try a smaller edit or switch to HTML source.": "Спробуйте внести меншу зміну або перейдіть до вихідного HTML.",
}, {pl: {
  "Paragraph": "Akapit",
  "Rich text": "Tekst formatowany",
  "Numbered list": "Lista numerowana",
  "Bulleted list": "Lista punktowana",
  "Heading text": "Treść nagłówka",
  "Paragraph text": "Treść akapitu",
}});

export const richHTMLLimitMessages = {
  [sizeProblem]: `Розмір HTML перевищить ${maxSourceBytes / 1024} КіБ.`,
  [nodesProblem]: `Кількість вузлів вмісту перевищить ${maxNodes.toLocaleString("uk")}.`,
  [depthProblem]: `Глибина вкладеності HTML перевищить ${maxDepth} рівні.`,
};
