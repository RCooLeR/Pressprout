import {useEffect, useMemo, useState} from "react";
import {Dialog, FormActions, FormTable, FormTableRow, ListTable, Notice, PostBox, ScreenHeader, SegmentedControl} from "@rcooler/react-admin";
import {APIError, can} from "../../api";
import type {ContentType} from "../../api";
import {useMessages} from "../../desk-language";
import {languageName} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref, navigate} from "../../desk/router";
import {isReusableSectionType} from "../../sections";
import {changesPageTree} from "./page-tree-screen";
import {displayItem, effectiveSection, parentMap, sectionChain, suggestSectionKey, validSectionKey} from "./page-tree-model";
import type {EffectiveValue, ValueSource} from "./page-tree-model";
import {loadMenus} from "../menus/menus-api";
import {createSiteSection, deleteSiteSection, loadPageTree, loadSiteSections, saveSiteSection} from "./pages-api";
import type {PageTreeData, SectionNavigation, SectionTheme, SiteSection, SiteSectionInput, SiteSectionList} from "./pages-api";
import {gardensMessages} from "../settings/gardens-messages";
import {pagesMessages} from "./pages-messages";

// Pages › Site sections: the list, and one section's settings with the values its pages inherit.
// Binding a saved menu needs the menus capability; everything else needs content for every language.

type Message = Extract<keyof typeof pagesMessages, string>;

interface Loaded {list: SiteSectionList; tree: PageTreeData}

function useSectionData(attempt: number, garden: string) {
  const [data, setData] = useState<Loaded & {attempt: number; garden: string}>();
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    setFailed(false);
    Promise.all([loadSiteSections(controller.signal, garden), loadPageTree(controller.signal, "", "", garden)])
      .then(([list, tree]) => { if (!controller.signal.aborted) setData({list, tree, attempt, garden}); })
      .catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [attempt, garden]);
  return {data: data?.attempt === attempt && data.garden === garden ? data : undefined, failed};
}

export function SiteSectionsScreen({context}: {context: DeskScreenContext}) {
  const rest = context.rest;
  const gardenKey = context.activeGarden && !context.activeGarden.main ? context.activeGarden.key : "";
  if (rest === "new") return <SiteSectionForm key={`new:${gardenKey}`} context={context}/>;
  if (rest) return <SiteSectionForm key={`${rest}:${gardenKey}`} context={context} sectionKey={decodeURIComponent(rest.replace(/^edit\//, ""))}/>;
  return <SiteSectionList key={gardenKey} context={context}/>;
}

function useLabels(context: DeskScreenContext, data: Loaded | undefined) {
  const t = useMessages(pagesMessages);
  const languages = context.activeGarden?.languages ?? context.session.site_languages;
  const defaultLocale = languages?.default ?? "en";
  const nodes = data?.tree.nodes ?? [];
  const rootTitle = (group: string) => {
    const node = nodes.find(item => item.translation_group_id === group);
    return (node && displayItem(node, defaultLocale, defaultLocale)?.title.trim()) || t("(no title)");
  };
  const layoutLabel = (theme: SectionTheme, key?: string) => !key ? t("Inherit")
    : theme.section_layouts.find(layout => layout.key === key)?.label ?? t("{key} (not in the active theme)", {key});
  const setLabel = (theme: SectionTheme, key?: string) => !key ? t("Inherit")
    : theme.token_sets.find(set => set.key === key)?.label ?? t("{key} (not in the active theme)", {key});
  const navigationLabel = (navigation?: SectionNavigation, menu?: string) => navigation === "tree" ? t("Pages in this section")
    : navigation === "menu" ? t("Menu {key}", {key: menu ?? ""}) : navigation === "none" ? t("None") : t("Inherit");
  return {rootTitle, layoutLabel, setLabel, navigationLabel, defaultLocale};
}

function SiteSectionList({context}: {context: DeskScreenContext}) {
  const t = useMessages(pagesMessages);
  const gt = useMessages(gardensMessages);
  const labels = useAdminPatternLabels();
  const gardenKey = context.activeGarden && !context.activeGarden.main ? context.activeGarden.key : "";
  const [attempt, setAttempt] = useState(0);
  const {data, failed} = useSectionData(attempt, gardenKey);
  const {rootTitle, layoutLabel, setLabel, navigationLabel} = useLabels(context, data);
  const [deleting, setDeleting] = useState<SiteSection>();
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: Message}>();
  const writable = changesPageTree(context.session);
  const typeName = (id: string) => context.types.find(type => type.type_id === id)?.label ?? id;

  async function remove(section: SiteSection) {
    setPending(true);
    try {
      await deleteSiteSection(section.key, section.version, gardenKey);
      setNotice({tone: "success", text: "Site section deleted."});
      setAttempt(value => value + 1);
    } catch {
      setNotice({tone: "error", text: "The site section could not be deleted."});
    } finally {
      setPending(false);
      setDeleting(undefined);
    }
  }

  return <main id="main" className="ps-main ps-site-sections" aria-labelledby="ps-site-sections-title">
    <ScreenHeader title={<span id="ps-site-sections-title">{t("Site sections")}</span>}
      action={writable ? {label: t("Add site section"), href: deskHref("pages/sections/new")} : undefined}
      actions={<a className="rc-button" href={deskHref("pages/tree")}>{t("Open the page tree")}</a>}>
      <p className="ps-screen-lead">{t("Site sections change layout, colors, and navigation for a branch of pages inside the current garden. For separate languages or permissions, use Gardens.")}</p>
      {context.activeGarden && !context.activeGarden.main && <Notice tone="info">{gt("Viewing site sections for garden: {name}", {name: context.activeGarden.name})}</Notice>}
      {notice && <Notice tone={notice.tone} onDismiss={() => setNotice(undefined)} dismissLabel={labels.dismiss}>{t(notice.text)}</Notice>}
    </ScreenHeader>
    {!data && !failed && <p role="status">{t("Loading site sections…")}</p>}
    {failed && <Notice tone="error"><p>{t("Could not load site sections.")}</p>
      <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>}
    {data && <ListTable label={t("Site sections")} rows={data.tree.sections} rowKey={section => section.key} rowLabel={section => section.key}
      labels={labels.listTable} empty={t("No site sections yet. Make a page in the page tree a site section.")}
      columns={[
        {key: "section", header: t("Section"), primary: true, render: section => <a href={deskHref(`pages/sections/edit/${section.key}`)}><code>{section.key}</code></a>},
        {key: "root", header: t("Root page"), render: section => rootTitle(section.root_group_id)},
        {key: "layout", header: t("Layout"), render: section => layoutLabel(data.list.theme, section.layout)},
        {key: "tokens", header: t("Token set"), render: section => setLabel(data.list.theme, section.token_set)},
        {key: "navigation", header: t("Navigation"), render: section => navigationLabel(section.navigation, section.menu_key)},
        {key: "types", header: t("Member types"), render: section => section.type_ids.map(typeName).join(", ") || "—"},
      ]}
      rowActions={section => [
        {key: "edit", label: t("Edit"), href: deskHref(`pages/sections/edit/${section.key}`)},
        ...(writable ? [{key: "delete", label: t("Delete"), tone: "danger" as const, disabled: pending,
          ariaLabel: t("Delete site section {key}", {key: section.key}), onSelect: () => setDeleting(section)}] : []),
      ]}/>}
    <Dialog open={!!deleting} size="small" title={t("Delete site section {key}?", {key: deleting?.key ?? ""})} onClose={() => setDeleting(undefined)}
      closeLabel={t("Cancel")} footer={<>
        <button type="button" className="rc-button rc-button-danger" disabled={pending} onClick={() => deleting && void remove(deleting)}>{t("Delete")}</button>
        <button type="button" className="rc-button" disabled={pending} onClick={() => setDeleting(undefined)}>{t("Cancel")}</button>
      </>}>
      <p>{t("Its pages stay in the page tree and lose the section's layout, look and navigation.")}</p>
    </Dialog>
  </main>;
}

interface Draft {
  version: number;
  key: string;
  root: string;
  layout: string;
  tokenSet: string;
  navigation: SectionNavigation;
  menuKey: string;
  types: string[];
}

const toDraft = (section: SiteSection): Draft => ({version: section.version, key: section.key, root: section.root_group_id, layout: section.layout ?? "", tokenSet: section.token_set ?? "",
  navigation: section.navigation ?? "", menuKey: section.menu_key ?? "", types: [...section.type_ids]});

const toInput = (draft: Draft, create: boolean, expected_tree_version: number): SiteSectionInput => ({expected_tree_version, ...(create ? {key: draft.key, root_group_id: draft.root} : {}),
  layout: draft.layout, token_set: draft.tokenSet, navigation: draft.navigation, menu_key: draft.navigation === "menu" ? draft.menuKey : "", type_ids: draft.types});

function SiteSectionForm({context, sectionKey}: {context: DeskScreenContext; sectionKey?: string}) {
  const t = useMessages(pagesMessages);
  const labels = useAdminPatternLabels();
  const {session, types, setDirty, setBusy, activeGarden} = context;
  const gardenKey = activeGarden && !activeGarden.main ? activeGarden.key : "";
  const create = sectionKey === undefined;
  const [attempt, setAttempt] = useState(0);
  const {data, failed} = useSectionData(attempt, gardenKey);
  const {rootTitle, defaultLocale} = useLabels(context, data);
  const writable = changesPageTree(session);
  const bindsMenus = can(session, "menus");
  const section = data?.tree.sections.find(item => item.key === sectionKey);
  const [draft, setDraft] = useState<Draft>();
  const [keyTouched, setKeyTouched] = useState(false);
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error" | "warning"; text: Message}>();
  const locales = (activeGarden?.languages ?? session.site_languages)?.locales ?? [];
  const [menuLocale, setMenuLocale] = useState(defaultLocale);
  const [menus, setMenus] = useState<{key: string; name?: string}[]>();
  const [menusFailed, setMenusFailed] = useState(false);

  useEffect(() => {
    if (!data || draft) return;
    if (section) setDraft(toDraft(section));
    else if (create) {
      const root = context.location.query.get("root") ?? "";
      const taken = new Set(data.tree.sections.map(item => item.root_group_id));
      const valid = data.tree.nodes.some(node => node.translation_group_id === root) && !taken.has(root) ? root : "";
      setDraft({version: 0, key: valid ? suggestSectionKey(rootTitle(valid)) : "", root: valid, layout: "", tokenSet: "", navigation: "", menuKey: "", types: []});
    }
  }, [data, draft, section, create, context.location.query, rootTitle]);

  useEffect(() => {
    if (!bindsMenus) return;
    const controller = new AbortController();
    loadMenus(menuLocale, controller.signal, gardenKey).then(result => { if (!controller.signal.aborted) setMenus(result); })
      .catch(() => { if (!controller.signal.aborted) setMenusFailed(true); });
    return () => controller.abort();
  }, [bindsMenus, menuLocale, gardenKey]);

  const saved = section ? toDraft(section) : undefined;
  const dirty = !!draft && (create ? !!draft.root || !!draft.key : JSON.stringify(draft) !== JSON.stringify(saved));
  useEffect(() => setDirty(dirty && !pending), [dirty, pending, setDirty]);
  useEffect(() => setBusy(pending), [pending, setBusy]);

  const theme = data?.list.theme;
  const parents = useMemo(() => parentMap(data?.tree.nodes ?? []), [data]);
  const preview = useMemo(() => {
    if (!data || !draft || !theme) return undefined;
    const own: SiteSection = {key: draft.key || "…", root_group_id: draft.root, layout: draft.layout, token_set: draft.tokenSet,
      navigation: draft.navigation, menu_key: draft.menuKey, type_ids: draft.types, version: draft.version};
    const others = data.tree.sections.filter(item => item.key !== sectionKey);
    const chain = draft.root ? sectionChain(draft.root, parents, [...others, own]) : [own];
    return effectiveSection(chain, theme);
  }, [data, draft, theme, parents, sectionKey]);

  if (!create && data && !section) {
    return <main id="main" className="ps-main ps-site-section"><ScreenHeader title={t("Site sections")}/>
      <Notice tone="error"><p>{t("This site section no longer exists.")}</p><a href={deskHref("pages/sections")}>{t("Back to site sections")}</a></Notice></main>;
  }

  const menuLocked = !bindsMenus;
  const menuBound = saved?.navigation === "menu";
  const navigationOptions: {value: SectionNavigation | "inherit"; label: string; disabled?: boolean}[] = [
    {value: "inherit", label: t("Inherit"), disabled: menuLocked && menuBound},
    {value: "tree", label: t("Pages in this section"), disabled: menuLocked && menuBound},
    {value: "menu", label: t("Saved menu"), disabled: menuLocked},
    {value: "none", label: t("None"), disabled: menuLocked && menuBound},
  ];
  const claimed = new Map((data?.tree.sections ?? []).filter(item => item.key !== sectionKey).flatMap(item => item.type_ids.map(id => [id, item.key] as const)));
  const memberTypes = types.filter((type: ContentType) => !(type.key === "page" && (type.namespace ?? "core") === "core") && !isReusableSectionType(type));
  const roots = new Set((data?.tree.sections ?? []).map(item => item.root_group_id));
  const rootChoices = (data?.tree.nodes ?? []).filter(node => !roots.has(node.translation_group_id));
  const keyValid = !create || (!!draft && validSectionKey(draft.key));
  const complete = !!draft && keyValid && !!draft.root && (draft.navigation !== "menu" || !!draft.menuKey);
  const swatches = theme?.token_sets.find(set => set.key === draft?.tokenSet);
  const colorTokens = new Set(theme?.tokens.filter(token => token.type === "color").map(token => token.key));

  const source = (value: ValueSource) => value.kind === "section" ? (value.key === (draft?.key || "…") ? t("This section") : t("Site section {key}", {key: value.key}))
    : value.kind === "layout" ? t("The layout's token set ({key})", {key: value.key}) : t("Theme default");
  const effectiveRow = (label: string, value: EffectiveValue<string>, text: string) =>
    <tr><th scope="row">{label}</th><td>{text}</td><td>{source(value.source)}</td></tr>;

  async function save() {
    if (!data || !draft || !complete || pending || !writable || !dirty) return;
    setPending(true);
    setNotice(undefined);
    try {
      if (create) {
        const created = await createSiteSection(toInput(draft, true, data.tree.version), gardenKey);
        setDirty(false);
        navigate(deskHref(`pages/sections/edit/${created.key}`), {force: true});
        return;
      }
      if (!section) return;
      await saveSiteSection(section.key, toInput(draft, false, data.tree.version), draft.version, gardenKey);
      setDraft(undefined);
      setNotice({tone: "success", text: "Site section saved."});
      setAttempt(value => value + 1);
    } catch (error) {
      const code = error instanceof APIError ? (error.payload as {type?: string} | null)?.type ?? "" : "";
      if (code.endsWith(":section-tree-changed")) {
        setAttempt(value => value + 1);
        setNotice({tone: "warning", text: "The page tree changed. Review the updated inherited settings before saving again."});
        return;
      }
      setNotice({tone: "error", text: code.endsWith(":stale") ? "The site section changed elsewhere. Reload it before saving again."
        : code.endsWith(":site-section-key") ? "Another site section already uses this key."
        : code.endsWith(":site-section-type") ? "A selected type already belongs to another site section."
        : code.endsWith(":site-section-root-taken") ? "This page is already the root of a site section."
        : code.endsWith(":site-section-menu") ? "Showing a saved menu needs the menus capability."
        : "The site section could not be saved."});
    } finally {
      setPending(false);
    }
  }

  const title = create ? t("New site section") : t("Site section {key}", {key: sectionKey ?? ""});
  return <main id="main" className="ps-main ps-site-section" aria-labelledby="ps-site-section-title">
    <ScreenHeader title={<span id="ps-site-section-title">{title}</span>}
      actions={<a className="rc-button" href={deskHref("pages/sections")}>{t("Back to site sections")}</a>}>
      {notice && <Notice tone={notice.tone} onDismiss={() => setNotice(undefined)} dismissLabel={labels.dismiss}>{t(notice.text)}
        {notice.text === "The site section changed elsewhere. Reload it before saving again." &&
          <button type="button" className="rc-button" onClick={() => { setDraft(undefined); setNotice(undefined); setAttempt(value => value + 1); }}>{t("Reload")}</button>}
      </Notice>}
      {!writable && <Notice tone="info">{t("You can read the page tree. Changing it needs content access for every language.")}</Notice>}
    </ScreenHeader>
    {!data && !failed && <p role="status">{t("Loading site sections…")}</p>}
    {failed && <Notice tone="error"><p>{t("Could not load site sections.")}</p>
      <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></Notice>}
    {data && theme && draft && <form className="ps-site-section-form" onSubmit={event => { event.preventDefault(); void save(); }}>
      <fieldset disabled={!writable || pending}>
        <FormTable>
          <FormTableRow label={t("Root page")} description={create ? t("Only pages in the page tree that are not already a section root can be chosen.") : undefined}>
            {control => create
              ? <select {...control} className="form-select" value={draft.root} onChange={event => {
                  const root = event.target.value;
                  setDraft({...draft, root, key: keyTouched ? draft.key : suggestSectionKey(rootTitle(root))});
                }}>
                <option value="">{t("Choose a page")}</option>
                {rootChoices.map(node => <option key={node.translation_group_id} value={node.translation_group_id}>{rootTitle(node.translation_group_id)}</option>)}
              </select>
              : <p {...control}><strong>{rootTitle(draft.root)}</strong> · <a href={deskHref("pages/tree")}>{t("Open the page tree")}</a></p>}
          </FormTableRow>
          {create && <FormTableRow label={t("Key")} description={t("Lowercase letters, digits and single hyphens, starting with a letter. The key cannot change later.")}
            error={draft.key && !keyValid ? <span role="status">{t("Enter a key of lowercase letters, digits and single hyphens.")}</span> : undefined}>
            {control => <input {...control} className="form-control" value={draft.key} maxLength={48} spellCheck={false} autoComplete="off"
              onChange={event => { setKeyTouched(true); setDraft({...draft, key: event.target.value}); }}/>}
          </FormTableRow>}
          <FormTableRow label={t("Layout")} description={theme.section_layouts.length ? t("Pages render with this layout family's templates. Inherit takes it from the enclosing section.")
            : t("The active theme offers no section layouts.")}>
            {control => <select {...control} className="form-select" value={draft.layout} onChange={event => setDraft({...draft, layout: event.target.value})}>
              <option value="">{t("Inherit")}</option>
              {theme.section_layouts.map(layout => <option key={layout.key} value={layout.key}>{layout.label}</option>)}
              {draft.layout && !theme.section_layouts.some(layout => layout.key === draft.layout) &&
                <option value={draft.layout}>{t("{key} (not in the active theme)", {key: draft.layout})}</option>}
            </select>}
          </FormTableRow>
          <FormTableRow label={t("Token set")} description={theme.token_sets.length ? t("A token set changes design tokens such as colours for every page of the section.")
            : t("The active theme offers no token sets.")}>
            {control => <div className="ps-site-section-tokens">
              <select {...control} className="form-select" value={draft.tokenSet} onChange={event => setDraft({...draft, tokenSet: event.target.value})}>
                <option value="">{t("Inherit")}</option>
                {theme.token_sets.map(set => <option key={set.key} value={set.key}>{set.label}</option>)}
                {draft.tokenSet && !theme.token_sets.some(set => set.key === draft.tokenSet) &&
                  <option value={draft.tokenSet}>{t("{key} (not in the active theme)", {key: draft.tokenSet})}</option>}
              </select>
              {swatches && <ul className="ps-site-section-swatches" aria-hidden="true">
                {Object.entries(swatches.values).filter(([token]) => colorTokens.has(token)).map(([token, value]) =>
                  <li key={token} title={token}><span style={{background: value}}/>{token}</li>)}
              </ul>}
            </div>}
          </FormTableRow>
          <FormTableRow group label={t("Navigation")} description={menuLocked ? t("Showing a saved menu needs the menus capability.") : t("Choose how the section's navigation is built.")}>
            {() => <SegmentedControl label={t("Navigation")} value={draft.navigation || "inherit"} options={navigationOptions}
              onChange={value => setDraft({...draft, navigation: value === "inherit" ? "" : value, menuKey: value === "menu" ? draft.menuKey : ""})}/>}
          </FormTableRow>
          {draft.navigation === "menu" && bindsMenus && locales.length > 1 && <FormTableRow label={t("Menu language")}>
            {control => <select {...control} className="form-select" value={menuLocale} onChange={event => {
              setMenus(undefined);
              setMenusFailed(false);
              setMenuLocale(event.target.value);
            }}>
              {locales.map(locale => <option key={locale} value={locale}>{languageName(locale)}</option>)}
            </select>}
          </FormTableRow>}
          {draft.navigation === "menu" && <FormTableRow label={t("Menu")} description={<>
            {t("The section shows the saved menu with this key in each page's language.")} {t("Pages without a menu in their language show no navigation links.")}
          </>}
            error={menusFailed ? <span role="status">{t("Could not load the saved menus.")}</span> : undefined}>
            {control => bindsMenus
              ? <select {...control} className="form-select" value={draft.menuKey} onChange={event => setDraft({...draft, menuKey: event.target.value})}>
                <option value="">{t("Choose a menu")}</option>
                {(menus ?? []).map(menu => <option key={menu.key} value={menu.key}>{menu.name ? `${menu.name} (${menu.key})` : menu.key}</option>)}
                {draft.menuKey && !(menus ?? []).some(menu => menu.key === draft.menuKey) && <option value={draft.menuKey}>{draft.menuKey}</option>}
              </select>
              : <p {...control}><code>{draft.menuKey}</code></p>}
          </FormTableRow>}
          {bindsMenus && menus && menus.length === 0 && draft.navigation === "menu" &&
            <Notice tone="warning" inline>{t("No saved menus in {language}.", {language: menuLocale})}</Notice>}
          <FormTableRow group label={t("Member types")} description={t("Articles of these types belong to this section when they are not in the page tree.")}>
            {() => memberTypes.map(type => {
              const owner = claimed.get(type.type_id);
              return <label key={type.type_id} className="ps-checkbox">
                <input type="checkbox" checked={draft.types.includes(type.type_id)} disabled={!!owner}
                  onChange={event => setDraft({...draft, types: event.target.checked ? [...draft.types, type.type_id] : draft.types.filter(id => id !== type.type_id)})}/>
                {type.label}{owner && <span className="ps-muted"> · {t("Belongs to {key}", {key: owner})}</span>}
              </label>;
            })}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={!complete || pending || (!create && !dirty)}>
            {create ? t("Create site section") : t("Save section")}</button>
        </FormActions>
      </fieldset>
    </form>}
    {preview && draft && theme && <PostBox title={t("Effective values")} className="ps-site-section-effective">
      <p className="ps-muted">{t("What the section's pages get, and where each value comes from.")}</p>
      <table className="table ps-site-section-values">
        <thead><tr><th scope="col">{t("Setting")}</th><th scope="col">{t("Value")}</th><th scope="col">{t("From")}</th></tr></thead>
        <tbody>
          {effectiveRow(t("Layout"), preview.layout, preview.layout.value
            ? theme.section_layouts.find(layout => layout.key === preview.layout.value)?.label ?? preview.layout.value : t("No section layout"))}
          {effectiveRow(t("Token set"), preview.tokenSet, preview.tokenSet.value
            ? theme.token_sets.find(set => set.key === preview.tokenSet.value)?.label ?? preview.tokenSet.value : t("Site tokens"))}
          {effectiveRow(t("Navigation"), preview.navigation, preview.navigation.value === "menu" ? t("Menu {key}", {key: preview.navigation.menuKey})
            : preview.navigation.value === "none" ? t("None") : t("Pages in this section"))}
        </tbody>
      </table>
    </PostBox>}
  </main>;
}
