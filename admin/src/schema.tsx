import {useEffect, useMemo, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText, writeJSON} from "./api";
import type {ContentType, Definition, Field, TypeSchema} from "./api";
import {move, newID} from "./blocks";
import {TypeTools} from "./type-tools";
import {editorDefaultProblem, FieldDefaultEditor, translateEditorDefaultProblem} from "./field-default";
import {ConditionalDefaultEditor, conditionalDefaultProblem, translateConditionalDefaultProblem} from "./conditional-field-defaults";
import {reusableSectionType} from "./sections";
import {useDeskLanguage, useMessages} from "./desk-language";
import {schemaMessages} from "./schema-messages";
import type {SchemaMessage} from "./schema-messages";

const kinds = ["text", "integer", "decimal", "price", "boolean", "date", "instant", "reference", "json", "container"] as const;
const textEditors = [
  ["", "Single line"],
  ["textarea", "Multiline"],
  ["html_source", "Rich text (WYSIWYG)"],
  ["code", "Code"],
  ["color", "Color picker"],
] as const;
const nilID = "00000000-0000-0000-0000-000000000000";
const fieldsPerPage = 50;
const fieldElementID = (field: Field) => `schema-field-${field.id}`;
const lookupText = (value: string) => value.normalize("NFC").toLowerCase();
const clearLookup = {value: "", matches: null};
const hasTextEditor = (field: Field) => field.kind === "text" && !field.choice_list && !field.choices?.length;
const editRoleID = /^(?:admin|editor|publisher|translator|custom:[a-z][a-z0-9-]{0,39})$/;

function canSearchField(field: Field, fields: ReadonlyMap<string,Field>) {
  if (!field.public || field.kind !== "text" || field.text_editor && field.text_editor !== "textarea") return false;
  const seen = new Set([field.id]);
  let child = field;
  while (child.parent_id && child.parent_id !== nilID) {
    const parent = fields.get(child.parent_id);
    if (!parent || parent.kind !== "container" || seen.has(parent.id)) return false;
    if (!parent.parent_id || parent.parent_id === nilID) return !!parent.one_layout && child.layout === "layout";
    seen.add(parent.id);
    child = parent;
  }
  return false;
}

function removeInvalidSearchOptIns(fields: Field[]) {
  const byID = new Map(fields.map(field=>[field.id,field]));
  return fields.map(field=>field.searchable && !canSearchField(field,byID) ? {...field,searchable:undefined} : field);
}

type SchemaProblem = {kind: "validation"; detail: string; field?: string} | {kind: "request" | "refresh"; detail: string};
type SchemaNotice = "Schema updated." | "Reusable sections enabled.";

function fieldProblem(field: Field, byID:ReadonlyMap<string,Field>): string {
  const length = (value: string) => new TextEncoder().encode(value).length;
  if (!field.key || length(field.key) > 128 || /[\0\p{Cs}]/u.test(field.key)) return "Enter a key of at most 128 UTF-8 bytes.";
  if (field.label && (Array.from(field.label).length > 160 || /[\p{Cc}\p{Cs}]/u.test(field.label))) return "Enter a label of at most 160 characters without control characters.";
  if (field.kind === "container" && (!field.layout || length(field.layout) > 64 || /[\0\p{Cs}]/u.test(field.layout))) return "Enter a layout of at most 64 UTF-8 bytes.";
  for (const rows of [field.min_rows, field.max_rows, field.layout_min_rows, field.layout_max_rows]) {
    if (rows !== undefined && (!Number.isInteger(rows) || rows < 0 || rows > 10000)) return "Use whole row limits from 0 to 10,000.";
  }
  if ((field.max_rows && (field.min_rows ?? 0) > field.max_rows) ||
      (field.layout_max_rows && (field.layout_min_rows ?? 0) > field.layout_max_rows)) return "The minimum rows exceed the maximum.";
  if (field.max_length !== undefined && (!Number.isInteger(field.max_length) || field.max_length < 0 || field.max_length > 2 * 1024 * 1024)) return "Use a whole, nonnegative maximum length up to 2,097,152.";
  if (field.edit_roles?.some(role => !editRoleID.test(role)) || new Set(field.edit_roles).size !== (field.edit_roles?.length ?? 0)) {
    return "Use valid, distinct role IDs.";
  }
  return editorDefaultProblem(field) || conditionalDefaultProblem(field,byID);
}

function rebaseSchema(base: Definition, local: Definition, latest: Definition): Definition {
  // IDs anchor the merge so a rename or reorder cannot hide a concurrently added field.
  const prior = new Map((base.fields ?? []).map(field => [field.id, field]));
  const mine = new Map((local.fields ?? []).map(field => [field.id, field]));
  const theirs = new Map((latest.fields ?? []).map(field => [field.id, field]));
  const orderChanged = [...mine.keys()].filter(id => prior.has(id)).join() !== [...prior.keys()].join();
  const order = orderChanged ? new Set([...mine.keys(), ...theirs.keys()]) : new Set([...theirs.keys(), ...mine.keys()]);
  const fields: Field[] = [];
  for (const id of order) {
    const old = prior.get(id);
    const localField = mine.get(id);
    const latestField = theirs.get(id);
    if (old && localField && latestField) {
      const editRoles = writeJSON(localField.edit_roles) === writeJSON(old.edit_roles) ? latestField.edit_roles : localField.edit_roles;
      const hideRestricted = localField.hide_when_restricted === old.hide_when_restricted
        ? latestField.hide_when_restricted : localField.hide_when_restricted;
      fields.push({...latestField,
        key: localField.key === old.key ? latestField.key : localField.key,
        label: localField.label === old.label ? latestField.label : localField.label,
        filterable: localField.filterable === old.filterable ? latestField.filterable : localField.filterable,
        public: localField.public === old.public ? latestField.public : localField.public,
        searchable: localField.searchable === old.searchable ? latestField.searchable : localField.searchable,
        text_editor: hasTextEditor(latestField) && localField.text_editor !== old.text_editor ? localField.text_editor : latestField.text_editor,
        translation_policy: localField.translation_policy === old.translation_policy ? latestField.translation_policy : localField.translation_policy,
        editor_default: writeJSON(localField.editor_default) === writeJSON(old.editor_default) ? latestField.editor_default : localField.editor_default,
        conditional_defaults: writeJSON(localField.conditional_defaults) === writeJSON(old.conditional_defaults)
          ? latestField.conditional_defaults : localField.conditional_defaults,
        edit_roles: editRoles,
        hide_when_restricted: editRoles?.length ? hideRestricted : undefined,
      });
    } else if (latestField ?? localField) {
      fields.push((latestField ?? localField)!);
    }
  }
  return {...latest, fields:removeInvalidSearchOptIns(fields)};
}

function FieldEditRoles({field, disabled, update}: {
  field: Field; disabled: boolean; update: (changes: Partial<Field>) => void;
}) {
  const t = useMessages(schemaMessages);
  const [input, setInput] = useState<string>();
  return <>
    <label>{t("Field edit roles")}
      <input value={input ?? field.edit_roles?.join(", ") ?? ""} disabled={disabled} onBlur={() => setInput(undefined)}
        onChange={event => {
          const value = event.target.value;
          const roles = value.split(",").map(role => role.trim()).filter(Boolean);
          setInput(value);
          update({edit_roles: roles.length ? roles : undefined, hide_when_restricted: roles.length ? field.hide_when_restricted : undefined});
        }}/>
    </label>
    <p className="ps-muted">{t("Enter role IDs separated by commas, such as editor, translator, custom:copy-editor. Leave blank to inherit. Administrators can always edit.")}</p>
    {!!field.edit_roles?.length && <label className="ps-checkbox">
      <input type="checkbox" checked={!!field.hide_when_restricted} disabled={disabled}
        onChange={event => update({hide_when_restricted: event.target.checked || undefined})}/>
      {t("Hide from roles that cannot edit")}
    </label>}
  </>;
}

export function SchemaEditor({types, onSaved, onDirty}: {types: ContentType[]; onSaved: () => void; onDirty: (dirty: boolean) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(schemaMessages);
  const [requested, select] = useState("");
  const selected = requested || types[0]?.type_id || "";
  const [current, setCurrent] = useState<TypeSchema | null>(null);
  const [draft, setDraft] = useState<Definition | null>(null);
  const [conflict, setConflict] = useState<TypeSchema | null>(null);
  const [problem, setProblem] = useState<SchemaProblem>();
  const [notice, setNotice] = useState<SchemaNotice>();
  const [busy, setBusy] = useState(false);
  const [requestedPage, setRequestedPage] = useState(0);
  const [lookup, setLookup] = useState<{value: string; matches: Set<string> | null}>(clearLookup);
  const [focusField, setFocusField] = useState<string>();
  const dirty = !!current && !!draft && writeJSON(current.definition) !== writeJSON(draft);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);

  useEffect(() => {
    let active = true;
    if (!selected) return;
    setCurrent(null); setDraft(null); setConflict(null); setProblem(undefined);
    setRequestedPage(0); setLookup(clearLookup); setFocusField(undefined);
    api<TypeSchema>(`/types/${selected}`).then(result => {
      if (active) { setCurrent(result); setDraft(result.definition); }
    }, error => { if (active) setProblem({kind:"request", detail:errorText(error)}); });
    return () => { active = false; };
  }, [selected]);

  useEffect(() => {
    if (!focusField) return;
    document.getElementById(focusField)?.focus();
    setFocusField(undefined);
  }, [focusField]);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!draft || !current) return;
    for (const [index, field] of (draft.fields ?? []).entries()) {
      const message = fieldProblem(field,byID);
      if (message) {
        showField(field, index);
        setProblem({kind:"validation", field:field.label || field.key, detail:message});
        setNotice(undefined);
        return;
      }
    }
    setBusy(true); setProblem(undefined); setNotice(undefined);
    try {
      const result = await api<TypeSchema>(`/types/${selected}`, "PUT", draft, current.version);
      setCurrent(result); setDraft(result.definition); onSaved(); setNotice("Schema updated.");
    } catch (error) {
      setProblem({kind:"request", detail:errorText(error)});
      if (error instanceof APIError && error.status === 412) {
        try { setConflict(await api<TypeSchema>(`/types/${selected}`)); }
        catch (refreshError) { setProblem({kind:"refresh", detail:errorText(refreshError)}); }
      }
    } finally { setBusy(false); }
  };

  const fields = draft?.fields ?? [];
  const paged = fields.length > fieldsPerPage || (current?.definition.fields?.length ?? 0) > fieldsPerPage;
  const filtered = paged && lookup.matches !== null;
  const visibleFields = fields.map((field, index) => ({field, index})).filter(({field}) => !filtered || lookup.matches?.has(field.id));
  const lastPage = Math.max(0, Math.ceil(visibleFields.length / fieldsPerPage) - 1);
  const page = Math.min(requestedPage, lastPage);
  const offset = page * fieldsPerPage;
  const pageFields = paged ? visibleFields.slice(offset, offset + fieldsPerPage) : visibleFields;
  const findFields = (value: string) => {
    const query = lookupText(value.trim());
    // Snapshot matches so editing the label or key keeps that field in view.
    const matches = query ? new Set(fields.filter(field =>
      lookupText(field.key).includes(query) || lookupText(field.label ?? "").includes(query)
    ).map(field => field.id)) : null;
    setLookup({value, matches}); setRequestedPage(0);
  };
  const showField = (field: Field, index: number) => {
    setLookup(clearLookup); setRequestedPage(Math.floor(index / fieldsPerPage)); setFocusField(fieldElementID(field));
  };
  const existingIDs = useMemo(() => new Set(current?.definition.fields?.map(field => field.id)), [current?.definition.fields]);
  const {byID, containers} = useMemo(() => {
    const definitions = draft?.fields ?? [];
    return {
      byID: new Map(definitions.map(field => [field.id, field])),
      containers: definitions.filter(field => field.kind === "container"),
    };
  }, [draft?.fields]);
  const setFields = (next: Field[]) => { if (draft) setDraft({...draft, fields:removeInvalidSearchOptIns(next)}); };
  const copyGroup = (group: Field) => {
    const ids = new Map([[group.id,newID()]]);
    const children = new Map<string,Field[]>();
    for (const field of fields) {
      const parent = field.parent_id ?? nilID;
      children.set(parent,[...(children.get(parent) ?? []),field]);
    }
    const pending = [group.id];
    while (pending.length) {
      for (const child of children.get(pending.pop()!) ?? []) {
        if (ids.has(child.id)) return;
        ids.set(child.id,newID());
        pending.push(child.id);
      }
    }
    if (fields.length+ids.size > 1024) return;
    const siblingKeys = new Set((children.get(group.parent_id ?? nilID) ?? []).map(field=>field.key));
    let base = "";
    const utf8 = new TextEncoder();
    for (const character of group.key) {
      if (utf8.encode(base+character).length>110) break;
      base += character;
    }
    let key = base+"_copy";
    for (let suffix = 2; siblingKeys.has(key); suffix++) key = base+"_copy_"+suffix;
    const tabs = new Map<string,string>();
    const tabID = (id: string) => {
      if (!tabs.has(id)) tabs.set(id,newID());
      return tabs.get(id)!;
    };
    const rewriteConditions = (conditions: Field["conditions"]) => conditions?.map(alternatives=>
      alternatives.map(rule=>({...rule,field_id:ids.get(rule.field_id) ?? rule.field_id})));
    const copied = fields.filter(field=>ids.has(field.id)).map(field=>({
      ...field, id:ids.get(field.id)!,
      key:field.id===group.id ? key : field.key,
      label:field.id===group.id ? t("Copy of {label}",{label:[...(field.label || field.key)].slice(0,145).join("")}) : field.label,
      parent_id:ids.get(field.parent_id ?? nilID) ?? field.parent_id,
      required:undefined,min_rows:undefined,layout_min_rows:undefined,
      conditions:rewriteConditions(field.conditions),
      conditional_defaults:field.conditional_defaults?.map(rule=>({...rule,when:rewriteConditions(rule.when)!})),
      editor_tab:field.editor_tab && {...field.editor_tab,id:tabID(field.editor_tab.id),group_id:tabID(field.editor_tab.group_id)},
    }));
    setFields([...fields,...copied]);
    showField(copied.find(field=>field.id===ids.get(group.id))!,fields.length+copied.findIndex(field=>field.id===ids.get(group.id)));
  };
  const patch = (index: number, value: Partial<Field>) => setFields(fields.map((field, offset) => offset === index ? {...field, ...value} : field));
  const moveField = (field: Field, from: number, to: number) => {
    setFields(move(fields, from, to));
    if (paged && Math.floor(to / fieldsPerPage) !== page) showField(field, to);
  };
  const addField = () => {
    const field = {id: newID(), key: "", kind: "text"};
    setFields([...fields, field]);
    if (paged || fields.length === fieldsPerPage) showField(field, fields.length);
  };
  const locked = busy || !!conflict;
  const enableSections = async () => {
    setBusy(true); setProblem(undefined); setNotice(undefined);
    try {
      const result = await api<{type_id:string}>("/sections/enable", "POST");
      onSaved(); select(result.type_id);
      setNotice("Reusable sections enabled.");
    } catch (error) { setProblem({kind:"request", detail:errorText(error)}); }
    finally { setBusy(false); }
  };
  const knownMessage = (detail: string) => Object.hasOwn(schemaMessages, detail) ? t(detail as SchemaMessage) : undefined;
  const problemText = () => {
    if (!problem) return null;
    const detail = knownMessage(problem.detail);
    if (problem.kind === "validation") {
      return t("{field}: {detail}", {field:problem.field || t("New field"),
        detail:detail ?? translateConditionalDefaultProblem(locale,problem.detail) ?? translateEditorDefaultProblem(locale, problem.detail)});
    }
    return <>{problem.kind === "refresh" && <>{t("Could not load the newer schema.")} </>}
      {detail ?? <span lang="en">{problem.detail}</span>}
      {problem.kind === "refresh" && <> {t("Your changes are still here.")}</>}
    </>;
  };
  return <section lang={locale} aria-labelledby="schema-heading">
    <div className="ps-page-heading"><div><h1 id="schema-heading">{t("Content types")}</h1><p className="ps-muted">{t("Manage the fields available to editors.")}</p></div>
      <a className="ps-schema-jump" href="#type-management-heading">{t("Content type tools")}</a>
    </div>
    {problem && <p className="ps-notice" role="alert">{problemText()}</p>}
    {notice && <p className="ps-notice ps-success" role="status">{t(notice)}</p>}
    {conflict && <section className="ps-notice" aria-labelledby="schema-conflict">
      <h2 id="schema-conflict">{t("A newer schema is available")}</h2>
      <p>{t("Current schema version is {version}. Review your changes before submitting them against that version.",
        {version:String(conflict.version)})}</p>
      <div className="ps-actions">
        <button type="button" onClick={() => {
          if (current && draft) setDraft(rebaseSchema(current.definition, draft, conflict.definition));
          setCurrent(conflict); setConflict(null); setProblem(undefined);
        }}>{t("Keep my edits")}</button>
        <button type="button" onClick={() => { setCurrent(conflict); setDraft(conflict.definition); setConflict(null); setProblem(undefined); }}>{t("Use latest schema")}</button>
      </div>
    </section>}
    <div className="ps-schema-workspace">
      <div className="ps-panel ps-schema-active">
        <label>{t("Content type")}<select aria-label={t("Content type")} value={selected} disabled={!types.length || busy} onChange={event => {
          if (!dirty || window.confirm(t("Leave this schema without saving your edits?"))) {
            setNotice(undefined);
            select(event.target.value);
          }
        }}><option value="" disabled>{t("Select a type")}</option>{types.map(type => <option key={type.type_id} value={type.type_id}>{type.label}</option>)}</select></label>
        {!types.length && <p className="ps-muted">{t("No types are registered.")}</p>}
        {!!selected && !draft && !problem && <p role="status">{t("Loading schema…")}</p>}
        {draft?.key === reusableSectionType && <p>{t("Reusable sections use native fragment blocks in the article editor.")}</p>}
        {draft && current && draft.key !== reusableSectionType && <form onSubmit={event => void save(event)}>
          <div className="ps-section-heading"><h2>{t("{label} fields", {label:draft.label})}</h2><span className="ps-muted">{t("Version {version}", {version:String(current.version)})}</span></div>
          {fields.length === 0 && <p className="ps-muted">{t("This type has no custom fields.")}</p>}
          {paged && <>
            <div className="ps-actions">
              <label>{t("Find fields by label or key")}<input type="search" value={lookup.value} onChange={event => findFields(event.target.value)}
                onKeyDown={event => {if (event.key === "Enter") event.preventDefault();}} /></label>
              {lookup.value && <button type="button" onClick={() => findFields("")}>{t("Clear search")}</button>}
            </div>
            <nav className="ps-actions" aria-label={t("Schema field pages")}>
              <button type="button" disabled={page === 0} onClick={() => setRequestedPage(0)}>{t("First page")}</button>
              <button type="button" disabled={page === 0} onClick={() => setRequestedPage(page - 1)}>{t("Previous page")}</button>
              <span role="status">{visibleFields.length ? t("Fields {first}–{last} of {count}",
                {first:offset + 1, last:offset + pageFields.length, count:visibleFields.length}) : t("No matching fields.")}</span>
              <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(page + 1)}>{t("Next page")}</button>
              <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(lastPage)}>{t("Last page")}</button>
            </nav>
            {filtered && visibleFields.length > 0 && <p className="ps-muted">{t("Clear search to reorder fields.")}</p>}
          </>}
          {pageFields.map(({field, index}) => {
            const existing = existingIDs.has(field.id);
            const fixed = locked || existing;
            const parentID = field.parent_id || nilID;
            const parent = byID.get(parentID);
            const layoutChoice = field.kind === "container" && parent?.one_layout;
            const minimum = !field.reference_list ? "Minimum rows" : field.reference_editor === "image" ? "Minimum images" : "Minimum articles";
            const maximum = !field.reference_list ? "Maximum rows" : field.reference_editor === "image" ? "Maximum images" : "Maximum articles";
            const referenceMode = field.reference_list ? `${field.reference_editor}_list` : field.reference_editor ?? "";
            return <fieldset className="ps-field" key={field.id} id={fieldElementID(field)} tabIndex={-1}>
            <legend>{field.label || field.key || t("New field")}</legend>
            <div className="ps-form-row">
              <label>{t("Key")}<input value={field.key} required disabled={locked} maxLength={128} onChange={event => patch(index, {key: event.target.value})} /></label>
              <label>{t("Label")}<input value={field.label ?? ""} disabled={locked} maxLength={320} onChange={event => patch(index, {label: event.target.value || undefined})}/></label>
              <label>{t("Kind")}<select aria-label={t("Kind")} value={field.kind} disabled={fixed} onChange={event => patch(index, {kind: event.target.value, layout: undefined, min_rows: undefined, max_rows: undefined, layout_min_rows: undefined, layout_max_rows: undefined, max_length: undefined, text_editor: undefined, editor_default: undefined, conditional_defaults: undefined, reference_editor: undefined, reference_list: undefined, public: event.target.value === "reference" ? undefined : field.public})}>
                {fixed ? <option value={field.kind}>{knownMessage(field.kind) ?? field.kind}</option> : kinds.map(kind => <option key={kind} value={kind}>{t(kind)}</option>)}
              </select></label>
              {hasTextEditor(field) && <label>{t("Text editor")}<select aria-label={t("Text editor")} value={field.text_editor ?? ""} disabled={locked} onChange={event => {
                const selection = textEditors.find(([value]) => value === event.target.value);
                if (selection) patch(index, {text_editor: selection[0] || undefined});
              }}>
                {textEditors.map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
              </select></label>}
              <label>{t("Parent")}<select aria-label={t("Parent")} value={parentID} disabled={fixed} onChange={event => {
                const parentID = event.target.value;
                const flexible = byID.get(parentID)?.one_layout;
                patch(index, {parent_id: parentID, layout_min_rows: flexible ? field.layout_min_rows : undefined,
                  layout_max_rows: flexible ? field.layout_max_rows : undefined});
              }}>
                {fixed ? <option value={parentID}>{parentID === nilID ? t("Top level") : parent?.label || parent?.key || parentID}</option> : <>
                  <option value={nilID}>{t("Top level")}</option>
                  {containers.map(other => other.id !== field.id && <option key={other.id} value={other.id}>{other.label || other.key || other.id}</option>)}
                </>}
              </select></label>
              {field.kind === "container" && <label>{t("Layout")}<input value={field.layout ?? ""} required disabled={locked || existing} onChange={event => patch(index, {layout: event.target.value})} /></label>}
              {(field.kind === "container" || field.reference_list) && <>
                {(!field.reference_list || existing) && <label>{t(minimum)}<input type="number" min={0} max={10000} value={field.min_rows || ""} disabled={locked || existing} onChange={event => patch(index, {min_rows: Number(event.target.value) || undefined})} /></label>}
                <label>{t(maximum)}<input type="number" min={0} max={10000} value={field.max_rows || ""} disabled={locked || existing} onChange={event => patch(index, {max_rows: Number(event.target.value) || undefined})} /></label>
              </>}
              {layoutChoice && <>
                <label>{t("Minimum rows of this layout")}<input type="number" min={0} max={field.layout_max_rows || 10000} value={field.layout_min_rows || ""}
                  disabled={locked || existing} onChange={event => patch(index, {layout_min_rows: Number(event.target.value) || undefined})} /></label>
                <label>{t("Maximum rows of this layout")}<input type="number" min={field.layout_min_rows || 0} max={10000} value={field.layout_max_rows || ""}
                  disabled={locked || existing} onChange={event => patch(index, {layout_max_rows: Number(event.target.value) || undefined})} /></label>
              </>}
              {field.kind === "text" && <label>{t("Max length")}<input type="number" min={0} value={field.max_length || ""} disabled={locked || existing} onChange={event => patch(index, {max_length: Number(event.target.value) || undefined})} /></label>}
              {field.kind === "reference" && <label>{t("Reference editor")}<select aria-label={t("Reference editor")} value={referenceMode} disabled={locked || (existing && field.reference_list)}
                onChange={event => {
                  const mode = event.target.value;
                  if (mode === "article_list" || mode === "image_list") {
                    patch(index, {reference_editor: mode === "image_list" ? "image" : "article", reference_list: true,
                      public: undefined});
                  } else {
                    patch(index, {reference_editor: mode === "article" || mode === "image" || mode === "file" ? mode : undefined,
                      reference_list: undefined, min_rows: undefined, max_rows: undefined, public: undefined});
                  }
                }}>
                <option value="">{t("UUID")}</option><option value="article">{t("Article picker")}</option>
                {(!existing || field.reference_list) && <option value="article_list">{t("Ordered article list")}</option>}
                {(!existing || field.reference_list) && <option value="image_list">{t("Ordered image gallery")}</option>}
                <option value="image">{t("Image version picker")}</option><option value="file">{t("File version picker")}</option>
              </select></label>}
            </div>
            <FieldDefaultEditor field={field} disabled={locked} update={value => patch(index, {editor_default: value})} />
            <ConditionalDefaultEditor field={field} definitions={byID} disabled={locked}
              update={rules=>patch(index,{conditional_defaults:rules})}/>
            <FieldEditRoles field={field} disabled={locked} update={changes => patch(index, changes)} />
            <div className="ps-actions">
              {field.required && <span className="ps-muted">{t("Required")}</span>}
              <label className="ps-checkbox"><input type="checkbox" checked={!!field.filterable} disabled={locked} onChange={event => patch(index, {filterable: event.target.checked})} /> {t("Filterable")}</label>
              {(field.kind !== "reference" || field.reference_list) && <label className="ps-checkbox"><input type="checkbox" checked={!!field.public} disabled={locked} onChange={event => patch(index, {public: event.target.checked})} /> {t("Public in themes")}</label>}
              {canSearchField(field,byID) && <label className="ps-checkbox">
                <input type="checkbox" checked={!!field.searchable} disabled={locked} onChange={event=>patch(index,{searchable:event.target.checked || undefined})}/>
                {t("Include in reader search when placed in the article body")}
              </label>}
              {field.searchable && <p className="ps-muted">{t("Only published row blocks with public, unrestricted text are searchable.")}</p>}
              {field.reference_list && field.reference_editor === "image" && field.public &&
                <p className="ps-muted">{t("Prepare public inline images for this gallery.")}{parent && <> {t("Its parent fields must also be public in themes.")}</>}</p>}
              {(!field.parent_id || field.parent_id===nilID) && <label>{t("Translation policy")}
                <select value={field.translation_policy || "translated"} disabled={locked}
                  onChange={e=>patch(index,{translation_policy:e.target.value})}>
                  <option value="translated">{t("Translate independently")}</option><option value="copy_once">{t("Copy once")}</option>
                  <option value="shared">{t("Share by edition")}</option>{!field.required && !field.min_rows && <option value="excluded">{t("Source locale only")}</option>}
                </select>
              </label>}
              <button type="button" aria-label={t("Move {key} up", {key:field.key || t("field")})} disabled={locked || filtered || index === 0} onClick={() => moveField(field, index, index - 1)}>↑</button>
              <button type="button" aria-label={t("Move {key} down", {key:field.key || t("field")})} disabled={locked || filtered || index === fields.length - 1} onClick={() => moveField(field, index, index + 1)}>↓</button>
              {field.kind === "container" && field.layout === "group" && !parent?.one_layout && !!field.key && <button type="button"
                disabled={locked || fields.length >= 1024} onClick={()=>copyGroup(field)}>{t("Copy as optional group")}</button>}
              {!existing && <button type="button" className="ps-quiet" disabled={locked} onClick={() => setFields(fields.filter(other => other.id !== field.id))}>{t("Remove")}</button>}
            </div>
          </fieldset>;
          })}
          <div className="ps-actions">
            <button type="button" disabled={locked} onClick={addField}>{t("Add field")}</button>
            <button type="submit" className="ps-primary" disabled={locked || !dirty}>{t("Save schema")}</button>
          </div>
        </form>}
      </div>
      <section className="ps-schema-management" aria-labelledby="type-management-heading">
        <h2 id="type-management-heading" tabIndex={-1}>{t("Content type tools")}</h2>
        <TypeTools selected={selected} disabled={busy || !!dirty || !!conflict} onApplied={schema => {
          select(schema.definition.type_id); setCurrent(schema); setDraft(schema.definition); setNotice(undefined);
          setRequestedPage(0); setLookup(clearLookup); onSaved();
        }} />
        {!types.some(type => type.key === reusableSectionType) && <button type="button" disabled={locked || dirty}
          onClick={() => void enableSections()}>{t("Enable reusable sections")}</button>}
      </section>
    </div>
  </section>;
}
