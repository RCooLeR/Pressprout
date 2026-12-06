import {defineMessages} from "../../../desk-language-packs";

// Texts of editing presence in the article editor: who else has the article open, where they
// are, the places they hold, take-overs, live merges and exclusive editing.
export const presenceMessages = defineMessages("features/editor/presence/presence-messages", [
  "People editing this article: {names}",
  "{name} (you, in another tab)",
  "Integration key “{client}” of {name}",
  "{client}, on behalf of {name}",
  "Integration key",
  "Agent",
  "Editing {place}",
  "Viewing the article",
  "Saved revision {revision}",
  "the title",
  "the slug",
  "the whole article",
  "block {number}",
  "a block",
  "a custom field",
  "{name} is editing here",
  "{name} is editing here. Take over to change it.",
  "Take over",
  "{name} took over {place}. Your edits there are still in your draft.",
  "{name} saved revision {revision}. Their changes are merged into your draft.",
  "{name} saved revision {revision}. The editor shows it.",
  "{name} saved revision {revision} while you were editing",
  "Choose a value where you both changed the same place, then save.",
  "{name} is editing this article. Editing is paused until they leave or you take over.",
  "You are editing this article. Others can read it until you leave.",
  "Live updates are unavailable. Saving still checks for newer revisions.",
  "Dismiss",
]);
