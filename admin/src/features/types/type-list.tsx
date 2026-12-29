// All types: the registered content types in the WordPress list layout (CPT UI's "Post types"):
// views for the admin menu, a search, and per type its key, field count, menu section, editor boxes
// and public archive, with Edit, Fields, Export and View articles row actions.
import {useEffect, useState} from "react";
import {ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn, ListView} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import type {ContentType} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import {schemaMessages} from "../../schema-messages";
import {typeArchivePath} from "../settings/permalinks";
import {isReusableSectionType} from "../../sections";
import {defaultTypeMenuOrder} from "./type-menu";
import {typeQueryValue} from "./type-ref";
import {groupPath, readTypeSchema, typeSupports} from "./types-api";
import type {TypeSupport} from "./types-api";
import {typesMessages} from "./types-messages";

type View = "all" | "menu" | "hidden";

export const supportLabels: Record<TypeSupport, keyof typeof typesMessages> = {
  editor: "Body editor", featured_image: "Featured image", categories: "Categories", tags: "Tags", seo: "SEO", discussion: "Discussion",
};

/** The archive address the public site serves for a type with published articles. */
/** The type's archive address, or "" when it has none (Settings › Permalinks). */
export function archivePath(type: ContentType, locale = "{locale}") {
  return typeArchivePath(type, locale);
}

const sections = (type: ContentType) => isReusableSectionType(type);

/** Field counts for the listed types, read in small batches. */
function useFieldCounts(types: readonly ContentType[]) {
  const [counts, setCounts] = useState<ReadonlyMap<string, number | "failed">>(new Map());
  const ids = types.filter(type => !sections(type)).map(type => type.type_id).join(",");
  useEffect(() => {
    const request = new AbortController();
    const pending = ids ? ids.split(",") : [];
    void (async () => {
      for (let start = 0; start < pending.length && !request.signal.aborted; start += 6) {
        const batch = pending.slice(start, start + 6);
        const results = await Promise.all(batch.map(id => readTypeSchema(id, request.signal)
          .then(schema => [id, schema.definition.fields?.length ?? 0] as const, () => [id, "failed"] as const)));
        if (request.signal.aborted) return;
        setCounts(previous => new Map([...previous, ...results]));
      }
    })();
    return () => request.abort();
  }, [ids]);
  return counts;
}

export function TypeList({context}: {context: DeskScreenContext}) {
  const t = useMessages(typesMessages);
  const ts = useMessages(schemaMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const {location, types, reloadTypes, setBusy} = context;
  const view = (["menu", "hidden"].includes(location.query.get("view") ?? "") ? location.query.get("view") : "all") as View;
  const search = location.query.get("s") ?? "";
  const [draft, setDraft] = useState(search);
  const [enabling, setEnabling] = useState(false);
  const [problem, setProblem] = useState("");
  const counts = useFieldCounts(types);
  useEffect(() => setDraft(search), [search]);
  useEffect(() => { setBusy(enabling); return () => setBusy(false); }, [enabling, setBusy]);

  const hidden = (type: ContentType) => sections(type) || !!type.settings?.hide_from_menu;
  const inView = (type: ContentType) => view === "all" || (view === "hidden") === hidden(type);
  const query = search.trim().toLocaleLowerCase(locale);
  const rows = types.filter(type => inView(type) && (!query ||
    [type.label, type.settings?.singular_label ?? "", type.key, type.namespace ?? "", type.settings?.plural_label ?? ""].some(text => text.toLocaleLowerCase(locale).includes(query))))
    .sort((left, right) => (left.settings?.singular_label || left.label).localeCompare(right.settings?.singular_label || right.label, locale));
  const numbers = new Intl.NumberFormat(locale);
  const views: ListView[] = [
    {key: "all", label: t("All"), count: types.length, current: view === "all", href: deskHref("types")},
    {key: "menu", label: t("In the menu"), count: types.filter(type => !hidden(type)).length, current: view === "menu", href: deskHref("types", {view: "menu"})},
    {key: "hidden", label: t("Hidden from the menu"), count: types.filter(hidden).length, current: view === "hidden", href: deskHref("types", {view: "hidden"})},
  ];
  const supports = (type: ContentType) => {
    if (sections(type)) return t("Body only");
    const list = type.settings?.supports;
    if (!list) return t("Every box");
    if (!list.length) return t("Title only");
    return <span className="ps-types-pills">{typeSupports.filter(box => list.includes(box)).map(box =>
      <span className="ps-types-pill" key={box}>{t(supportLabels[box])}</span>)}</span>;
  };
  const columns: ListColumn<ContentType>[] = [
    {key: "type", header: t("Type"), primary: true, render: type => <>
      <a className="ps-types-name" href={deskHref(`types/${type.type_id}`)}><strong><bdi>{type.settings?.singular_label || type.label}</bdi></strong></a>
      {type.settings?.description && <p className="ps-types-description">{type.settings.description}</p>}
    </>},
    {key: "key", header: t("Key"), render: type => <code>{type.namespace ? `${type.namespace}/${type.key}` : type.key}</code>},
    {key: "fields", header: t("Fields"), className: "ps-types-number", render: type => {
      if (sections(type)) return <span className="ps-muted">{t("None")}</span>;
      const count = counts.get(type.type_id);
      return count === undefined ? <span className="ps-muted">…</span> : count === "failed" ? "—" : numbers.format(count);
    }},
    {key: "menu", header: t("Menu"), render: type => hidden(type) ? <span className="ps-types-pill is-off">{t("Hidden")}</span>
      : <>{type.settings?.menu_label || type.settings?.plural_label || type.label}
        <span className="ps-muted"> · {t("Position {position}", {position: type.settings?.menu_position || defaultTypeMenuOrder})}</span></>},
    {key: "supports", header: t("Editor boxes"), render: supports},
    {key: "archive", header: t("Archive"), render: type => sections(type) || !archivePath(type) ? <span className="ps-muted">{t("None")}</span>
      : <code className="ps-types-archive">{archivePath(type)}</code>},
  ];
  const enableSections = async () => {
    setEnabling(true); setProblem("");
    try {
      await api<{type_id: string}>("/sections/enable", "POST");
      reloadTypes();
    } catch (error) { setProblem(errorText(error)); }
    finally { setEnabling(false); }
  };
  const created = location.query.get("created") === "1";
  const saved = location.query.get("saved") === "1";

  return <main className="ps-main ps-types" id="main">
    <ScreenHeader title={t("Content types")} action={{label: t("Add new type"), href: deskHref("types/new")}}
      actions={!types.some(sections) ? <button type="button" className="rc-page-action" disabled={enabling} onClick={() => void enableSections()}>
        {ts("Enable reusable sections")}</button> : undefined}>
      <p className="ps-muted ps-types-lede">{t("Each type has its own fields, admin menu section and public archive.")}</p>
      {(created || saved) && <Notice tone="success" onDismiss={() => navigate(deskHref("types"), {replace: true})} dismissLabel={labels.dismiss}>
        <p>{t(created ? "Content type created." : "Type settings saved.")}</p>
      </Notice>}
      {problem && <Notice tone="error"><p><span lang="en">{problem}</span></p></Notice>}
    </ScreenHeader>
    <ListTable label={t("Content types list")} rows={rows} rowKey={type => type.type_id} rowLabel={type => type.label} columns={columns}
      views={{label: t("Content types"), views, formatCount: count => `(${numbers.format(count)})`}}
      search={{label: t("Search types"), buttonLabel: t("Search types"), value: draft, onChange: setDraft,
        onSubmit: value => navigate(deskHref("types", {view: view === "all" ? undefined : view, s: value.trim()}))}}
      rowActions={type => [
        {key: "edit", label: t("Edit"), href: deskHref(`types/${type.type_id}`), ariaLabel: `${t("Edit")} ${type.label}`},
        ...(sections(type) ? [] : [{key: "fields", label: t("Fields"), href: deskHref(groupPath({location: "type", key: type.type_id})), ariaLabel: `${t("Fields")} ${type.label}`}]),
        {key: "export", label: t("Export"), href: `/api/v1/types/${encodeURIComponent(type.type_id)}/export`, ariaLabel: `${t("Export")} ${type.label}`},
        ...(sections(type) ? [] : [{key: "articles", label: t("View articles"), href: deskHref("articles", {type: typeQueryValue(type, types)}), ariaLabel: `${t("View articles")} ${type.label}`}]),
      ]}
      labels={labels.listTable}
      empty={search ? t("No types match this search.") : t("No types are registered.")}/>
  </main>;
}
