// Edit content type: CPT UI's type settings in the WordPress settings layout. Labels, the admin
// menu section and the editor boxes the type supports are saved as one versioned settings
// document; the registered label, namespace and key stay fixed because they name the type in
// themes and in its public archive address.
import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText, writeJSON} from "../../api";
import type {ContentType} from "../../api";
import {useMessages} from "../../desk-language";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import {cleanPermalinkSettings, permalinkProblem} from "../settings/permalinks";
import {TypePermalinkRows} from "../settings/type-permalink-rows";
import {supportLabels} from "./type-list";
import {typeMenuIcons} from "./type-menu";
import {groupPath, readTypeSchema, readTypeSettings, saveTypeSettings, typeSupports} from "./types-api";
import type {TypeSettings, TypeSettingsStatus} from "./types-api";
import {typesMessages} from "./types-messages";
import type {TypesMessage} from "./types-messages";

type Problem = {message: TypesMessage; values?: Record<string, string | number>} | {detail: string};

/** The same limits the server checks, as messages next to the controls. */
export function settingsProblem(settings: TypeSettings): {field: keyof TypeSettings; problem: Problem} | undefined {
  const label = (field: keyof TypeSettings, value: string | undefined, limit: number, multiline = false) => {
    if (!value) return undefined;
    if (value.trim() !== value || (!multiline && /[\r\n]/.test(value))) return {field, problem: {message: "Labels cannot start or end with spaces or contain line breaks." as const}};
    if ([...value].length > limit) return {field, problem: {message: "Use at most {count} characters." as const, values: {count: limit}}};
    return undefined;
  };
  return label("singular_label", settings.singular_label, 160) ?? label("plural_label", settings.plural_label, 160) ?? label("menu_label", settings.menu_label, 64) ??
    label("all_items_label", settings.all_items_label, 160) ?? label("add_new_label", settings.add_new_label, 160) ??
    label("description", settings.description, 1000, true) ??
    (settings.menu_position !== undefined && (!Number.isInteger(settings.menu_position) || settings.menu_position < 1 || settings.menu_position > 99)
      ? {field: "menu_position", problem: {message: "Use 1 to 99, or leave the position empty."}} : undefined);
}

/** Empty strings and defaults leave the document, so an untouched setting stays unset. */
export function cleanSettings(settings: TypeSettings): TypeSettings {
  const clean: TypeSettings = {};
  for (const key of ["singular_label", "plural_label", "menu_label", "all_items_label", "add_new_label", "description", "menu_icon"] as const) {
    if (settings[key]) clean[key] = settings[key];
  }
  if (settings.hide_from_menu) clean.hide_from_menu = true;
  if (settings.menu_position) clean.menu_position = settings.menu_position;
  if (settings.supports) clean.supports = typeSupports.filter(box => settings.supports!.includes(box));
  if (settings.editor === "block") clean.editor = "block";
  return {...clean, ...cleanPermalinkSettings(settings)};
}

export function TypeEdit({id, context}: {id: string; context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const {types, reloadTypes, setDirty, setBusy} = context;
  const type: ContentType | undefined = types.find(candidate => candidate.type_id === id);
  const [status, setStatus] = useState<TypeSettingsStatus>();
  const [draft, setDraft] = useState<TypeSettings>({});
  const [position, setPosition] = useState("");
  const [fieldCount, setFieldCount] = useState<number>();
  const [failure, setFailure] = useState<{detail: string; status?: number}>();
  const [stale, setStale] = useState(false);
  const [saving, setSaving] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const settings = cleanSettings({...draft, menu_position: position ? Number(position) : undefined});
  const dirty = !!status && writeJSON(settings) !== writeJSON(cleanSettings(status.settings));
  useEffect(() => { setDirty(dirty); return () => setDirty(false); }, [dirty, setDirty]);
  useEffect(() => { setBusy(saving); return () => setBusy(false); }, [saving, setBusy]);
  useEffect(() => {
    const request = new AbortController();
    setStatus(undefined); setFailure(undefined); setStale(false);
    readTypeSettings(id, request.signal).then(result => {
      if (request.signal.aborted) return;
      setStatus(result); setDraft(result.settings); setPosition(result.settings.menu_position ? String(result.settings.menu_position) : "");
    }, error => { if (!request.signal.aborted) setFailure({detail: errorText(error), status: error instanceof APIError ? error.status : undefined}); });
    readTypeSchema(id, request.signal).then(schema => { if (!request.signal.aborted) setFieldCount(schema.definition.fields?.length ?? 0); }, () => undefined);
    return () => request.abort();
  }, [id, attempt]);

  const invalid = settingsProblem(settings) ?? (permalinkProblem(settings) ? {field: "path_template" as const, problem: {detail: permalinkProblem(settings)}} : undefined);
  const problemText = (problem: Problem) => "message" in problem ? t(problem.message, problem.values) : <span lang="en">{problem.detail}</span>;
  const fieldError = (field: keyof TypeSettings) => invalid?.field === field ? problemText(invalid.problem) : undefined;
  const set = (changes: Partial<TypeSettings>) => setDraft(previous => ({...previous, ...changes}));
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!status || invalid || saving) return;
    setSaving(true); setFailure(undefined); setStale(false);
    try {
      await saveTypeSettings(id, status.version, settings);
      setDirty(false);
      reloadTypes();
      navigate(deskHref("types", {saved: 1}), {force: true});
    } catch (error) {
      const code = error instanceof APIError ? error.status : undefined;
      if (code === 412) setStale(true);
      else setFailure({detail: errorText(error), status: code});
    } finally { setSaving(false); }
  };

  if (failure?.status === 404 || (!type && types.length && !status && failure)) {
    return <main className="ps-main ps-types" id="main">
      <ScreenHeader title={t("Edit content type: {label}", {label: id})}><Notice tone="error"><p>{t("The type was not found.")}</p></Notice></ScreenHeader>
      <a className="rc-page-action" href={deskHref("types")}>{t("All types")}</a>
    </main>;
  }
  const label = type?.label ?? "";
  const supports = draft.supports;
  return <main className="ps-main ps-types ps-types-edit" id="main">
    <ScreenHeader title={t("Edit content type: {label}", {label})} action={{label: t("Add new type"), href: deskHref("types/new")}}>
      {stale && <Notice tone="warning">
        <p>{t("These type settings changed elsewhere. Reload them before saving again.")}</p>
        <button type="button" className="rc-button" onClick={() => { setDirty(false); setAttempt(value => value + 1); }}>{t("Reload settings")}</button>
      </Notice>}
      {failure && <Notice tone="error"><p><span lang="en">{failure.detail}</span></p></Notice>}
    </ScreenHeader>
    {!status && !failure && <p role="status">{t("Loading type…")}</p>}
    {status && <form className="ps-types-layout" onSubmit={event => void save(event)} noValidate>
      <div className="ps-types-main">
        <section className="ps-types-panel" aria-labelledby="type-labels">
          <h2 id="type-labels">{t("Labels")}</h2>
          <FormTable>
            <FormTableRow label={t("Singular label")} description={t("Leave empty to use the registered label ({label}). The type's namespace and key stay fixed.", {label})} error={fieldError("singular_label")}>
              {control => <input {...control} className="form-control" value={draft.singular_label ?? ""} maxLength={160} placeholder={label} onChange={event => set({singular_label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("Plural label")} description={t("The menu section and list titles use it.")} error={fieldError("plural_label")}>
              {control => <input {...control} className="form-control" value={draft.plural_label ?? ""} maxLength={160} onChange={event => set({plural_label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("Menu label")} description={t("Leave empty to use the plural label.")} error={fieldError("menu_label")}>
              {control => <input {...control} className="form-control" value={draft.menu_label ?? ""} maxLength={64} onChange={event => set({menu_label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("All items label")} error={fieldError("all_items_label")}>
              {control => <input {...control} className="form-control" value={draft.all_items_label ?? ""} maxLength={160}
                placeholder={t("All {label}", {label: draft.plural_label || label})} onChange={event => set({all_items_label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("Add new label")} error={fieldError("add_new_label")}>
              {control => <input {...control} className="form-control" value={draft.add_new_label ?? ""} maxLength={160}
                placeholder={t("Add new {label}", {label: draft.singular_label || label})} onChange={event => set({add_new_label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("Description")} description={t("Shown in the type list for other operators.")} error={fieldError("description")}>
              {control => <textarea {...control} className="form-control" rows={3} value={draft.description ?? ""} maxLength={1000} onChange={event => set({description: event.target.value})}/>}
            </FormTableRow>
          </FormTable>
        </section>
        <section className="ps-types-panel" aria-labelledby="type-menu">
          <h2 id="type-menu">{t("Menu")}</h2>
          <FormTable>
            <FormTableRow label={t("Menu")} group description={t("Its articles stay in All articles either way.")}>
              {() => <label className="ps-checkbox"><input type="checkbox" checked={!draft.hide_from_menu} onChange={event => set({hide_from_menu: !event.target.checked})}/>
                {t("Show this type in the admin menu")}</label>}
            </FormTableRow>
            <FormTableRow label={t("Menu position")} description={t("From 1 to 99. Leave empty to place the type after Media.")} error={fieldError("menu_position")}>
              {control => <input {...control} className="form-control ps-types-short" type="number" min={1} max={99} value={position} onChange={event => setPosition(event.target.value)}/>}
            </FormTableRow>
            <FormTableRow label={t("Menu icon")}>
              {control => <select {...control} className="form-select ps-types-short" value={draft.menu_icon ?? "articles"} onChange={event => set({menu_icon: event.target.value === "articles" ? undefined : event.target.value})}>
                {typeMenuIcons.map(([icon, name]) => <option key={icon} value={icon}>{t(name)}</option>)}
              </select>}
            </FormTableRow>
          </FormTable>
        </section>
        <section className="ps-types-panel" aria-labelledby="type-boxes">
          <h2 id="type-boxes">{t("Editor boxes")}</h2>
          <FormTable>
            <FormTableRow label={t("Supports")} group description={t("Boxes left unchecked stay off this type's edit screen. Saved content keeps its values.")}>
              {() => <div className="ps-types-checks">{typeSupports.map(box => <label className="ps-checkbox" key={box}>
                <input type="checkbox" checked={!supports || supports.includes(box)} onChange={event => {
                  const current = supports ?? [...typeSupports];
                  const next = event.target.checked ? [...current, box] : current.filter(other => other !== box);
                  set({supports: next.length === typeSupports.length ? undefined : next});
                }}/>{t(supportLabels[box])}</label>)}</div>}
            </FormTableRow>
            <FormTableRow label={t("Editor")} description={t("Articles of this type open in this editor. Authors can switch an article to the other editor when its content allows it.")}>
              {control => <select {...control} className="form-select ps-types-short" value={draft.editor ?? "classic"}
                onChange={event => set({editor: event.target.value === "block" ? "block" : undefined})}>
                <option value="classic">{t("Classic editor")}</option>
                <option value="block">{t("Block editor")}</option>
              </select>}
            </FormTableRow>
          </FormTable>
        </section>
        <section className="ps-types-panel" aria-labelledby="type-addresses">
          <h2 id="type-addresses">{t("Addresses")}</h2>
          <FormTable>
            <FormTableRow label={t("Namespace")}>{control => <input {...control} className="form-control ps-types-short" value={type?.namespace ?? ""} readOnly/>}</FormTableRow>
            <FormTableRow label={t("Key")}>{control => <input {...control} className="form-control ps-types-short" value={type?.key ?? ""} readOnly/>}</FormTableRow>
            {type && <TypePermalinkRows type={type} draft={draft} onChange={set} disabled={saving} languages={context.session.site_languages}/>}
          </FormTable>
        </section>
      </div>
      <aside className="ps-types-aside" aria-label={t("Save")}>
        <section className="ps-types-box">
          <h2>{t("Save")}</h2>
          <p className="ps-muted">{status.version ? t("Settings version {version}", {version: status.version}) : t("Not saved yet")}</p>
          <div className="ps-types-box-foot">
            <a href={`/api/v1/types/${encodeURIComponent(id)}/export`}>{t("Export schema")}</a>
            <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || saving || !!invalid || stale}>{t("Save type")}</button>
          </div>
        </section>
        <section className="ps-types-box">
          <h2>{t("Field group")}</h2>
          {fieldCount !== undefined && <p>{t("Fields: {count}", {count: fieldCount})}</p>}
          <p className="ps-muted">{t("Location: content type is {label}", {label})}</p>
          <a className="rc-button" href={deskHref(groupPath({location: "type", key: id}))}>{t("Edit fields")}</a>
        </section>
        {type && <section className="ps-types-box">
          <h2>{t("Articles")}</h2>
          <p><a href={deskHref("articles", {type: type.key})}>{draft.all_items_label || t("All {label}", {label: draft.plural_label || label})}</a></p>
        </section>}
      </aside>
    </form>}
  </main>;
}
