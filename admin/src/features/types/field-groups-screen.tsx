// Field groups, as ACF lays them out: a list of every group with its location, a form for a new
// group outside content types, and the builder of one group with its location rules and a
// publish box. types/fields lists, types/fields/new adds, types/fields/<location>/<key> edits.
import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn, ListView} from "@rcooler/react-admin";
import {APIError, api, errorText} from "../../api";
import type {ContentType} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import {isReusableSectionType} from "../../sections";
import {FieldGroupEditor} from "./builder/field-group-editor";
import {exportGroup} from "./field-group-transfer";
import {groupKey, groupPath, listPrivateGroups, parseGroupPath, privateLocations} from "./types-api";
import type {FieldGroupSummary, GroupLocation, GroupRef, LoadedGroup} from "./types-api";
import {typesMessages} from "./types-messages";
import type {TypesMessage} from "./types-messages";

export function useLocationLabel() {
  const t = useMessages(typesMessages);
  return (group: {location: GroupLocation; type?: ContentType; title?: string}) => {
    switch (group.location) {
      case "type": return t("Content type is {label}", {label: group.type?.label ?? group.title ?? ""});
      case "options": return t("Options page");
      case "category": return t("Category terms");
      case "tag": return t("Tag terms");
      case "users": return t("User profiles");
    }
  };
}

function typeGroups(types: readonly ContentType[]): FieldGroupSummary[] {
  return types.filter(type => !isReusableSectionType(type)).map(type => ({location: "type", key: type.type_id, title: type.label, type}));
}

/** Every field group: content types from the workspace, the other locations read here. */
export function useFieldGroups(types: readonly ContentType[]) {
  const [others, setOthers] = useState<FieldGroupSummary[]>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    listPrivateGroups(request.signal).then(groups => { if (!request.signal.aborted) setOthers(groups); },
      error => { if (!request.signal.aborted) { setOthers([]); setProblem(errorText(error)); } });
    return () => request.abort();
  }, [attempt]);
  return {groups: [...typeGroups(types), ...(others ?? [])], loading: !others, problem, retry: () => setAttempt(value => value + 1)};
}

export function FieldGroupsScreen({context}: {context: DeskScreenContext}) {
  if (!context.rest) return <FieldGroupList context={context}/>;
  if (context.rest === "new") return <FieldGroupNew context={context}/>;
  const ref = parseGroupPath(context.rest);
  return <FieldGroupScreen key={context.rest} groupRef={ref} context={context}/>;
}

type View = "all" | "type" | "options" | "taxonomy" | "users";
const viewOf = (location: GroupLocation): View => location === "category" || location === "tag" ? "taxonomy" : location;

function FieldGroupList({context}: {context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const locationLabel = useLocationLabel();
  const {groups, loading, problem, retry} = useFieldGroups(context.types);
  const requested = context.location.query.get("view");
  const view: View = (["type", "options", "taxonomy", "users"] as const).find(candidate => candidate === requested) ?? "all";
  const rows = groups.filter(group => view === "all" || viewOf(group.location) === view);
  const numbers = new Intl.NumberFormat(locale);
  const count = (target: View) => groups.filter(group => viewOf(group.location) === target).length;
  const viewNames: [View, TypesMessage][] = [["type", "Content types"], ["options", "Options pages"], ["taxonomy", "Taxonomy terms"], ["users", "User profiles"]];
  const views: ListView[] = [
    {key: "all", label: t("All"), count: groups.length, current: view === "all", href: deskHref("types/fields")},
    ...viewNames.map(([key, label]) => ({key, label: t(label), count: count(key), current: view === key, href: deskHref("types/fields", {view: key})})),
  ];
  const columns: ListColumn<FieldGroupSummary>[] = [
    {key: "title", header: t("Title"), primary: true, render: group => <a className="ps-types-name" href={deskHref(groupPath(group))}><strong><bdi>{group.title}</bdi></strong></a>},
    {key: "location", header: t("Location"), render: group => locationLabel(group)},
    {key: "key", header: t("Key"), render: group => <code>{group.type ? `${group.type.namespace ?? ""}/${group.type.key}` : group.key}</code>},
    {key: "version", header: t("Version"), className: "ps-types-number", render: group => group.version ? numbers.format(group.version) : <span className="ps-muted">—</span>},
  ];
  return <main className="ps-main ps-types" id="main">
    <ScreenHeader title={t("Field groups")} action={{label: t("Add new field group"), href: deskHref("types/fields/new")}}>
      {context.location.query.get("created") === "1" && <Notice tone="success"><p>{t("Field group created.")}</p></Notice>}
    </ScreenHeader>
    <ListTable label={t("Field groups list")} rows={rows} rowKey={group => `${group.location}/${group.key}`} rowLabel={group => group.title} columns={columns}
      views={{label: t("Field groups"), views, formatCount: value => `(${numbers.format(value)})`}}
      rowActions={group => [
        {key: "edit", label: t("Edit"), href: deskHref(groupPath(group)), ariaLabel: `${t("Edit")} ${group.title}`},
        group.location === "type"
          ? {key: "export", label: t("Export"), href: `/api/v1/types/${encodeURIComponent(group.key)}/export`, ariaLabel: `${t("Export")} ${group.title}`}
          : {key: "export", label: t("Export JSON"), onSelect: () => void exportGroup(group), ariaLabel: `${t("Export JSON")} ${group.title}`},
      ]}
      loading={loading} labels={labels.listTable} empty={t("No field groups match this view.")}
      problem={problem ? <Notice tone="error" inline>
        <p>{t("Could not load every field group.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={retry}>{t("Retry")}</button>
      </Notice> : undefined}/>
  </main>;
}

const privateLocationLabels: Record<Exclude<GroupLocation, "type">, TypesMessage> = {
  options: "Options page", category: "Category terms", tag: "Tag terms", users: "User profiles",
};

function slugifyOptionKey(title: string): string {
  return title
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .replace(/-+$/g, "")
    .slice(0, 64)
    .replace(/-+$/g, "");
}

function FieldGroupNew({context}: {context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const [location, setLocation] = useState<Exclude<GroupLocation, "type">>("options");
  const [title, setTitle] = useState("");
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const [problem, setProblem] = useState<TypesMessage | {detail: string}>();
  const [saving, setSaving] = useState(false);
  const dirty = !!(title || key);
  useEffect(() => { context.setDirty(dirty); return () => context.setDirty(false); }, [dirty, context.setDirty]);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!title.trim()) { setProblem("Enter a title."); return; }
    if (!groupKey.test(key)) { setProblem("Enter a key of lowercase letters, digits and hyphens."); return; }
    setSaving(true); setProblem(undefined);
    try {
      await api(`/field-groups/${location}/${encodeURIComponent(key)}`, "PUT", {title: title.trim(), fields: []}, 0);
      context.setDirty(false);
      navigate(deskHref(groupPath({location, key}), {created: 1}), {force: true});
    } catch (error) {
      setProblem(error instanceof APIError && (error.status === 412 || error.status === 409) ? "A field group with this key already exists here." : {detail: errorText(error)});
    } finally { setSaving(false); }
  };
  return <main className="ps-main ps-types" id="main">
    <ScreenHeader title={t("Add new field group")}>
      <p className="ps-muted">{t("Each content type has a field group of its own. Open it from the list or the type's settings.")}</p>
      {problem && <Notice tone="error"><p>{typeof problem === "string" ? t(problem) : <span lang="en">{problem.detail}</span>}</p></Notice>}
    </ScreenHeader>
    <form className="ps-types-panel" onSubmit={event => void submit(event)} noValidate>
      <FormTable>
        <FormTableRow label={t("Location")} description={t("Fields on options pages, terms and profiles stay private: no references, public or filterable fields, edit roles or translation policies.")}>
          {control => <select {...control} className="form-select ps-types-short" value={location} onChange={event => setLocation(event.target.value as typeof location)}>
            {privateLocations.map(option => <option key={option} value={option}>{t(privateLocationLabels[option])}</option>)}
          </select>}
        </FormTableRow>
        <FormTableRow label={t("Field group title")} error={problem === "Enter a title." ? t(problem) : undefined}>
          {control => <input {...control} className="form-control" value={title} maxLength={160} required onChange={event => {
            const next = event.target.value;
            setTitle(next);
            if (!keyTouched) setKey(slugifyOptionKey(next));
          }}/>}
        </FormTableRow>
        <FormTableRow label={t("Key")} description={t("Lowercase letters, digits and hyphens, starting with a letter. It names the group in the API and cannot change.")}
          error={problem === "Enter a key of lowercase letters, digits and hyphens." ? t(problem) : undefined}>
          {control => <input {...control} className="form-control ps-types-short" value={key} maxLength={64} required pattern="[a-z][a-z0-9-]{0,63}" onChange={event => { setKeyTouched(true); setKey(event.target.value); }}/>}
        </FormTableRow>
      </FormTable>
      <div className="ps-actions"><button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t("Create field group")}</button></div>
    </form>
  </main>;
}

function LocationRules({group, types}: {group: LoadedGroup; types: readonly ContentType[]}) {
  const t = useMessages(typesMessages);
  const [subject, value] = (() => {
    switch (group.location) {
      case "type": return [t("Content type"), types.find(type => type.type_id === group.key)?.label ?? group.title];
      case "options": return [t("Options page"), group.title];
      case "category": return [t("Taxonomy term"), t("Category")];
      case "tag": return [t("Taxonomy term"), t("Tag")];
      case "users": return [t("User profile"), t("All profiles")];
    }
  })();
  return <section className="ps-types-box ps-fg-location" aria-labelledby="location-rules">
    <h2 id="location-rules">{t("Location rules")}</h2>
    <p className="ps-fg-rule-caption">{t("Show this field group if")}</p>
    <div className="ps-fg-rule">
      <select aria-label={t("Location")} value={subject} disabled><option>{subject}</option></select>
      <span>{t("is equal to")}</span>
      <select aria-label={t("is equal to")} value={value} disabled><option>{value}</option></select>
    </div>
    <p className="ps-muted">{t("A field group belongs to one place. Its fields stay with that place, so the rule is fixed once the group exists.")}</p>
    {group.location !== "type" && <p className="ps-muted">{t("Fields on options pages, terms and profiles stay private: no references, public or filterable fields, edit roles or translation policies.")}</p>}
  </section>;
}

function FieldGroupScreen({groupRef, context}: {groupRef?: GroupRef; context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const {groups} = useFieldGroups(context.types);
  const [saved, setSaved] = useState(false);
  const created = context.location.query.get("created") === "1";
  if (!groupRef) {
    return <main className="ps-main ps-types" id="main">
      <ScreenHeader title={t("Edit field group")}><Notice tone="error"><p>{t("The field group was not found.")}</p></Notice></ScreenHeader>
      <a className="rc-page-action" href={deskHref("types/fields")}>{t("Field groups")}</a>
    </main>;
  }
  const type = groupRef.location === "type" ? context.types.find(candidate => candidate.type_id === groupRef.key) : undefined;
  return <main className="ps-main ps-types ps-fg-screen" id="main">
    <ScreenHeader title={t("Edit field group")} action={{label: t("Add new field group"), href: deskHref("types/fields/new")}}>
      {created && !saved && <Notice tone="success"><p>{t(groupRef.location === "type" ? "Content type created." : "Field group created.")}</p></Notice>}
      {type && <p className="ps-muted"><a href={deskHref(`types/${type.type_id}`)}>{t("Edit content type: {label}", {label: type.label})}</a></p>}
      {groupRef.location === "options" && <p className="ps-muted"><a href={deskHref("settings/options")}>{t("Edit option values")}</a></p>}
    </ScreenHeader>
    <FieldGroupEditor group={groupRef} types={context.types} sources={groups} titleControl={groupRef.location !== "type"} onDirty={context.setDirty} onBusy={context.setBusy}
      onSaved={() => { setSaved(true); if (groupRef.location === "type") context.reloadTypes(); }}
      aside={({group, dirty, fields, saveButton}) => <>
        <section className="ps-types-box ps-fg-publish" aria-labelledby="field-group-publish">
          <h2 id="field-group-publish">{t("Publish")}</h2>
          <dl className="ps-fg-facts">
            <div><dt>{t("Version")}</dt><dd>{group.version}</dd></div>
            <div><dt>{t("Fields")}</dt><dd>{fields}</dd></div>
            <div><dt>{t("Unsaved changes")}</dt><dd>{t(dirty ? "Yes" : "No")}</dd></div>
          </dl>
          <div className="ps-types-box-foot">
            {group.location === "type"
              ? <a href={`/api/v1/types/${encodeURIComponent(group.key)}/export`}>{t("Export schema")}</a>
              : <button type="button" className="ps-link" onClick={() => void exportGroup(group)}>{t("Export JSON")}</button>}
            {saveButton}
          </div>
        </section>
        <LocationRules group={group} types={context.types}/>
      </>}/>
  </main>;
}
