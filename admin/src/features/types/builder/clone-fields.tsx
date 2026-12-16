// "Clone fields": ACF's clone field, done as a copy. Pressprout pins every field to one group's
// versioned schema, so a clone copies the chosen fields (with their sub-fields) under new
// identities; later edits to either group stay separate.
import {useEffect, useId, useState} from "react";
import {errorText} from "../../../api";
import type {Field} from "../../../api";
import {newID} from "../../../blocks";
import {useMessages} from "../../../desk-language";
import {readGroup} from "../types-api";
import type {FieldGroupSummary} from "../types-api";
import {typesMessages} from "../types-messages";
import {copyFields, nilID, parentOf, subtreeIDs} from "./schema-model";

const sourceKey = (source: FieldGroupSummary) => `${source.location}/${source.key}`;

/** The copies for a target group; private groups drop references and public or role policies. */
export function cloneSelection(source: readonly Field[], selected: readonly string[], target: readonly Field[], references: boolean, makeID = newID): Field[] {
  const chosen = new Set<string>();
  for (const id of selected) for (const member of subtreeIDs(source, id)) chosen.add(member);
  if (!references) {
    for (const field of source) {
      if (chosen.has(field.id) && field.kind === "reference") for (const member of subtreeIDs(source, field.id)) chosen.delete(member);
    }
  }
  const picked = source.filter(field => chosen.has(field.id));
  const siblings = new Set(target.filter(field => parentOf(field) === nilID).map(field => field.key));
  const copies = copyFields(picked, {parent: nilID, siblingKeys: siblings, newID: makeID, keySuffix: "clone"});
  if (references) return copies;
  return copies.map(field => ({...field, public: undefined, filterable: undefined, searchable: undefined, translation_policy: undefined}));
}

export function CloneFields({sources, references, target, limit, onClone, onCancel}: {
  sources: readonly FieldGroupSummary[]; references: boolean; target: readonly Field[]; limit: number;
  onClone: (copies: Field[]) => void; onCancel: () => void;
}) {
  const t = useMessages(typesMessages);
  const id = useId();
  const [chosen, setChosen] = useState(sources[0] ? sourceKey(sources[0]) : "");
  const [fields, setFields] = useState<Field[] | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [problem, setProblem] = useState("");
  useEffect(() => {
    const source = sources.find(candidate => sourceKey(candidate) === chosen);
    setFields(null); setSelected([]); setProblem("");
    if (!source) return;
    const request = new AbortController();
    readGroup(source, request.signal).then(group => { if (!request.signal.aborted) setFields(group.fields); },
      error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [chosen]);
  const topLevel = (fields ?? []).filter(field => parentOf(field) === nilID);
  const chosenIDs = !references && fields ? new Set(selected.flatMap(root => [...subtreeIDs(fields, root)])) : undefined;
  const skipped = fields?.filter(field => field.kind === "reference" && chosenIDs?.has(field.id)) ?? [];
  const copies = fields ? cloneSelection(fields, selected, target, references) : [];
  return <section className="ps-fg-clone" aria-labelledby={`${id}-title`}>
    <h3 id={`${id}-title`}>{t("Clone fields from another group")}</h3>
    <p className="ps-muted">{t("Cloning copies the fields with new identities. Later edits to either group stay separate.")}</p>
    <label>{t("Source field group")}<select aria-label={t("Source field group")} value={chosen} onChange={event => setChosen(event.target.value)}>
      {sources.map(source => <option key={sourceKey(source)} value={sourceKey(source)}>{source.title}</option>)}
    </select></label>
    {problem && <p className="ps-notice" role="alert"><span lang="en">{problem}</span></p>}
    {!fields && !problem && chosen && <p role="status">{t("Loading fields…")}</p>}
    {fields && (topLevel.length ? <fieldset className="ps-field">
      <legend>{t("Fields to clone")}</legend>
      {topLevel.map(field => <label className="ps-checkbox" key={field.id}>
        <input type="checkbox" checked={selected.includes(field.id)} onChange={event => setSelected(event.target.checked
          ? [...selected, field.id] : selected.filter(other => other !== field.id))}/>
        {field.label || field.key} <code>{field.key}</code>
      </label>)}
      <p className="ps-muted">{t("Sub-fields come along with their parent.")}</p>
      {skipped.length > 0 && <p className="ps-muted" role="status">{t("References are left out: this group keeps its fields private.")}{" "}
        {skipped.map(field => field.label || field.key).join(", ")}</p>}
    </fieldset> : <p className="ps-muted">{t("This group has no fields to clone.")}</p>)}
    <div className="ps-actions">
      <button type="button" className="ps-primary" disabled={!copies.length || copies.length > limit} onClick={() => onClone(copies)}>{t("Clone selected fields")}</button>
      <button type="button" onClick={onCancel}>{t("Cancel")}</button>
    </div>
  </section>;
}
