import {useState} from "react";

export interface RecoveryConflict {
  key: string; label: string; previous: string; server: string; local: string;
}

// Choices only update the working draft. Saving still checks If-Match, so a
// third editor's intervening revision gets its own comparison.
export function RecoveryConflicts({conflicts, revision, concurrent = false, onApply, onCancel}: {
  conflicts: RecoveryConflict[]; revision: string; onApply: (serverFields: Set<string>) => void; onCancel: () => void;
  concurrent?: boolean;
}) {
  const [choices, setChoices] = useState<Record<string, "local" | "server">>({});
  return <section className="ps-notice" aria-label="Compare overlapping edits">
    <h2>Compare overlapping edits</h2>
    <p>These values also changed in saved revision {revision}. Choose which values to bring into the draft.</p>
    {conflicts.map(item => <fieldset key={item.key}>
      <legend>{item.label}</legend>
      <details><summary>Original value</summary><pre>{item.previous || "(empty)"}</pre></details>
      {(["server", "local"] as const).map(source => <div key={source}>
        <label><input type="radio" name={item.key} checked={choices[item.key] === source}
          onChange={() => setChoices(previous => ({...previous, [item.key]: source}))}/>
          {source === "server" ? "Use saved value" : concurrent ? "Use my value" : "Use recovered value"}</label>
        <pre>{item[source] || "(empty)"}</pre>
      </div>)}
    </fieldset>)}
    <button type="button" disabled={conflicts.some(item => !choices[item.key])}
      onClick={() => onApply(new Set(Object.keys(choices).filter(key => choices[key] === "server")))}>{concurrent ? "Apply choices" : "Apply recovery choices"}</button>
    <button type="button" onClick={onCancel}>{concurrent ? "Back" : "Cancel recovery"}</button>
  </section>;
}
