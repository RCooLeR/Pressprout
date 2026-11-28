// Classic or block editor. A content type picks the default (its "editor" setting); an author may
// switch one article when its content converts without loss, and this browser remembers that
// choice per article, like the familiar "remember the last editor" behaviour.

export type EditorMode = "classic" | "block";

export const editorModeStorageKey = "pressprout.desk.editor.mode";
const rememberedLimit = 200;

function readChoices(): [string, EditorMode][] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(editorModeStorageKey) ?? "[]");
    return Array.isArray(parsed) ? parsed.filter((entry): entry is [string, EditorMode] => Array.isArray(entry) &&
      typeof entry[0] === "string" && (entry[1] === "classic" || entry[1] === "block")) : [];
  } catch { return []; }
}

export function rememberedMode(articleID: string): EditorMode | undefined {
  return articleID ? readChoices().find(([id]) => id === articleID)?.[1] : undefined;
}

export function rememberMode(articleID: string, mode: EditorMode) {
  if (!articleID) return;
  const choices = [[articleID, mode] as [string, EditorMode], ...readChoices().filter(([id]) => id !== articleID)].slice(0, rememberedLimit);
  try { localStorage.setItem(editorModeStorageKey, JSON.stringify(choices)); }
  catch { /* The choice still holds while the editor stays open. */ }
}

export function editorMode(value: unknown): EditorMode | undefined {
  return value === "classic" || value === "block" ? value : undefined;
}
