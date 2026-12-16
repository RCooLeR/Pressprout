import {classicBlockLimit, classicItemLimit} from "./classic-document";
import {richHTMLLimits} from "./rich-html";
import {defineMessages, formatDeskNumber} from "./desk-language-packs";
import type {DeskLocale} from "./desk-language-packs";

const {maxSourceBytes, maxNodes, maxDepth} = richHTMLLimits;
export const sizeProblem = `The HTML would exceed ${maxSourceBytes / 1024} KiB.` as const;
export const nodesProblem = `The field would exceed ${maxNodes.toLocaleString("en-US")} content nodes.` as const;
export const depthProblem = `The formatting would exceed ${maxDepth} levels of HTML nesting.` as const;
export const blockProblem = "blocks", itemProblem = "items";
export type RichHTMLLimitProblem = typeof blockProblem | typeof itemProblem | typeof sizeProblem | typeof nodesProblem | typeof depthProblem;

export const richEditorMessages = defineMessages("rich-editor-messages", [
  "Paragraph text",
  "Quotation text",
  "Rich text",
  "Item text",
  "Heading text",
  "This text uses formatting that the visual editor does not display.",
  "This text uses formatting that the visual editor cannot edit. Use Edit JSON to inspect or update it.",
  "Empty",
  "Enter text",
  "Loading text editor…",
  "The text editor could not load. Use HTML source to continue editing, or save your changes and reload the desk.",
  "The text editor could not load. Use Edit JSON to continue editing, or save your changes and reload the desk.",
  "Bold",
  "Italic",
  "Strikethrough",
  "Code",
  "Superscript",
  "Subscript",
  "Link",
  "Hard break",
  "Undo",
  "Redo",
  "{label} formatting",
  "{label} structure",
  "{label} editing mode",
  "{label} · HTML source",
  "Edit link",
  "Link URL",
  "Apply link",
  "Remove link",
  "Cancel",
  "Enter a safe link URL.",
  "Some pasted links were removed because their destinations or attributes are unsupported.",
  "Open link in",
  "Browser default",
  "Current tab",
  "New tab",
  "Link relationship",
  "Separate relationship names with spaces. Start each name with an ASCII letter or digit. Use only ASCII letters, digits, dots, underscores, or hyphens. Remove opener.",
  "List start",
  "Apply list start",
  "Enter a whole number from -2,147,483,648 to 2,147,483,647.",
  "Text style",
  "Paragraph",
  "Heading {level}",
  "Block quote",
  "Bulleted list",
  "Numbered list",
  "Add list item",
  "Indent list item",
  "Outdent list item",
  "Visual",
  "HTML source",
  "This HTML has content that the visual editor cannot preserve. Edit the HTML source to use the visual editor.",
  "Try a smaller edit or switch to HTML source.",
]);

// The limits are values, so a translation follows a changed limit.
export const richHTMLLimitMessages = defineMessages("rich-editor-messages#richHTMLLimitMessages", [
  "The article would exceed {count} blocks.",
  "The article would exceed {count} list items.",
  "The HTML would exceed {size} KiB.",
  "The field would exceed {count} content nodes.",
  "The formatting would exceed {depth} levels of HTML nesting.",
]);

/** A limit problem as a message key and its values in the desk language. */
export function richHTMLLimitMessage(locale: DeskLocale, problem: RichHTMLLimitProblem):
  {key: Extract<keyof typeof richHTMLLimitMessages, string>; values: Record<string, string>} {
  if (problem === blockProblem) return {key: "The article would exceed {count} blocks.", values: {count: formatDeskNumber(locale, classicBlockLimit)}};
  if (problem === itemProblem) return {key: "The article would exceed {count} list items.", values: {count: formatDeskNumber(locale, classicItemLimit)}};
  if (problem === sizeProblem) return {key: "The HTML would exceed {size} KiB.", values: {size: formatDeskNumber(locale, maxSourceBytes / 1024)}};
  if (problem === nodesProblem) return {key: "The field would exceed {count} content nodes.", values: {count: formatDeskNumber(locale, maxNodes)}};
  return {key: "The formatting would exceed {depth} levels of HTML nesting.", values: {depth: formatDeskNumber(locale, maxDepth)}};
}
