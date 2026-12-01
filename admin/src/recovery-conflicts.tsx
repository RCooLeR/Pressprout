import {useState} from "react";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("recovery-conflicts#screen", [
  "Compare overlapping edits",
  "These values also changed in saved revision {revision}. Choose which values to bring into the draft.",
  "Original value",
  "Use saved value",
  "Use my value",
  "Use recovered value",
  "Apply choices",
  "Apply recovery choices",
  "Back",
  "Cancel recovery",
  "(empty)",
  "Title",
  "Slug",
  "Locale",
  "Article body",
  "Custom fields",
  "Categories and tags",
  "Layout",
  "Featured image",
  "Module field {id}",
  "Custom field occurrence {id}",
  "Block {number} ({type})",
]);

const fieldLabels = {title: "Title", slug: "Slug", locale: "Locale", body: "Article body", values: "Custom fields",
  termIDs: "Categories and tags", layoutKey: "Layout", featuredImage: "Featured image"} as const;


export interface RecoveryConflict {
  key: string; label: string; previous: string; server: string; local: string;
}

// Choices only update the working draft. Saving still checks If-Match, so a
// third editor's intervening revision gets its own comparison.
export function RecoveryConflicts({conflicts, revision, concurrent = false, onApply, onCancel}: {
  conflicts: RecoveryConflict[]; revision: string; onApply: (serverFields: Set<string>) => void; onCancel: () => void;
  concurrent?: boolean;
}) {
  const t = useMessages(screenMessages);
  const [choices, setChoices] = useState<Record<string, "local" | "server">>({});
  const conflictLabel = (item: RecoveryConflict) => {
    if (Object.hasOwn(fieldLabels, item.key)) return t(fieldLabels[item.key as keyof typeof fieldLabels]);
    if (item.key.startsWith("override:")) return t("Module field {id}", {id:item.key.slice("override:".length)});
    if (item.key.startsWith("value:")) return t("Custom field occurrence {id}", {id:item.key.slice("value:".length)});
    const block = item.key.startsWith("block:") && /^Block (\d+) \((.*)\)$/.exec(item.label);
    return block ? t("Block {number} ({type})", {number:block[1], type:block[2]}) : item.label;
  };
  return <section className="ps-notice" aria-label={t("Compare overlapping edits")}>
    <h2>{t("Compare overlapping edits")}</h2>
    <p>{t("These values also changed in saved revision {revision}. Choose which values to bring into the draft.", {revision})}</p>
    {conflicts.map(item => <fieldset key={item.key}>
      <legend dir="auto">{conflictLabel(item)}</legend>
      <details><summary>{t("Original value")}</summary><pre dir="auto">{item.previous || t("(empty)")}</pre></details>
      {(["server", "local"] as const).map(source => <div key={source}>
        <label><input type="radio" name={item.key} checked={choices[item.key] === source}
          onChange={() => setChoices(previous => ({...previous, [item.key]: source}))}/>
          {source === "server" ? t("Use saved value") : concurrent ? t("Use my value") : t("Use recovered value")}</label>
        <pre dir="auto">{item[source] || t("(empty)")}</pre>
      </div>)}
    </fieldset>)}
    <button type="button" disabled={conflicts.some(item => !choices[item.key])}
      onClick={() => onApply(new Set(Object.keys(choices).filter(key => choices[key] === "server")))}>{concurrent ? t("Apply choices") : t("Apply recovery choices")}</button>
    <button type="button" onClick={onCancel}>{concurrent ? t("Back") : t("Cancel recovery")}</button>
  </section>;
}
