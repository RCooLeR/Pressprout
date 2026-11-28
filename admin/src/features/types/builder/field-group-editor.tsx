// The field group builder: the fields of one group (a content type's schema, an options page, the
// terms of a taxonomy or user profiles) as ACF-style rows with their settings, saved as one new
// version. It keeps the schema editor's safeguards: validation before saving, a reviewed merge
// when someone saved a newer version, paging and search for long groups.
import {useEffect, useMemo, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {APIError, canonicalJSON, errorText, writeJSON} from "../../../api";
import type {Definition, Field, SchemaFieldGroup} from "../../../api";
import {move, newID} from "../../../blocks";
import {translateConditionalDefaultProblem} from "../../../conditional-field-defaults";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {translateEditorDefaultProblem} from "../../../field-default";
import {schemaMessages} from "../../../schema-messages";
import type {SchemaMessage} from "../../../schema-messages";
import {reusableSectionType} from "../../../sections";
import {readGroup, saveGroup} from "../types-api";
import type {FieldGroupSummary, GroupRef, LoadedGroup} from "../types-api";
import {isTypesMessage, typesMessages} from "../types-messages";
import {CloneFields} from "./clone-fields";
import {FieldEditor, fieldElementID} from "./field-editor";
import {fieldTypeOf, withFieldType} from "./field-types";
import type {FieldTypeID} from "./field-types";
import {assignEditorTab, duplicateField, fieldProblem, nilID, parentOf, rebaseSchema, removeInvalidSearchOptIns, subtreeIDs, uniqueKey} from "./schema-model";
import {FieldGroupSelect, groupElementID, SchemaGroups} from "./schema-groups";
import {assignFieldGroup, cleanSchemaGroups, fieldsByGroup, schemaGroupsProblem} from "./schema-groups-model";

const fieldsPerPage = 50;
const maxFields = 1024;
const collapsedKey = "pressprout-field-groups-collapsed";
const lookupText = (value: string) => value.normalize("NFC").toLowerCase();
const clearLookup = {value: "", matches: null};

type Problem = {kind: "validation"; detail: string; field?: string} | {kind: "request" | "refresh"; detail: string; status?: number};
type Notice = "Schema updated." | "Field group saved.";

/** Groups compare by their saved form, whatever order their properties came in. */
const sameGroups = (local: readonly SchemaFieldGroup[], saved?: readonly SchemaFieldGroup[]) =>
  canonicalJSON(cleanSchemaGroups(local)) === canonicalJSON(cleanSchemaGroups(saved ?? []));

function storedCollapsed() {
  try { return localStorage.getItem(collapsedKey) === "1"; } catch { return false; }
}

function rebaseFields(base: Field[], local: Field[], latest: Field[]): Field[] {
  const definition = (fields: Field[]) => ({fields} as Definition);
  return rebaseSchema(definition(base), definition(local), definition(latest)).fields;
}

export interface FieldGroupEditorProps {
  group: GroupRef;
  /** Groups to clone fields from. */
  sources?: readonly FieldGroupSummary[];
  onSaved: (group: LoadedGroup) => void;
  onDirty: (dirty: boolean) => void;
  onBusy?: (busy: boolean) => void;
  /** Rendered beside the fields: location rules and the publish box. */
  aside?: (state: {group: LoadedGroup; dirty: boolean; busy: boolean; fields: number; saveButton: ReactNode}) => ReactNode;
  /** The group title control for groups outside content types. */
  titleControl?: boolean;
}

export function FieldGroupEditor({group: ref, sources, onSaved, onDirty, onBusy, aside, titleControl}: FieldGroupEditorProps) {
  const {locale} = useDeskLanguage();
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  const privateFields = ref.location !== "type";
  const [current, setCurrent] = useState<LoadedGroup | null>(null);
  const [draft, setDraft] = useState<Field[] | null>(null);
  const [groups, setGroups] = useState<SchemaFieldGroup[]>([]);
  const [title, setTitle] = useState("");
  const [conflict, setConflict] = useState<LoadedGroup | null>(null);
  const [problem, setProblem] = useState<Problem>();
  const [notice, setNotice] = useState<Notice>();
  const [busy, setBusy] = useState(false);
  const [requestedPage, setRequestedPage] = useState(0);
  const [lookup, setLookup] = useState<{value: string; matches: Set<string> | null}>(clearLookup);
  const [focusField, setFocusField] = useState<string>();
  const [allCollapsed, setAllCollapsed] = useState(storedCollapsed);
  const [toggled, setToggled] = useState<ReadonlySet<string>>(new Set());
  const [pendingTypes, setPendingTypes] = useState<ReadonlyMap<string, FieldTypeID>>(new Map());
  const [cloning, setCloning] = useState(false);
  const groupsChanged = !privateFields && !!current && !sameGroups(groups, current.groups);
  const dirty = !!current && !!draft && (writeJSON(current.fields) !== writeJSON(draft) || (privateFields && title !== current.title) || groupsChanged);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => { onBusy?.(busy); return () => onBusy?.(false); }, [busy, onBusy]);

  useEffect(() => {
    const request = new AbortController();
    setCurrent(null); setDraft(null); setConflict(null); setProblem(undefined);
    setRequestedPage(0); setLookup(clearLookup); setFocusField(undefined); setToggled(new Set()); setPendingTypes(new Map());
    readGroup(ref, request.signal).then(result => {
      if (request.signal.aborted) return;
      setCurrent(result); setDraft(result.fields); setTitle(result.title); setGroups(result.groups ?? []);
    }, error => {
      if (!request.signal.aborted) setProblem({kind: "request", detail: errorText(error), status: error instanceof APIError ? error.status : undefined});
    });
    return () => request.abort();
  }, [ref.location, ref.key]);

  useEffect(() => {
    if (!focusField) return;
    document.getElementById(focusField)?.focus();
    setFocusField(undefined);
  }, [focusField]);

  const fields = draft ?? [];
  const {byID, containers, depths} = useMemo(() => {
    const map = new Map(fields.map(field => [field.id, field]));
    const depth = new Map<string, number>();
    const depthOf = (field: Field, seen = new Set<string>()): number => {
      if (depth.has(field.id)) return depth.get(field.id)!;
      const parent = map.get(parentOf(field));
      const value = parent && !seen.has(parent.id) ? depthOf(parent, new Set([...seen, field.id])) + 1 : 0;
      depth.set(field.id, value);
      return value;
    };
    for (const field of fields) depthOf(field);
    return {byID: map, containers: fields.filter(field => field.kind === "container"), depths: depth};
  }, [fields]);
  const existingIDs = useMemo(() => new Set(current?.fields.map(field => field.id)), [current?.fields]);
  const paged = fields.length > fieldsPerPage || (current?.fields.length ?? 0) > fieldsPerPage;
  const filtered = paged && lookup.matches !== null;
  const visibleFields = fields.map((field, index) => ({field, index})).filter(({field}) => !filtered || lookup.matches?.has(field.id));
  const lastPage = Math.max(0, Math.ceil(visibleFields.length / fieldsPerPage) - 1);
  const page = Math.min(requestedPage, lastPage);
  const offset = page * fieldsPerPage;
  const pageFields = paged ? visibleFields.slice(offset, offset + fieldsPerPage) : visibleFields;
  const locked = busy || !!conflict;
  const canAdd = fields.length < maxFields;

  const setFields = (next: Field[]) => setDraft(removeInvalidSearchOptIns(next));
  const isOpen = (field: Field) => allCollapsed === toggled.has(field.id);
  const openField = (id: string) => setToggled(previous => {
    const next = new Set(previous);
    if (allCollapsed) next.add(id); else next.delete(id);
    return next;
  });
  const showField = (field: Field, index: number) => {
    setLookup(clearLookup); setRequestedPage(Math.floor(index / fieldsPerPage)); openField(field.id); setFocusField(fieldElementID(field));
  };
  const findFields = (value: string) => {
    const query = lookupText(value.trim());
    // Snapshot matches so editing the label or key keeps that field in view.
    const matches = query ? new Set(fields.filter(field =>
      lookupText(field.key).includes(query) || lookupText(field.label ?? "").includes(query)).map(field => field.id)) : null;
    setLookup({value, matches}); setRequestedPage(0);
  };
  const patch = (index: number, value: Partial<Field>) => setFields(fields.map((field, at) => at === index ? {...field, ...value} : field));
  const append = (added: Field[], focus: Field, at = fields.length) => {
    const next = [...fields.slice(0, at), ...added, ...fields.slice(at)];
    setFields(next);
    showField(focus, next.indexOf(focus));
  };
  /** After the field and everything below it, so sub-fields stay together. */
  const endOfSubtree = (field: Field) => {
    let end = fields.indexOf(field) + 1;
    const inside = (candidate: Field) => {
      for (let parent = parentOf(candidate), steps = 0; parent !== nilID && steps < 64; steps++) {
        if (parent === field.id) return true;
        parent = parentOf(byID.get(parent) ?? {id: "", key: "", kind: "text"});
      }
      return false;
    };
    while (end < fields.length && inside(fields[end])) end++;
    return end;
  };
  const addField = (group?: string) => {
    const field = assignFieldGroup({id: newID(), key: "", kind: "text"}, group ?? "", groups);
    // A field for a later group goes after that group's last field, so the group's rows stay together.
    const members = group ? sections.get(group) : undefined;
    const last = members?.at(-1);
    append([field], field, last ? endOfSubtree(last) : fields.length);
  };
  const addChild = (parent: Field) => {
    const siblings = new Set(fields.filter(field => parentOf(field) === parent.id).map(field => field.key));
    const layout = !!parent.one_layout;
    const base = layout ? "layout" : "field";
    const child: Field = layout
      ? {id: newID(), key: uniqueKey(base, siblings, String(siblings.size + 1)), label: tt("Layout {number}", {number: siblings.size + 1}), kind: "container", layout: "layout", parent_id: parent.id}
      : {id: newID(), key: "", kind: "text", parent_id: parent.id};
    append([child], child, endOfSubtree(parent));
  };
  const setType = (index: number, type: FieldTypeID) => {
    const field = fields[index];
    const next = withFieldType(field, type);
    const added: Field[] = [];
    // Flexible content needs a layout to choose from; ACF starts one too.
    if (type === "flexible_content" && !fields.some(other => other.parent_id === field.id)) {
      added.push({id: newID(), key: "layout_1", label: tt("Layout {number}", {number: 1}), kind: "container", layout: "layout", parent_id: field.id});
    }
    const updated = fields.map((other, at) => at === index ? next : other);
    setFields(added.length ? [...updated.slice(0, index + 1), ...added, ...updated.slice(index + 1)] : updated);
    setPendingTypes(previous => new Map(previous).set(field.id, type));
  };
  const assignTab = (index: number, label: string, placement: "top" | "left") =>
    patch(index, {editor_tab: assignEditorTab(fields, fields[index], label, placement, newID)});
  const moveField = (field: Field, from: number, to: number) => {
    setFields(move(fields, from, to));
    if (paged && Math.floor(to / fieldsPerPage) !== page) showField(field, to);
  };
  // Only new fields can go, and everything below a new field is new too.
  const removeField = (field: Field) => {
    const removed = subtreeIDs(fields, field.id);
    setFields(fields.filter(other => !removed.has(other.id)));
  };
  const duplicate = (field: Field, optionalGroup: boolean) => {
    const copies = duplicateField(fields, field, newID, label => t("Copy of {label}", {label}));
    if (fields.length + copies.length > maxFields) return;
    if (optionalGroup) {
      // The original "Copy as optional group": appended at the end, as before.
      append(copies, copies[0]);
    } else {
      append(copies, copies[0], endOfSubtree(field));
    }
  };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!draft || !current) return;
    for (const [index, field] of draft.entries()) {
      const message = fieldProblem(field, byID);
      if (message) {
        showField(field, index);
        setProblem({kind: "validation", field: field.label || field.key, detail: message});
        setNotice(undefined);
        return;
      }
    }
    const groupProblem = privateFields ? "" : schemaGroupsProblem(groups);
    if (groupProblem) {
      setProblem({kind: "validation", field: tt("Field groups"), detail: groupProblem});
      setNotice(undefined);
      document.getElementById("schema-groups-heading")?.scrollIntoView({block: "start"});
      return;
    }
    setBusy(true); setProblem(undefined); setNotice(undefined);
    try {
      const result = await saveGroup(current, title.trim(), draft, privateFields ? undefined : cleanSchemaGroups(groups));
      setCurrent(result); setDraft(result.fields); setTitle(result.title); setGroups(result.groups ?? []); setPendingTypes(new Map());
      onSaved(result); setNotice(privateFields ? "Field group saved." : "Schema updated.");
    } catch (error) {
      const status = error instanceof APIError ? error.status : undefined;
      setProblem({kind: "request", detail: status === 409 && privateFields
        ? "Saved values no longer fit this definition. Keep existing fields and choices, or clear those values first." : errorText(error), status});
      if (status === 412) {
        try { setConflict(await readGroup(ref)); }
        catch (refreshError) { setProblem({kind: "refresh", detail: errorText(refreshError)}); }
      }
    } finally { setBusy(false); }
  };

  const sections = fieldsByGroup(fields, groups);
  const grouped = !privateFields && groups.length > 1 && !paged && !filtered;
  const renderRow = ({field, index}: {field: Field; index: number}, siblings?: readonly Field[]) => {
    // Within a group's section a field moves among that section's rows.
    const position = siblings?.indexOf(field) ?? -1;
    const target = (offset: number) => siblings ? fields.indexOf(siblings[position + offset]) : index + offset;
    return <FieldEditor key={field.id} field={field} index={index} count={fields.length}
      type={fieldTypeOf(field, pendingTypes.get(field.id))} existing={existingIDs.has(field.id)} locked={locked} filtered={filtered}
      open={isOpen(field)} privateFields={privateFields} byID={byID} containers={containers} depth={depths.get(field.id) ?? 0} canAdd={canAdd}
      canMoveUp={siblings ? position > 0 : undefined} canMoveDown={siblings ? position < siblings.length - 1 : undefined}
      groupControl={!privateFields && groups.length > 1 && parentOf(field) === nilID ? <FieldGroupSelect field={field} groups={groups} disabled={locked}
        onChange={key => patch(index, {group: assignFieldGroup(field, key, groups).group})}/> : undefined}
      onToggle={() => setToggled(previous => {
        const next = new Set(previous);
        if (next.has(field.id)) next.delete(field.id); else next.add(field.id);
        return next;
      })}
      patch={changes => patch(index, changes)} setType={type => setType(index, type)}
      assignTab={(label, placement) => assignTab(index, label, placement)}
      move={offset => moveField(field, index, target(offset))} remove={() => removeField(field)}
      duplicate={() => duplicate(field, false)} copyGroup={() => duplicate(field, true)} addChild={() => addChild(field)}/>;
  };
  const knownMessage = (detail: string) => Object.hasOwn(schemaMessages, detail) ? t(detail as SchemaMessage)
    : isTypesMessage(detail) ? tt(detail) : undefined;
  const problemText = () => {
    if (!problem) return null;
    const detail = knownMessage(problem.detail);
    if (problem.kind === "validation") {
      return t("{field}: {detail}", {field: problem.field || t("New field"),
        detail: detail ?? translateConditionalDefaultProblem(locale, problem.detail) ?? translateEditorDefaultProblem(locale, problem.detail)});
    }
    if (problem.status === 404 && !current) return tt("The field group was not found.");
    return <>{problem.kind === "refresh" && <>{t("Could not load the newer schema.")} </>}
      {detail ?? <span lang="en">{problem.detail}</span>}
      {problem.kind === "refresh" && <> {t("Your changes are still here.")}</>}
    </>;
  };
  const toggleAll = () => {
    const next = !allCollapsed;
    setAllCollapsed(next); setToggled(new Set());
    try { localStorage.setItem(collapsedKey, next ? "1" : "0"); } catch { /* The choice lasts for this visit. */ }
  };
  const sectionsType = current?.definition?.key === reusableSectionType;
  const saveButton = <button type="submit" className="ps-primary" disabled={locked || !dirty || sectionsType}>{t("Save schema")}</button>;
  const heading = current ? (privateFields ? current.title : t("{label} fields", {label: current.title})) : "";

  return <section className="ps-fg" lang={locale} aria-labelledby="field-group-heading">
    {problem && <p className="ps-notice" role="alert">{problemText()}</p>}
    {notice && <p className="ps-notice ps-success" role="status">{knownMessage(notice) ?? notice}</p>}
    {conflict && <section className="ps-notice" aria-labelledby="schema-conflict">
      <h2 id="schema-conflict">{t("A newer schema is available")}</h2>
      <p>{t("Current schema version is {version}. Review your changes before submitting them against that version.", {version: String(conflict.version)})}</p>
      <div className="ps-actions">
        <button type="button" onClick={() => {
          if (current && draft) setDraft(rebaseFields(current.fields, draft, conflict.fields));
          // Groups merge as a whole: mine when I changed them, else the newer ones.
          if (current && sameGroups(groups, current.groups)) setGroups(conflict.groups ?? []);
          setCurrent(conflict); setConflict(null); setProblem(undefined);
        }}>{t("Keep my edits")}</button>
        <button type="button" onClick={() => { setCurrent(conflict); setDraft(conflict.fields); setTitle(conflict.title); setGroups(conflict.groups ?? []); setConflict(null); setProblem(undefined); }}>{t("Use latest schema")}</button>
      </div>
    </section>}
    {!current && !problem && <p role="status">{tt("Loading field group…")}</p>}
    {current && draft && <form className="ps-fg-layout" onSubmit={event => void save(event)}>
      <div className="ps-fg-main">
        {titleControl && <label className="ps-fg-title"><span className="visually-hidden">{tt("Field group title")}</span>
          <input value={title} required maxLength={160} disabled={locked} placeholder={tt("Field group title")} aria-label={tt("Field group title")}
            onChange={event => setTitle(event.target.value)}/></label>}
        {!privateFields && !sectionsType && <SchemaGroups groups={groups} fields={fields} savedKeys={new Set((current.groups ?? []).map(group => group.key))}
          disabled={locked} onChange={(next, nextFields) => { setGroups(next); if (nextFields) setFields(nextFields); }}/>}
        <section className="ps-fg-box" aria-labelledby="field-group-heading">
          <div className="ps-fg-box-head">
            <h2 id="field-group-heading">{heading}</h2>
            <span className="ps-muted">{t("Version {version}", {version: String(current.version)})}</span>
            {!sectionsType && fields.length > 0 && <button type="button" className="ps-quiet" onClick={toggleAll}>{tt(allCollapsed ? "Expand all fields" : "Collapse all fields")}</button>}
          </div>
          {sectionsType ? <p className="ps-fg-empty">{t("Reusable sections use native fragment blocks in the article editor.")}</p> : <>
            {fields.length === 0 && <p className="ps-fg-empty ps-muted">{t("This type has no custom fields.")}</p>}
            {paged && <div className="ps-fg-paging">
              <div className="ps-actions">
                <label>{t("Find fields by label or key")}<input type="search" value={lookup.value} onChange={event => findFields(event.target.value)}
                  onKeyDown={event => { if (event.key === "Enter") event.preventDefault(); }}/></label>
                {lookup.value && <button type="button" onClick={() => findFields("")}>{t("Clear search")}</button>}
              </div>
              <nav className="ps-actions" aria-label={t("Schema field pages")}>
                <button type="button" disabled={page === 0} onClick={() => setRequestedPage(0)}>{t("First page")}</button>
                <button type="button" disabled={page === 0} onClick={() => setRequestedPage(page - 1)}>{t("Previous page")}</button>
                <span role="status">{visibleFields.length ? t("Fields {first}–{last} of {count}",
                  {first: offset + 1, last: offset + pageFields.length, count: visibleFields.length}) : t("No matching fields.")}</span>
                <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(page + 1)}>{t("Next page")}</button>
                <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(lastPage)}>{t("Last page")}</button>
              </nav>
              {filtered && visibleFields.length > 0 && <p className="ps-muted">{t("Clear search to reorder fields.")}</p>}
            </div>}
            {fields.length > 0 && <div className="ps-fg-head" aria-hidden="true">
              <span>#</span><span>{t("Label")}</span><span>{t("Key")}</span><span>{tt("Field type")}</span>
            </div>}
            {grouped ? groups.map((group, groupIndex) => {
              const members = sections.get(group.key) ?? [];
              const name = group.title || (groupIndex === 0 ? tt("Custom fields") : group.key);
              return <section key={group.key} className="ps-fg-group-fields" aria-label={tt("Fields in {group}", {group: name})}>
                <h3 className="ps-fg-group-heading"><a href={`#${groupElementID(group.key)}`}>{name}</a>
                  <span className="ps-muted"> · {members.length === 1 ? tt("1 field") : tt("{count} fields", {count: members.length})}</span></h3>
                <div className="ps-fg-list">{members.map(field => renderRow({field, index: fields.indexOf(field)}, members))}</div>
                {members.length === 0 && <p className="ps-fg-empty ps-muted">{tt("No fields in this group yet.")}</p>}
                <button type="button" className="ps-quiet" disabled={locked || !canAdd} onClick={() => addField(group.key)}>{tt("Add field to {group}", {group: name})}</button>
              </section>;
            }) : <div className="ps-fg-list">{pageFields.map(row => renderRow(row))}</div>}
            <div className="ps-actions ps-fg-foot">
              <button type="button" className="ps-primary-outline" disabled={locked || !canAdd} onClick={() => addField()}>{t("Add field")}</button>
              {sources && <button type="button" disabled={locked || !canAdd} aria-expanded={cloning} onClick={() => setCloning(!cloning)}>{tt("Clone fields")}</button>}
              {!aside && saveButton}
            </div>
            {cloning && sources && <CloneFields sources={sources.filter(source => source.location !== ref.location || source.key !== ref.key)}
              references={!privateFields} target={fields} limit={maxFields - fields.length}
              onClone={copies => {
                setCloning(false);
                if (copies.length) append(copies, copies[0]);
              }} onCancel={() => setCloning(false)}/>}
          </>}
        </section>
      </div>
      {aside && <div className="ps-fg-aside">{aside({group: current, dirty, busy, fields: fields.length, saveButton})}</div>}
    </form>}
  </section>;
}
