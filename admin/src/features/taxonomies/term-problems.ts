import type {TermProblem} from "./term-api";
import type {taxonomiesMessages} from "./taxonomies-messages";

type Translate = (key: Extract<keyof typeof taxonomiesMessages, string>, values?: Readonly<Record<string, string | number>>) => string;

/** A refused save in words; deletion problems name the term and are worded by their screen. */
export function problemMessage(t: Translate, problem: TermProblem): string {
  switch (problem.kind) {
    case "changed": return t("Someone saved this term after you opened it. Keep your edits on top of the saved version, or use the saved version.");
    case "translation-exists": return t("This term already has a translation in that language. Open it to edit it.");
    case "slug-taken": return t("That slug is already used in this language. Enter another slug.");
    case "parent": return t("Choose a parent that is neither this category nor one of its subcategories.");
    case "missing": return t("This term no longer exists.");
    case "in-use": return t("Deleting a term keeps its articles. A term still used by the current version of an article or by a menu cannot be deleted.");
    case "other": return problem.message;
  }
}
