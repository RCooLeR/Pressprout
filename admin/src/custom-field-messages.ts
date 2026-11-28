import {defineMessages, deskPlural, fillDeskMessage} from "./desk-language-packs";
import type {DeskLocale, PluralCatalog} from "./desk-language-packs";

export const fieldMessages = defineMessages({
  "Enter a signed 64-bit integer.": "Введіть 64-бітове ціле число зі знаком.",
  "Enter valid JSON.": "Введіть дійсний JSON.",
  "{label} needs at least {count}.": "Для поля «{label}» потрібно щонайменше {count}.",
  "{label} allows at most {count}.": "Поле «{label}» допускає щонайбільше {count}.",
  "Add {count} more {label} {rows} to reach the minimum of {minimum}.": "Додайте ще {quantity} для макета «{label}», щоб досягти мінімуму ({minimum}).",
  "{label} layout": "Макет поля «{label}»",
  "No layouts available": "Немає доступних макетів",
  "Add {label} row": "Додати рядок до поля «{label}»",
  "Remove a row to add another layout. {label} has reached its maximum of {maximum}.": "Видаліть рядок, щоб додати інший макет. Для поля «{label}» досягнуто максимуму ({maximum}).",
  "{label} has reached its maximum of {maximum}.": "Для макета «{label}» досягнуто максимуму ({maximum}).",
  "Could not load custom fields.": "Не вдалося завантажити користувацькі поля.",
  "Read-only for your role.": "Лише для читання для вашої ролі.",
  "{label} is read-only for your role.": "Для вашої ролі поле «{label}» доступне лише для читання.",
  "Your role cannot remove this row because it may contain restricted fields.": "Ваша роль не може видалити цей рядок, оскільки він може містити поля з обмеженим доступом.",
  "Null": "Порожнє значення (null)",
  "(Empty)": "(Порожньо)",
  "Choose an option": "Виберіть варіант",
  "Stored value: {value}": "Збережене значення: {value}",
  "Currency": "Валюта",
  "Add image to {label}": "Додати зображення до поля «{label}»",
  "Add article to {label}": "Додати статтю до поля «{label}»",
  "Explicitly cleared": "Явно очищено",
  "{label} image {number}": "Зображення {number} у полі «{label}»",
  "{label} article {number}": "Стаття {number} у полі «{label}»",
  "Move {item} up": "Перемістити вгору: {item}",
  "Move {item} down": "Перемістити вниз: {item}",
  "Remove {item}": "Видалити: {item}",
  "Choose image": "Вибрати зображення",
  "Replace image": "Замінити зображення",
  "Remove image": "Вилучити зображення",
  "Choose file": "Вибрати файл",
  "Replace file": "Замінити файл",
  "Remove file": "Вилучити файл",
  "No image selected": "Зображення не вибрано",
  "No file selected": "Файл не вибрано",
  "Use this image": "Використати зображення",
  "Use this file": "Використати файл",
  "Add to gallery": "Додати до галереї",
  "Unavailable version {id}": "Недоступна версія {id}",
  "Loading details…": "Завантаження подробиць…",
  "Could not load the details.": "Не вдалося завантажити подробиці.",
  "Move up": "Перемістити вгору",
  "Move down": "Перемістити вниз",
  "Remove": "Видалити",
  "Remove {label} clear": "Скасувати очищення поля «{label}»",
  "Clear {label}": "Очистити поле «{label}»",
  "{label} · Row {number}": "{label} · Рядок {number}",
  "{label} layout is hidden by field conditions.": "Макет «{label}» приховано за умовами поля.",
  "Move row up": "Перемістити рядок вгору",
  "Move row down": "Перемістити рядок вниз",
  "Remove row": "Видалити рядок",
  "Remove value": "Видалити значення",
  "Add {label}": "Додати значення до поля «{label}»",
  "{action} (required)": "{action} (обов’язково)",
  "Custom fields": "Користувацькі поля",
  "Retry article details": "Повторити завантаження відомостей про статтю",
  "Retry media details": "Повторити завантаження відомостей про медіа",
  "Field tabs": "Вкладки полів",
} as const, {pl: {
  "Choose image": "Wybierz obrazek",
  "Replace image": "Zastąp obrazek",
  "Remove image": "Usuń obrazek",
  "Choose file": "Wybierz plik",
  "Replace file": "Zastąp plik",
  "Remove file": "Usuń plik",
  "No image selected": "Nie wybrano obrazka",
  "No file selected": "Nie wybrano pliku",
  "Use this image": "Użyj obrazka",
  "Use this file": "Użyj pliku",
  "Add to gallery": "Dodaj do galerii",
  "Unavailable version {id}": "Niedostępna wersja {id}",
  "Loading details…": "Wczytywanie szczegółów…",
  "Could not load the details.": "Nie udało się wczytać szczegółów.",
  "Remove": "Usuń",
  "Custom fields": "Pola własne",
  "Add {label}": "Dodaj pole „{label}”",
  "Add {label} row": "Dodaj wiersz w polu „{label}”",
  "{label} · Row {number}": "{label} · Wiersz {number}",
  "Remove row": "Usuń wiersz",
  "Remove value": "Usuń wartość",
  "Move row up": "Przenieś wiersz w górę",
  "Move row down": "Przenieś wiersz w dół",
  "Choose an option": "Wybierz opcję",
  "No layouts available": "Brak dostępnych układów",
  "{label} layout": "Układ pola „{label}”",
  "{label} needs at least {count}.": "Pole „{label}”: wymagane minimum to {count}.",
  "{label} allows at most {count}.": "Pole „{label}”: dopuszczalne maksimum to {count}.",
  "Add {count} more {label} {rows} to reach the minimum of {minimum}.": "Dodaj jeszcze {quantity} w układzie „{label}”, aby osiągnąć minimum ({minimum}).",
  "Field tabs": "Karty pól",
}});

export function fillFieldMessage(template: string, values: Record<string, string>) {
  return fillDeskMessage(template,values);
}

const nouns = {
  row: {
    en:{one:"row",other:"rows"},
    uk:{one:"рядок",few:"рядки",many:"рядків",other:"рядка"},
    pl:{one:"wiersz",few:"wiersze",many:"wierszy",other:"wiersza"},
  },
  image: {
    en:{one:"image",other:"images"},
    uk:{one:"зображення",few:"зображення",many:"зображень",other:"зображення"},
    pl:{one:"obraz",few:"obrazy",many:"obrazów",other:"obrazu"},
  },
  article: {
    en:{one:"article",other:"articles"},
    uk:{one:"статтю",few:"статті",many:"статей",other:"статті"},
    pl:{one:"artykuł",few:"artykuły",many:"artykułów",other:"artykułu"},
  },
} satisfies Record<string,PluralCatalog>;

export function fieldCount(locale: DeskLocale, count: number, noun: keyof typeof nouns, alwaysPlural = false) {
  if (locale === "en") return `${count} ${fieldNoun(locale, count, noun, alwaysPlural)}`;
  return `${count.toLocaleString(locale)} ${fieldNoun(locale, count, noun)}`;
}

export function fieldNoun(locale: DeskLocale, count: number, noun: keyof typeof nouns, alwaysPlural = false) {
  if (locale === "en") return noun + (count === 1 && !alwaysPlural ? "" : "s");
  return deskPlural(locale,nouns[noun],count);
}
