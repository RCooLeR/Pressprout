import {defineMessages, definePlural, deskPlural} from "./desk-language-packs";
import type {DeskLocale, PluralCatalog} from "./desk-language-packs";

export const classicReviewMessages = defineMessages("classic-review-messages", [
  "Convert WordPress Classic text",
  "Native blocks added to the working draft. Use Save draft to keep them.",
  "Save or undo changes to the body before previewing conversion.",
  "Preview Classic conversion",
  "Preparing Classic conversion preview…",
  "Source held. {reason}",
  "The draft requires manual review.",
  "This draft already has native blocks or lacks retained WordPress source.",
  "The retained source has no prose to convert.",
  "This source uses WordPress block editor markup.",
  "This source includes WordPress shortcodes.",
  "Some inline formatting or headings have no equivalent native block.",
  "An image has a link, surrounding markup or attributes the native image block cannot preserve.",
  "A list uses a structure or formatting the native list editor cannot preserve.",
  "The source has unbalanced tags or nested markup the editor cannot preserve.",
  "The source has elements outside the supported Classic text, list and image vocabulary.",
  "The source uses formatting, link options or attributes the editor cannot preserve.",
  "The conversion exceeds native document limits.",
  "One or more image selections are unavailable. Choose an eligible media version for each image.",
  "Could not preview Classic conversion.",
  "Source line {line}",
  "Tag",
  "Attribute",
  "Map Classic images",
  "Choose a media version for each image in source order. Each becomes a separate image block. Review the surrounding paragraphs before applying the conversion.",
  "No alt text in source",
  "Empty alt text (decorative)",
  "Alt text",
  "Caption",
  "Image {index}: {filename}",
  "An administrator can prepare this version in Media for public use.",
  "Retry image details",
  "Preview mapped conversion",
  "Proposed native blocks",
  "The original WordPress source stays in the draft.",
  "Use converted blocks",
]);

const blockCountMessages = definePlural("classic-review-messages", {one:"{count} editable block.", other:"{count} editable blocks."}) satisfies PluralCatalog;

export function editableBlockCount(locale: DeskLocale, count: number) {
  return deskPlural(locale,blockCountMessages,count);
}
