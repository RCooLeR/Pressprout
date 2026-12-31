// The field group builder: the fields of one group (a content type's schema, an options page, the
// terms of a taxonomy or user profiles) as ACF-style rows with their settings, saved as one new
// version. Rows sort by dragging a handle; groups, repeaters and flexible layouts nest their own
// tables. It keeps the schema editor's safeguards: validation before saving, a reviewed merge
// when someone saved a newer version, paging and search for long groups.
import {useEffect, useMemo, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {Notice} from "@rcooler/react-admin";
import {APIError, canonicalJSON, errorText, writeJSON} from "../../../api";
import type {ContentType, Definition, Field, SchemaFieldGroup, SchemaWarning} from "../../../api";
import {newID} from "../../../blocks";
import {translateConditionalDefaultProblem} from "../../../conditional-field-defaults";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {useAdminPatternLabels} from "../../../desk/admin-pattern-labels";
import {deskHref} from "../../../desk/router";
import {translateEditorDefaultProblem} from "../../../field-default";
import {schemaMessages} from "../../../schema-messages";
import type {SchemaMessage} from "../../../schema-messages";
import {isReusableSectionType} from "../../../sections";
import {ConfirmDialog} from "../../content/ui/confirm-dialog";
import {readGroup, saveGroup} from "../types-api";
import type {FieldGroupSummary, GroupRef, LoadedGroup} from "../types-api";
import {isTypesMessage, typesMessages} from "../types-messages";
import {CloneFields} from "./clone-fields";
import {fieldElementID, FieldEditor} from "./field-editor";
import {BuilderProvider, childrenOf, FieldTable, reorderSiblings} from "./field-table";
import type {Builder} from "./field-table";
import {fieldTypeOf, withFieldType} from "./field-types";
import type {FieldTypeID} from "./field-types";
import {assignEditorTab, duplicateField, fieldProblem, fieldThemeVisible, nilID, parentOf, rebaseSchema, removeInvalidSearchOptIns, subtreeIDs, uniqueKey} from "./schema-model";
import {FieldGroupSelect, groupElementID, SchemaGroups} from "./schema-groups";
import {assignFieldGroup, cleanSchemaGroups, fieldsByGroup, schemaGroupsProblem} from "./schema-groups-model";

const fieldsPerPage = 50;
const maxFields = 1024;
const expandedKey = "pressprout-field-groups-expanded";
const lookupText = (value: string) => value.normalize("NFC").toLowerCase();
const clearLookup = {value: "", matches: null};

type Problem = {kind: "validation"; detail: string; field?: string} | {kind: "request" | "refresh"; detail: string; status?: number};
type SaveNotice = "Schema updated." | "Field group saved." | "Field deleted.";

/** Groups compare by their saved form, whatever order their properties came in. */
const sameGroups = (local: readonly SchemaFieldGroup[], saved?: readonly SchemaFieldGroup[]) =>
  canonicalJSON(cleanSchemaGroups(local)) === canonicalJSON(cleanSchemaGroups(saved ?? []));

function storedExpanded() {
  try { return localStorage.getItem(expandedKey) === "1"; } catch { return false; }
}

function rebaseFields(base: Field[], local: Field[], latest: Field[]): Field[] {
  const definition = (fields: Field[]) => ({fields} as Definition);
  return rebaseSchema(definition(base), definition(local), definition(latest)).fields;
}

export interface FieldGroupEditorProps {
  group: GroupRef;
  /** Registered content types, for article-reference target checkboxes. */
  types?: readonly ContentType[];
  /** Groups to clone fields from. */
  sources?: readonly FieldGroupSummary[];
  onSaved?: (group: LoadedGroup) => void;
  registration?: {title: string; busy: boolean; create: (fields: Field[], groups: SchemaFieldGroup[]) => Promise<void>};
  onDirty: (dirty: boolean) => void;
  onBusy?: (busy: boolean) => void;
  /** Rendered beside the fields: location rules and the publish box. */
  aside?: (state: {group: LoadedGroup; dirty: boolean; busy: boolean; fields: number; saveButton: ReactNode}) => ReactNode;
  /** The group title control for groups outside content types. */
  titleControl?: boolean;
}

export function FieldGroupEditor({group: ref, types = [], sources, registration, onSaved, onDirty, onBusy, aside, titleControl}: FieldGroupEditorProps) {
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  const privateFields = ref.location !== "type";
  const registering = !!registration;
  const [current, setCurrent] = useState<LoadedGroup | null>(null);
  const [draft, setDraft] = useState<Field[] | null>(null);
  const [groups, setGroups] = useState<SchemaFieldGroup[]>([]);
  const [title, setTitle] = useState("");
  const [conflict, setConflict] = useState<LoadedGroup | null>(null);
  const [problem, setProblem] = useState<Problem>();
  const [notice, setNotice] = useState<SaveNotice>();
  const [warnings, setWarnings] = useState<SchemaWarning[]>([]);
  const [busy, setBusy] = useState(false);
  const [deletingField, setDeletingField] = useState<Field>();
  const [deletingBusy, setDeletingBusy] = useState(false);
  const [requestedPage, setRequestedPage] = useState(0);
  const [lookup, setLookup] = useState<{value: string; matches: Set<string> | null}>(clearLookup);
  const [focusField, setFocusField] = useState<string>();
  // Rows start closed, as in ACF; "Expand all" opens every row and is remembered.
  const [allExpanded, setAllExpanded] = useState(storedExpanded);
  const [toggled, setToggled] = useState<ReadonlySet<string>>(new Set());
  const [pendingTypes, setPendingTypes] = useState<ReadonlyMap<string, FieldTypeID>>(new Map());
  const [cloning, setCloning] = useState(false);
  const groupsChanged = !privateFields && !!current && !sameGroups(groups, current.groups);
  const dirty = !!current && !!draft && (writeJSON(current.fields) !== writeJSON(draft) || (privateFields && title !== current.title) || groupsChanged);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => { onBusy?.(busy); return () => onBusy?.(false); }, [busy, onBusy]);

  useEffect(() => {
    const request = new AbortController();
    setCurrent(null); setDraft(null); setConflict(null); setProblem(undefined); setWarnings([]);
    setRequestedPage(0); setLookup(clearLookup); setFocusField(undefined); setToggled(new Set()); setPendingTypes(new Map());
    if (registering) {
      setCurrent({...ref, title: "", version: 0, fields: []});
      setDraft([]);
      return;
    }
    readGroup(ref, request.signal).then(result => {
      if (request.signal.aborted) return;
      setCurrent(result); setDraft(result.fields); setTitle(result.title); setGroups(result.groups ?? []);
    }, error => {
      if (!request.signal.aborted) setProblem({kind: "request", detail: errorText(error), status: error instanceof APIError ? error.status : undefined});
    });
    return () => request.abort();
  }, [ref.location, ref.key, registering]);

  useEffect(() => {
    if (!focusField) return;
    const element = document.getElementById(focusField);
    // The first control that can take focus: an existing field's type select is disabled, and
    // other settings tabs stay mounted but hidden. Without one, the row itself takes focus.
    const control = [...element?.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(
      "input:not([type=hidden]), select, textarea") ?? []].find(item => !item.disabled && item.getClientRects().length > 0);
    (control ?? element)?.focus();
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
  const savedFields = useMemo(() => new Map(current?.fields.map(field => [field.id, field])), [current?.fields]);
  const topLevel = useMemo(() => childrenOf(fields, nilID), [fields]);
  const paged = topLevel.length > fieldsPerPage || fields.length > maxFields / 2;
  const filtered = lookup.matches !== null;
  const lastPage = Math.max(0, Math.ceil(topLevel.length / fieldsPerPage) - 1);
  const page = Math.min(requestedPage, lastPage);
  const offset = page * fieldsPerPage;
  const locked = busy || !!conflict || !!current?.update || !!registration?.busy;
  const canAdd = fields.length < maxFields;

  const setFields = (next: Field[]) => setDraft(removeInvalidSearchOptIns(next));
  const isOpen = (field: Field) => allExpanded !== toggled.has(field.id);
  const toggle = (field: Field) => setToggled(previous => {
    const next = new Set(previous);
    if (next.has(field.id)) next.delete(field.id); else next.add(field.id);
    return next;
  });
  const open = (id: string) => setToggled(previous => {
    const next = new Set(previous);
    if (allExpanded) next.delete(id); else next.add(id);
    return next;
  });
  /** Opens a field and the containers around it, shows its page and focuses it. */
  const showField = (field: Field) => {
    setLookup(clearLookup);
    let root = field;
    for (let parent = byID.get(parentOf(field)), steps = 0; parent && steps < 64; parent = byID.get(parentOf(parent)), steps++) {
      open(parent.id);
      root = parent;
    }
    const index = topLevel.findIndex(top => top.id === root.id);
    if (index >= 0) setRequestedPage(Math.floor(index / fieldsPerPage));
    open(field.id);
    setFocusField(fieldElementID(field));
  };
  const findFields = (value: string) => {
    const query = lookupText(value.trim());
    // Snapshot matches so editing the label or key keeps that field in view.
    const matches = query ? new Set(fields.filter(field =>
      lookupText(field.key).includes(query) || lookupText(field.label ?? "").includes(query)).map(field => field.id)) : null;
    setLookup({value, matches});
  };
  const patch = (id: string, changes: Partial<Field>) => setFields(fields.map(field => field.id === id ? {...field, ...changes} : field));
  /** After the field and everything below it, so sub-fields stay together. */
  const endOfSubtree = (field: Field) => {
    const inside = subtreeIDs(fields, field.id);
    let end = fields.indexOf(field) + 1;
    while (end < fields.length && inside.has(fields[end].id)) end++;
    return end;
  };
  const insert = (added: Field[], focus: Field, at = fields.length) => {
    setFields([...fields.slice(0, at), ...added, ...fields.slice(at)]);
    showField(focus);
  };
  const addCredits = () => {
    const field = assignFieldGroup({id: newID(), key: "author_credits", kind: "text", public: true, text_editor: "textarea",
      label: tt("Author credits"), instructions: tt("Enter one name per line in display order. These public credits are independent of the article owner.")}, "", groups);
    insert([field], field, fields.length);
  };
  const addField = (parent: string, after?: Field, group?: string) => {
    const owner = byID.get(parent);
    if (owner?.one_layout) { addLayout(owner); return; }
    let field: Field = {id: newID(), key: "", kind: "text"};
    if (parent !== nilID) field.parent_id = parent;
    else field = assignFieldGroup(field, group ?? after?.group ?? "", groups);
    // A new field goes after its sibling, or after the parent's last field, so a group's rows stay together.
    const siblings = childrenOf(fields, parent);
    const anchor = after ?? siblings.at(-1) ?? owner;
    insert([field], field, anchor ? endOfSubtree(anchor) : fields.length);
  };
  // "Add tab": a new field under a new Tab row at the end, joining the tab set just before it.
  const addTab = () => {
    const last = childrenOf(fields, nilID).at(-1);
    const set = last?.editor_tab;
    const field: Field = {...assignFieldGroup({id: newID(), key: "", kind: "text"}, last?.group ?? "", groups),
      editor_tab: {group_id: set?.group_id ?? newID(), id: newID(), label: tt("New tab"), placement: set?.placement ?? "top"}};
    insert([field], field, last ? endOfSubtree(last) : fields.length);
  };
  const addLayout = (flexible: Field) => {
    const siblings = new Set(childrenOf(fields, flexible.id).map(field => field.key));
    const layout: Field = {id: newID(), key: uniqueKey("layout", siblings, String(siblings.size + 1)),
      label: tt("Layout {number}", {number: siblings.size + 1}), kind: "container", layout: "layout", parent_id: flexible.id};
    insert([layout], layout, endOfSubtree(flexible));
  };
  const setType = (id: string, type: FieldTypeID) => {
    const field = byID.get(id);
    if (!field) return;
    const next = withFieldType(field, type);
    const added: Field[] = [];
    // Flexible content needs a layout to choose from; ACF starts one too.
    if (type === "flexible_content" && !fields.some(other => other.parent_id === field.id)) {
      added.push({id: newID(), key: "layout_1", label: tt("Layout {number}", {number: 1}), kind: "container", layout: "layout", parent_id: field.id});
    }
    const index = fields.indexOf(field);
    const updated = fields.map(other => other.id === id ? next : other);
    setFields(added.length ? [...updated.slice(0, index + 1), ...added, ...updated.slice(index + 1)] : updated);
    setPendingTypes(previous => new Map(previous).set(id, type));
  };
  // A new field goes at once, a saved one when the type is saved. Both take everything below them along.
  const remove = (field: Field) => {
    const removed = subtreeIDs(fields, field.id);
    setFields(fields.filter(other => !removed.has(other.id)));
  };
  const duplicate = (field: Field, optionalGroup: boolean) => {
    const copies = duplicateField(fields, field, newID, label => t("Copy of {label}", {label}));
    if (fields.length + copies.length > maxFields) return;
    insert(copies, copies[0], optionalGroup ? fields.length : endOfSubtree(field));
  };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!draft || !current) return;
    if (locked) return;
    for (const field of draft) {
      const message = fieldProblem(field, byID) || presentationProblem(field, savedFields.get(field.id));
      if (message) {
        showField(field);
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
    setBusy(true); setProblem(undefined); setNotice(undefined); setWarnings([]);
    try {
      if (registration) {
        await registration.create(draft, cleanSchemaGroups(groups));
        return;
      }
      const result = await saveGroup(current, title.trim(), draft, privateFields ? undefined : cleanSchemaGroups(groups));
      setCurrent(result); setDraft(result.fields); setTitle(result.title); setGroups(result.groups ?? []); setPendingTypes(new Map());
      setWarnings(result.warnings ?? []);
      onSaved?.(result); setNotice(privateFields ? "Field group saved." : "Schema updated.");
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

  const confirmDeleteSaved = async () => {
    if (!deletingField || !current || privateFields || registering || locked || dirty) return;
    const target = deletingField;
    const subtree = subtreeIDs(current.fields, target.id);
    const saved = savedFields.get(target.id);
    if (!saved) { setDeletingField(undefined); return; }
    const needsRetireStep = !saved.retired || current.fields.some(f =>
      subtree.has(f.id) && (fieldThemeVisible(f) || f.filterable || f.searchable));
    setBusy(true); setDeletingBusy(true); setProblem(undefined); setNotice(undefined);
    let working = current;
    try {
      if (needsRetireStep) {
        const prepared = current.fields.map(f => subtree.has(f.id) ? {
          ...f,
          ...(f.id === target.id ? {retired: true} : {}),
          public: false,
          visibility: "private" as const,
          filterable: false,
          searchable: false,
        } : f);
        working = await saveGroup(current, current.title, prepared, cleanSchemaGroups(current.groups ?? []));
        setCurrent(working); setDraft(working.fields); setTitle(working.title); setGroups(working.groups ?? []);
        onSaved?.(working);
      }
      const remaining = working.fields.filter(f => !subtree.has(f.id));
      const result = await saveGroup(working, working.title, remaining, cleanSchemaGroups(working.groups ?? []));
      setCurrent(result); setDraft(result.fields); setTitle(result.title); setGroups(result.groups ?? []); setPendingTypes(new Map());
      onSaved?.(result); setNotice("Field deleted.");
      setDeletingField(undefined);
    } catch (error) {
      const status = error instanceof APIError ? error.status : undefined;
      setProblem({kind: "request", detail: errorText(error), status});
      setDeletingField(undefined);
      if (status === 412) {
        try { setConflict(await readGroup(ref)); }
        catch (refreshError) { setProblem({kind: "refresh", detail: errorText(refreshError)}); }
      }
    } finally { setBusy(false); setDeletingBusy(false); }
  };

  const sections = fieldsByGroup(fields, groups);
  const grouped = !privateFields && groups.length > 1 && !paged && !filtered;
  const builder: Builder = {
    fields, types, dirty, byID, containers, savedFields, registering, pendingTypes, privateFields, locked, canAdd, filtered, isOpen, toggle,
    patch, setType, assignTab: (id, label, placement) => {
      const field = byID.get(id);
      if (field) patch(id, {editor_tab: assignEditorTab(fields, field, label, placement, newID)});
    },
    addField: (parent, after) => addField(parent, after), addLayout,
    duplicate: field => duplicate(field, false), copyGroup: field => duplicate(field, true), remove,
    deleteSaved: !privateFields && !registering ? field => setDeletingField(field) : undefined,
    articlesWithout: current?.definition && (field => deskHref("articles", {type: `${current.definition!.namespace}/${current.definition!.key}`, without: field.id})),
    reorder: siblings => setFields(reorderSiblings(fields, siblings)),
    // A page lists 50 top-level fields; its edge rows swap with the neighbouring page's and follow
    // the field there, as moves did before the table.
    pageMove: paged && !filtered && !locked ? (field, offset) => {
      const index = topLevel.findIndex(top => top.id === field.id);
      const target = index + offset;
      if (index < 0 || target < 0 || target >= topLevel.length) return undefined;
      return () => {
        const ordered = [...topLevel];
        [ordered[index], ordered[target]] = [ordered[target], ordered[index]];
        setFields(reorderSiblings(fields, ordered));
        setRequestedPage(Math.floor(target / fieldsPerPage));
        setFocusField(fieldElementID(field));
      };
    } : undefined,
    replace: next => setFields(next),
    groupControl: field => !privateFields && groups.length > 1 && parentOf(field) === nilID
      ? <FieldGroupSelect field={field} groups={groups} disabled={locked} onChange={key => patch(field.id, {group: assignFieldGroup(field, key, groups).group})}/>
      : null,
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
    const next = !allExpanded;
    setAllExpanded(next); setToggled(new Set());
    try { localStorage.setItem(expandedKey, next ? "1" : "0"); } catch { /* The choice lasts for this visit. */ }
  };
  const sectionsType = isReusableSectionType(current?.definition);
  const resume = async () => {
    if (!current?.update || busy) return;
    setBusy(true); setProblem(undefined);
    try {
      const target = current.update.definition;
      const result = await saveGroup({...current, definition: target}, current.title, target.fields, target.groups);
      if (dirty) setConflict(result);
      else {
        setCurrent(result); setDraft(result.fields); setGroups(result.groups ?? []);
        onSaved?.(result); setNotice("Schema updated.");
      }
    } catch (error) {
      setProblem({kind: "request", detail: errorText(error)});
    } finally { setBusy(false); }
  };
  const saveButton = registration
    ? <button type="submit" className="ps-primary btn btn-primary" disabled={locked}>{locked ? tt("Creating type…") : tt("Create type")}</button>
    : <button type="submit" className="ps-primary btn btn-primary" disabled={locked || !dirty || sectionsType}>{t("Save schema")}</button>;
  const heading = current ? (privateFields ? current.title : t("{label} fields", {label: registration?.title ?? current.title})) : "";

  return <section className="ps-fg" lang={locale} aria-labelledby="field-group-heading">
    {deletingField && <ConfirmDialog
      title={tt("Delete field “{name}”?", {name: deletingField.label || deletingField.key || t("New field")})}
      confirmLabel={tt("Delete field")}
      cancelLabel={tt("Cancel")}
      busyLabel={tt("Deleting…")}
      busy={deletingBusy}
      tone="danger"
      onConfirm={() => void confirmDeleteSaved()}
      onCancel={() => { if (!deletingBusy) setDeletingField(undefined); }}>
      <p>{tt("This removes the field from themes, filters, search, and future article revisions. Earlier revisions keep its values. This cannot be undone.")}</p>
    </ConfirmDialog>}
    {problem && <p className="ps-notice" role="alert">{problemText()}</p>}
    {notice && <p className="ps-notice ps-success" role="status">{knownMessage(notice) ?? notice}</p>}
    {warnings.length > 0 && <Notice tone="warning" dismissLabel={labels.dismiss} onDismiss={() => setWarnings([])}>
      <p><strong>{tt("Schema warnings")}</strong></p>
      <ul>{warnings.map((warning, index) => <li key={`${warning.code}-${warning.old_key ?? ""}-${warning.new_key ?? ""}-${index}`}>
        <span lang="en">{warning.message}</span>
      </li>)}</ul>
    </Notice>}
    {current?.update && !conflict && <div className="ps-notice">
      <p>{tt("Schema update to version {version} is pending ({phase}).", {version: String(current.update.target_version), phase: current.update.phase})}</p>
      <button type="button" disabled={busy} onClick={() => void resume()}>{tt("Resume")}</button>
    </div>}
    {conflict && <section className="ps-notice" aria-labelledby="schema-conflict">
      <h2 id="schema-conflict">{t("A newer schema is available")}</h2>
      {privateFields && current && title.trim() !== current.title && conflict.title !== current.title && title.trim() !== conflict.title &&
        <p role="alert">{tt("Both editors changed the title. Keeping your edits replaces “{title}”.", {title:conflict.title})}</p>}
      <p>{t("Current schema version is {version}. Review your changes before submitting them against that version.", {version: String(conflict.version)})}</p>
      <div className="ps-actions">
        <button type="button" onClick={() => {
          if (current && title.trim() === current.title) setTitle(conflict.title);
          if (current && draft) setDraft(rebaseFields(current.fields, draft, conflict.fields));
          // Groups merge as a whole: mine when I changed them, else the newer ones.
          if (current && sameGroups(groups, current.groups)) setGroups(conflict.groups ?? []);
          setCurrent(conflict); setConflict(null); setProblem(undefined);
        }}>{t("Keep my edits")}</button>
        <button type="button" onClick={() => { setCurrent(conflict); setDraft(conflict.fields); setTitle(conflict.title); setGroups(conflict.groups ?? []); setConflict(null); setProblem(undefined); }}>{t("Use latest schema")}</button>
      </div>
    </section>}
    {!current && !problem && <p role="status">{tt("Loading field group…")}</p>}
    {current && draft && <BuilderProvider value={builder}><form className="ps-fg-layout" onSubmit={event => void save(event)}>
      <div className="ps-fg-main">
        {titleControl && <label className="ps-fg-title"><span className="visually-hidden">{tt("Field group title")}</span>
          <input value={title} required maxLength={160} disabled={locked} placeholder={tt("Field group title")} aria-label={tt("Field group title")}
            onChange={event => setTitle(event.target.value)}/></label>}
        {!privateFields && !sectionsType && <SchemaGroups groups={groups} fields={fields} savedKeys={new Set((current.groups ?? []).map(group => group.key))}
          disabled={locked} onChange={(next, nextFields) => { setGroups(next); if (nextFields) setFields(nextFields); }}/>}
        <section className="ps-fg-box" aria-labelledby="field-group-heading">
          <div className="ps-fg-box-head">
            <h2 id="field-group-heading">{heading}</h2>
            {!registration && <span className="ps-muted">{t("Version {version}", {version: String(current.version)})}</span>}
            {!sectionsType && <span className="ps-fg-box-tools">
              {fields.length > 0 && <button type="button" className="ps-quiet" onClick={toggleAll}>{tt(allExpanded ? "Collapse all fields" : "Expand all fields")}</button>}
              <button type="button" className="ps-primary-outline btn btn-outline-primary btn-sm" disabled={locked || !canAdd} onClick={() => addField(nilID)}>{t("Add field")}</button>
              <button type="button" className="rc-button" disabled={locked || !canAdd} onClick={addTab}>{tt("Add tab")}</button>
              {!privateFields && !fields.some(field => field.key === "author_credits") &&
                <button type="button" className="rc-button" disabled={locked || !canAdd} onClick={addCredits}>{tt("Add author credits")}</button>}
              {sources && <button type="button" className="rc-button" disabled={locked || !canAdd} aria-expanded={cloning} onClick={() => setCloning(!cloning)}>{tt("Clone fields")}</button>}
            </span>}
          </div>
          {sectionsType ? <p className="ps-fg-empty">{t("Reusable blocks use native fragment blocks in the article editor.")}</p> : <>
            {cloning && sources && <CloneFields sources={sources.filter(source => source.location !== ref.location || source.key !== ref.key)}
              references={!privateFields} target={fields} limit={maxFields - fields.length}
              onClone={copies => {
                setCloning(false);
                if (copies.length) insert(copies, copies[0]);
              }} onCancel={() => setCloning(false)}/>}
            {(paged || filtered || fields.length > 12) && <div className="ps-fg-paging">
              <div className="ps-actions">
                <label>{t("Find fields by label or key")}<input type="search" value={lookup.value} onChange={event => findFields(event.target.value)}
                  onKeyDown={event => { if (event.key === "Enter") event.preventDefault(); }}/></label>
                {lookup.value && <button type="button" onClick={() => findFields("")}>{t("Clear search")}</button>}
              </div>
              {paged && !filtered && <nav className="ps-actions" aria-label={t("Schema field pages")}>
                <button type="button" disabled={page === 0} onClick={() => setRequestedPage(0)}>{t("First page")}</button>
                <button type="button" disabled={page === 0} onClick={() => setRequestedPage(page - 1)}>{t("Previous page")}</button>
                <span role="status">{t("Fields {first}–{last} of {count}", {first: offset + 1, last: Math.min(offset + fieldsPerPage, topLevel.length), count: topLevel.length})}</span>
                <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(page + 1)}>{t("Next page")}</button>
                <button type="button" disabled={page === lastPage} onClick={() => setRequestedPage(lastPage)}>{t("Last page")}</button>
              </nav>}
              {filtered && <p className="ps-muted" role="status">{lookup.matches!.size ? t("Clear search to reorder fields.") : t("No matching fields.")}</p>}
            </div>}
            {filtered ? <div className="ps-fg-table">
              {fields.filter(field => lookup.matches!.has(field.id)).map((field, index) =>
                <FieldEditor key={field.id} field={field} order={index + 1} handle={null} depth={depths.get(field.id) ?? 0}/>)}
            </div> : grouped ? groups.map((group, groupIndex) => {
              const members = sections.get(group.key) ?? [];
              const name = group.title || (groupIndex === 0 ? tt("Custom fields") : group.key);
              return <section key={group.key} className="ps-fg-group-fields" aria-label={tt("Fields in {group}", {group: name})}>
                <h3 className="ps-fg-group-heading"><a href={`#${groupElementID(group.key)}`}>{name}</a>
                  <span className="ps-muted"> · {members.length === 1 ? tt("1 field") : tt("{count} fields", {count: members.length})}</span></h3>
                <FieldTable rows={members} parent={nilID} depth={0} label={tt("Fields in {group}", {group: name})}/>
                <div className="ps-fg-drop"><button type="button" className="ps-primary-outline btn btn-outline-primary btn-sm" disabled={locked || !canAdd}
                  onClick={() => addField(nilID, members.at(-1), group.key)}>{tt("Add field to {group}", {group: name})}</button></div>
              </section>;
            }) : <FieldTable rows={paged ? topLevel.slice(offset, offset + fieldsPerPage) : topLevel} parent={nilID} depth={0}
              label={heading} addLabel={t("Add field")}/>}
            {!aside && <div className="ps-actions ps-fg-foot">{saveButton}</div>}
          </>}
        </section>
      </div>
      {aside && <div className="ps-fg-aside">{aside({group: current, dirty, busy, fields: fields.length, saveButton})}</div>}
    </form></BuilderProvider>}
  </section>;
}

/** Presentation settings the server would refuse, or that would refuse saved values, named before saving. */
function presentationProblem(field: Field, saved: Field | undefined): string {
  const presentation = field.presentation;
  if (!presentation) return "";
  const type = fieldTypeOf(field);
  if ((type === "radio" || type === "button_group") && !field.choices?.length) return "Add at least one choice.";
  if (type === "range") {
    const [min, max, step] = [presentation.range_min, presentation.range_max, presentation.range_step].map(value => Number(value));
    if ([min, max, step].some(value => !Number.isFinite(value)) || min >= max || step <= 0 ||
        (field.kind === "integer" && [min, max, step].some(value => !Number.isInteger(value)))) return "Enter a minimum below the maximum and a positive step.";
    // Saved values must stay inside the range, as a schema import requires.
    const before = saved?.presentation;
    if (before?.control === "range" && (min > Number(before.range_min) || max < Number(before.range_max))) return "A saved range can only grow.";
  }
  return "";
}
