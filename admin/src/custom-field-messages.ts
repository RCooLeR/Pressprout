import {defineMessages, definePlural, deskPlural, fillDeskMessage} from "./desk-language-packs";
import type {DeskLocale, PluralCatalog} from "./desk-language-packs";

export const fieldMessages = defineMessages("custom-field-messages", [
  "Needed before publishing.",
  "Enter a signed 64-bit integer.",
  "Value must be at least {min}.",
  "Value must be at most {max}.",
  "Enter valid JSON.",
  "{label} needs at least {count}.",
  "{label} allows at most {count}.",
  "Add {count} more {label} {rows} to reach the minimum of {minimum}.",
  "{label} layout",
  "No layouts available",
  "Add {label} row",
  "Remove a row to add another layout. {label} has reached its maximum of {maximum}.",
  "{label} has reached its maximum of {maximum}.",
  "Could not load custom fields.",
  "Null",
  "(Empty)",
  "Choose an option",
  "Stored value: {value}",
  "Currency",
  "Add image to {label}",
  "Add article to {label}",
  "Explicitly cleared",
  "{label} image {number}",
  "{label} article {number}",
  "Move {item} up",
  "Move {item} down",
  "Remove {item}",
  "Choose image",
  "Replace image",
  "Remove image",
  "Choose file",
  "Replace file",
  "Remove file",
  "No image selected",
  "No file selected",
  "Use this image",
  "Use this file",
  "Use this video",
  "Choose video",
  "Remove video",
  "Replace video",
  "No video selected",
  "Add to gallery",
  "Unavailable version {id}",
  "Loading details…",
  "Could not load the details.",
  "Move up",
  "Move down",
  "Remove",
  "Remove {label} clear",
  "Clear {label}",
  "{label} · Row {number}",
  "Row {number}",
  "Fill in {label}.",
  "Use default",
  "Use default for {label}",
  "{label} layout is hidden by field conditions.",
  "Move row up",
  "Move row down",
  "Remove row",
  "Remove value",
  "Add {label}",
  "{action} (required)",
  "Custom fields",
  "Retry article details",
  "Retry media details",
  "Field tabs",
  "Address",
  "Enter a web address or a path on this site.",
  "Link text",
  "Open in a new tab",
  "Yes",
  "No",
  "Add {label} module",
  "Add a row at position {position}",
  "Duplicate {name}",
  "Remove {name}",
  "Expand all",
  "Collapse all",
  "has errors",
  "Move {name}",
  "{name} moved to position {position} of {count}.",
  "No modules yet.",
  "No rows yet.",
  "Limit reached ({count} of {maximum})",
  "Add a module at position {position}",
  "Layouts of {label}",
  "Search layouts",
  "No layout matches.",
]);

export function fillFieldMessage(template: string, values: Record<string, string>) {
  return fillDeskMessage(template,values);
}

const nouns = {
  row: definePlural("custom-field-messages", {one:"row",other:"rows"}),
  image: definePlural("custom-field-messages", {one:"image",other:"images"}),
  article: definePlural("custom-field-messages", {one:"article",other:"articles"}),
} satisfies Record<string,PluralCatalog>;

export function fieldCount(locale: DeskLocale, count: number, noun: keyof typeof nouns, alwaysPlural = false) {
  if (locale === "en") return `${count} ${fieldNoun(locale, count, noun, alwaysPlural)}`;
  return `${count.toLocaleString(locale)} ${fieldNoun(locale, count, noun)}`;
}

export function fieldNoun(locale: DeskLocale, count: number, noun: keyof typeof nouns, alwaysPlural = false) {
  if (locale === "en") return noun + (count === 1 && !alwaysPlural ? "" : "s");
  return deskPlural(locale,nouns[noun],count);
}
