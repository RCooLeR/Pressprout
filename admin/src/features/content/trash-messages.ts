import {defineMessages} from "../../desk-language-packs";

// Deleting articles permanently from Trash (site operators).
export const trashMessages = defineMessages("features/content/trash-messages", [
  "Delete permanently",
  "Delete “{title}” permanently",
  "Delete this article permanently?",
  "Delete {count} articles permanently?",
  "This cannot be undone. The articles below are deleted with all their revisions, comments, reviews, schedules and redirects. Menu items that link to them are removed and download packages pinned to them are revoked. Only a record that they existed is kept.",
  "Articles to delete",
  "Cancel",
  "Close",
  "Deleting…",
  "Article deleted permanently.",
  "{count} articles deleted permanently.",
  "Menu items removed: {count}.",
  "Other articles still embed this section, or a worker is delivering its events. Try again later.",
]);
