// Classic or block editor. A content type picks the default (its "editor" setting); an author may
// switch one article when its content converts without loss, and the account's editor
// preferences on the server remember that choice per article (editor-preferences.ts), like the
// familiar "remember the last editor" behaviour.
import type {EditorChoice} from "../editor-preferences";

export type EditorMode = EditorChoice;

export function editorMode(value: unknown): EditorMode | undefined {
  return value === "classic" || value === "block" ? value : undefined;
}
