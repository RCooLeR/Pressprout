import {useEffect, useMemo, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {ContentType, SiteLanguages} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskLocales, languageName} from "../../desk-language-packs";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {isReusableSectionType} from "../../sections";
import {copyGarden, createGarden, deleteGarden, deleteGardenFormerAddress, listGardensWithTheme, updateGarden} from "./gardens-api";
import type {GardenDetail} from "./gardens-api";
import {loadMenus} from "../menus/menus-api";
import type {MenuSummary} from "../menus/menus-api";
import type {SectionNavigation, SectionTheme} from "../pages/pages-api";
import {gardensMessages} from "./gardens-messages";
import {publicPathDisplay} from "./permalinks";
import {deskHref} from "../../desk/router";

function slugifyGarden(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
}

function canonicalLanguageTag(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  try {
    const canonical = Intl.getCanonicalLocales(trimmed)[0] ?? "";
    if (!canonical || canonical.length > 35 || canonical === "und") return "";
    return canonical;
  } catch {
    return "";
  }
}

function examplePaths(fullAddress: string, segsBefore: number, trailingSlash: boolean, defaultLocale = "en", secondLocale = "ja") {
  const langs: SiteLanguages = {
    default: defaultLocale,
    locales: [defaultLocale, secondLocale],
    trailing_slash: trailingSlash,
    garden: fullAddress && fullAddress !== "/" ? {full_address: fullAddress, segments_before_language: segsBefore} : undefined,
  };
  return {
    primary: publicPathDisplay("/page", langs),
    secondary: publicPathDisplay(`/${secondLocale}/page`, langs),
  };
}

export function GardensScreen({types, languages, onBusy, refreshSession}: {
  types: readonly ContentType[];
  languages?: SiteLanguages;
  onBusy: (busy: boolean) => void;
  refreshSession: () => Promise<void>;
}) {
  const t = useMessages(gardensMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const selectableTypes = useMemo(() => types.filter(type => !isReusableSectionType(type)), [types]);
  const trailing = languages?.trailing_slash !== false;
  const siteDefaultLocale = languages?.default || "en";
  const sampleSecondLocale = useMemo(() => languages?.locales?.find(l => l !== siteDefaultLocale) || "ja", [languages, siteDefaultLocale]);

  const [gardens, setGardens] = useState<GardenDetail[]>([]);
  const [theme, setTheme] = useState<SectionTheme>();
  const [savedMenus, setSavedMenus] = useState<MenuSummary[]>([]);
  const [editSavedMenus, setEditSavedMenus] = useState<MenuSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [problem, setProblem] = useState("");

  // Create form state
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const [address, setAddress] = useState("");
  const [addressTouched, setAddressTouched] = useState(false);
  const [parentID, setParentID] = useState("");
  const [segsBefore, setSegsBefore] = useState(1);
  const [defaultLocale, setDefaultLocale] = useState(siteDefaultLocale);
  const [customDefaultLocale, setCustomDefaultLocale] = useState(false);
  const [extraLocales, setExtraLocales] = useState<string[]>([]);
  const [extraPicker, setExtraPicker] = useState("");
  const [customExtraTag, setCustomExtraTag] = useState("");
  const [langProblem, setLangProblem] = useState("");
  const [allTypes, setAllTypes] = useState(true);
  const [selectedTypeIDs, setSelectedTypeIDs] = useState<string[]>([]);
  const [layout, setLayout] = useState("");
  const [tokenSet, setTokenSet] = useState("");
  const [navigation, setNavigation] = useState<SectionNavigation>("");
  const [menuKey, setMenuKey] = useState("");

  // Inline edit state
  const [editingID, setEditingID] = useState<string | null>(null);
  const [editName, setEditName] = useState("");
  const [editAddress, setEditAddress] = useState("");
  const [editSegsBefore, setEditSegsBefore] = useState(1);
  const [editAllTypes, setEditAllTypes] = useState(true);
  const [editTypeIDs, setEditTypeIDs] = useState<string[]>([]);
  const [editLayout, setEditLayout] = useState("");
  const [editTokenSet, setEditTokenSet] = useState("");
  const [editNavigation, setEditNavigation] = useState<SectionNavigation>("");
  const [editMenuKey, setEditMenuKey] = useState("");

  // Inline copy state
  const [copyingID, setCopyingID] = useState<string | null>(null);
  const [copyName, setCopyName] = useState("");
  const [copyKey, setCopyKey] = useState("");
  const [copyKeyTouched, setCopyKeyTouched] = useState(false);
  const [copyAddress, setCopyAddress] = useState("");
  const [copyAddressTouched, setCopyAddressTouched] = useState(false);
  const [copyParentID, setCopyParentID] = useState("");
  const [copySegsBefore, setCopySegsBefore] = useState(1);
  const [copyPublish, setCopyPublish] = useState(false);

  useEffect(() => onBusy(busy), [busy, onBusy]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setLoadFailed(false);
    listGardensWithTheme(controller.signal).then(res => {
      if (controller.signal.aborted) return;
      setGardens(res.items);
      setTheme(res.theme);
      setLoading(false);
    }, () => {
      if (controller.signal.aborted) return;
      setLoadFailed(true);
      setLoading(false);
    });
    loadMenus(siteDefaultLocale, controller.signal).then(
      menus => { if (!controller.signal.aborted) setSavedMenus(menus); },
      () => undefined,
    );
    return () => controller.abort();
  }, [attempt, siteDefaultLocale]);

  useEffect(() => {
    if (!editingID) { setEditSavedMenus([]); return; }
    const target = gardens.find(g => g.garden_id === editingID);
    if (!target) { setEditSavedMenus([]); return; }
    const controller = new AbortController();
    loadMenus(target.languages.default || siteDefaultLocale, controller.signal, target.main ? "" : target.key).then(
      menus => { if (!controller.signal.aborted) setEditSavedMenus(menus); },
      () => { if (!controller.signal.aborted) setEditSavedMenus([]); },
    );
    return () => controller.abort();
  }, [editingID, gardens, siteDefaultLocale]);

  const languageOptions = useMemo(
    () => Array.from(new Set([...(languages?.locales ?? []), ...deskLocales]))
      .sort((a, b) => languageName(a).localeCompare(languageName(b), locale)),
    [languages, locale],
  );
  const availableExtraLanguages = useMemo(() => {
    const taken = new Set([defaultLocale.toLowerCase(), ...extraLocales.map(l => l.toLowerCase())]);
    return languageOptions.filter(tag => !taken.has(tag.toLowerCase()));
  }, [languageOptions, defaultLocale, extraLocales]);

  const addExtraLanguage = (raw: string) => {
    const canonical = canonicalLanguageTag(raw);
    if (!canonical) {
      setLangProblem(t("Enter a supported language tag, such as en or uk."));
      return;
    }
    setLangProblem("");
    if (canonical.toLowerCase() !== defaultLocale.toLowerCase() &&
        !extraLocales.some(tag => tag.toLowerCase() === canonical.toLowerCase())) {
      setExtraLocales(prev => [...prev, canonical]);
    }
    setExtraPicker("");
    setCustomExtraTag("");
  };

  const parentCandidates = useMemo(
    () => gardens.filter(g => !g.main && !g.parent_garden_id && g.state !== "separate"),
    [gardens],
  );
  const chosenParent = useMemo(() => parentCandidates.find(g => g.garden_id === parentID), [parentCandidates, parentID]);
  const previewAddr = address.trim() || "patents";
  const previewFullAddr = chosenParent ? `/${chosenParent.address}/${previewAddr}` : `/${previewAddr}`;
  const isNested = !!chosenParent;
  const gardenByID = useMemo(() => new Map(gardens.map(g => [g.garden_id, g])), [gardens]);

  const reloadAll = async (msg: string) => {
    setAttempt(a => a + 1);
    await refreshSession();
    setNotice(msg);
  };

  const handleNameChange = (value: string) => {
    setName(value);
    const derived = slugifyGarden(value);
    if (!keyTouched) setKey(derived);
    if (!addressTouched) setAddress(derived);
  };

  const handleParentChange = (nextParentID: string) => {
    setParentID(nextParentID);
    const nextParent = parentCandidates.find(g => g.garden_id === nextParentID);
    if (nextParent) setSegsBefore(nextParent.segments_before_language);
    else if (segsBefore > 1) setSegsBefore(1);
  };

  const handleCreate = async (event: React.FormEvent) => {
    event.preventDefault();
    setProblem("");
    setNotice("");
    const def = canonicalLanguageTag(defaultLocale) || (defaultLocale.trim() ? "" : siteDefaultLocale);
    if (!def) {
      setProblem(t("Enter a supported language tag, such as en or uk."));
      return;
    }
    setBusy(true);
    try {
      const extras = extraLocales.filter(tag => tag.toLowerCase() !== def.toLowerCase());
      await createGarden({
        parent_garden_id: parentID || undefined,
        key: key.trim(),
        name: name.trim(),
        address: address.trim(),
        segments_before_language: segsBefore,
        all_types: allTypes,
        type_ids: allTypes ? undefined : selectedTypeIDs,
        layout: layout.trim() || undefined,
        token_set: tokenSet.trim() || undefined,
        navigation: navigation || undefined,
        menu_key: navigation === "menu" ? menuKey.trim() : undefined,
        default_locale: def,
        locales: [def, ...extras],
      });
      setName("");
      setKey("");
      setKeyTouched(false);
      setAddress("");
      setAddressTouched(false);
      setParentID("");
      setSegsBefore(1);
      setDefaultLocale(siteDefaultLocale);
      setCustomDefaultLocale(false);
      setExtraLocales([]);
      setExtraPicker("");
      setCustomExtraTag("");
      setLangProblem("");
      setAllTypes(true);
      setSelectedTypeIDs([]);
      setLayout("");
      setTokenSet("");
      setNavigation("");
      setMenuKey("");
      await reloadAll(t("Garden created."));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const startEdit = (g: GardenDetail) => {
    setCopyingID(null);
    setEditingID(g.garden_id);
    setEditName(g.name);
    setEditAddress(g.address);
    setEditSegsBefore(g.segments_before_language);
    setEditAllTypes(g.all_types);
    setEditTypeIDs(g.type_ids ?? []);
    setEditLayout(g.layout ?? "");
    setEditTokenSet(g.token_set ?? "");
    setEditNavigation(g.navigation ?? "");
    setEditMenuKey(g.menu_key ?? "");
    setProblem("");
    setNotice("");
  };

  const startCopy = (g: GardenDetail) => {
    setEditingID(null);
    setCopyingID(g.garden_id);
    const suggested = `${g.name} copy`;
    const derived = slugifyGarden(`${g.key}-copy`);
    setCopyName(suggested);
    setCopyKey(derived);
    setCopyKeyTouched(false);
    setCopyAddress(derived);
    setCopyAddressTouched(false);
    const initialParent = g.parent_garden_id && parentCandidates.some(p => p.garden_id === g.parent_garden_id) ? g.parent_garden_id : "";
    setCopyParentID(initialParent);
    setCopySegsBefore(initialParent ? g.segments_before_language : Math.min(1, g.segments_before_language ?? 1));
    setCopyPublish(false);
    setProblem("");
    setNotice("");
  };

  const handleCopyNameChange = (value: string) => {
    setCopyName(value);
    const derived = slugifyGarden(value);
    if (!copyKeyTouched) setCopyKey(derived);
    if (!copyAddressTouched) setCopyAddress(derived);
  };

  const handleCopyParentChange = (nextParentID: string) => {
    setCopyParentID(nextParentID);
    const nextParent = parentCandidates.find(p => p.garden_id === nextParentID);
    if (nextParent) setCopySegsBefore(nextParent.segments_before_language);
    else if (copySegsBefore > 1) setCopySegsBefore(1);
  };

  const submitCopy = async (g: GardenDetail) => {
    setProblem("");
    setNotice("");
    setBusy(true);
    try {
      const res = await copyGarden(g.garden_id, {
        parent_garden_id: copyParentID || undefined,
        key: copyKey.trim(),
        name: copyName.trim(),
        address: copyAddress.trim(),
        segments_before_language: copySegsBefore,
        publish_copies: copyPublish,
      });
      setCopyingID(null);
      await reloadAll(t("Garden copied ({articles} articles, {menus} menus).", {
        articles: String(res.articles_copied),
        menus: String(res.menus_copied),
      }));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const saveEdit = async (g: GardenDetail) => {
    setProblem("");
    setNotice("");
    setBusy(true);
    try {
      await updateGarden(g.garden_id, {
        expected_version: g.version,
        name: editName.trim(),
        address: g.main || g.state === "separate" ? undefined : editAddress.trim(),
        segments_before_language: g.main || g.state === "separate" ? undefined : editSegsBefore,
        all_types: editAllTypes,
        type_ids: editAllTypes ? [] : editTypeIDs,
        layout: editLayout.trim(),
        token_set: editTokenSet.trim(),
        navigation: editNavigation,
        menu_key: editNavigation === "menu" ? editMenuKey.trim() : "",
      });
      setEditingID(null);
      await reloadAll(t("Garden updated."));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const toggleState = async (g: GardenDetail) => {
    setProblem("");
    setNotice("");
    setBusy(true);
    try {
      await updateGarden(g.garden_id, {
        expected_version: g.version,
        state: g.state === "closed" ? "open" : "closed",
      });
      await reloadAll(t("Garden updated."));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (g: GardenDetail) => {
    if (!window.confirm(t("Delete garden \"{name}\"? This cannot be undone.", {name: g.name}))) return;
    setProblem("");
    setNotice("");
    setBusy(true);
    try {
      await deleteGarden(g.garden_id, g.version);
      if (editingID === g.garden_id) setEditingID(null);
      await reloadAll(t("Garden deleted."));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const handleRemoveFormer = async (g: GardenDetail, fullAddress: string) => {
    setProblem("");
    setNotice("");
    setBusy(true);
    try {
      await deleteGardenFormerAddress(g.garden_id, fullAddress);
      await reloadAll(t("Former address removed."));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const stateLabel = (g: GardenDetail) => {
    if (g.state === "separate") return t("Separate host");
    if (g.state === "closed") return t("Closed");
    if (g.effective_state === "closed") return t("Closed (parent closed)");
    return t("Open");
  };

  const styleOptions = (fullAddr: string, nested: boolean, current: number, setCurrent: (n: number) => void, groupName: string) => {
    const choices = nested
      ? [
        {value: 1, label: t("Language after parent"), ex: examplePaths(fullAddr, 1, trailing, siteDefaultLocale, sampleSecondLocale)},
        {value: 2, label: t("Language inside"), ex: examplePaths(fullAddr, 2, trailing, siteDefaultLocale, sampleSecondLocale)},
        {value: 0, label: t("Language first"), ex: examplePaths(fullAddr, 0, trailing, siteDefaultLocale, sampleSecondLocale)},
      ]
      : [
        {value: 1, label: t("Language inside"), ex: examplePaths(fullAddr, 1, trailing, siteDefaultLocale, sampleSecondLocale)},
        {value: 0, label: t("Language first"), ex: examplePaths(fullAddr, 0, trailing, siteDefaultLocale, sampleSecondLocale)},
      ];
    return (
      <div className="ps-gardens-style-options">
        {choices.map(choice => (
          <label key={choice.value} className="ps-gardens-style-choice">
            <input type="radio" name={groupName} checked={current === choice.value} onChange={() => setCurrent(choice.value)} />
            <span>
              <strong>{choice.label}</strong>{" "}
              <code className="ps-gardens-preview">{choice.ex.primary}</code>{" · "}
              <code className="ps-gardens-preview">{choice.ex.secondary}</code>
            </span>
          </label>
        ))}
      </div>
    );
  };

  const lookFields = (
    curLayout: string, setCurLayout: (v: string) => void,
    curTokenSet: string, setCurTokenSet: (v: string) => void,
    curNav: SectionNavigation, setCurNav: (v: SectionNavigation) => void,
    curMenu: string, setCurMenu: (v: string) => void,
    menus: readonly MenuSummary[],
  ) => (
    <>
      <FormTableRow label={t("Layout")} description={t("Empty look settings inherit from the parent garden or the active theme.")}>
        {control => (
          <select {...control} value={curLayout} onChange={e => setCurLayout(e.target.value)}>
            <option value="">{t("Inherit")}</option>
            {(theme?.section_layouts ?? []).map(item => <option key={item.key} value={item.key}>{item.label}</option>)}
            {curLayout && !(theme?.section_layouts ?? []).some(item => item.key === curLayout) && <option value={curLayout}>{curLayout}</option>}
          </select>
        )}
      </FormTableRow>
      <FormTableRow label={t("Token set")}>
        {control => (
          <select {...control} value={curTokenSet} onChange={e => setCurTokenSet(e.target.value)}>
            <option value="">{t("Inherit")}</option>
            {(theme?.token_sets ?? []).map(item => <option key={item.key} value={item.key}>{item.label}</option>)}
            {curTokenSet && !(theme?.token_sets ?? []).some(item => item.key === curTokenSet) && <option value={curTokenSet}>{curTokenSet}</option>}
          </select>
        )}
      </FormTableRow>
      <FormTableRow label={t("Navigation")}>
        {control => (
          <select {...control} value={curNav} onChange={e => {
            const next = e.target.value as SectionNavigation;
            setCurNav(next);
            if (next !== "menu") setCurMenu("");
          }}>
            <option value="">{t("Inherit")}</option>
            <option value="tree">{t("Pages in this garden")}</option>
            <option value="menu">{t("Saved menu")}</option>
            <option value="none">{t("None")}</option>
          </select>
        )}
      </FormTableRow>
      {curNav === "menu" && (
        <FormTableRow label={t("Saved menu")}>
          {control => menus.length > 0 ? (
            <select {...control} className="form-select" value={curMenu} onChange={e => setCurMenu(e.target.value)}>
              <option value="">{t("Choose a menu")}</option>
              {menus.map(menu => <option key={menu.key} value={menu.key}>{menu.name} ({menu.key})</option>)}
              {curMenu && !menus.some(menu => menu.key === curMenu) && <option value={curMenu}>{curMenu}</option>}
            </select>
          ) : (
            <input {...control} type="text" maxLength={48} spellCheck={false} value={curMenu} onChange={e => setCurMenu(e.target.value)} />
          )}
        </FormTableRow>
      )}
    </>
  );

  return (
    <main id="main" className="ps-main ps-settings-screen" lang={locale}>
      <ScreenHeader title={t("Gardens (Sub-sites)")} />
      <p className="ps-screen-lead">{t("Gardens divide one site into independent sections with their own public address prefix, languages, home page, archives, and page tree.")}{" "}
        <a href={deskHref("themes")}>{t("Each garden can inherit the site theme or use its own theme and design in Appearance › Themes.")}</a></p>
      {notice && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setNotice("")}>{notice}</Notice>}
      {problem && <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setProblem("")}>{problem}</Notice>}

      <PostBox title={t("Gardens")} labels={labels.postBox}>
        {loading && <p>{t("Loading gardens…")}</p>}
        {loadFailed && (
          <Notice tone="error">
            {t("Could not load gardens.")}{" "}
            <button type="button" className="ps-link-button" onClick={() => setAttempt(a => a + 1)}>{t("Retry")}</button>
          </Notice>
        )}
        {!loading && !loadFailed && (
          <>
            {gardens.length <= 1 && <p className="ps-muted">{t("No additional gardens yet. Everything lives in the Main garden at /.")}</p>}
            <div className="ps-table-scroll">
              <table className="widefat striped">
              <thead>
                <tr>
                  <th>{t("Name")}</th>
                  <th>{t("Example addresses")}</th>
                  <th>{t("Parent garden")}</th>
                  <th>{t("Theme")}</th>
                  <th>{t("State")}</th>
                  <th>{t("Articles")}</th>
                  <th>{t("Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {gardens.map(g => {
                  const parent = g.parent_garden_id ? gardenByID.get(g.parent_garden_id) : undefined;
                  const ex = examplePaths(g.full_address, g.segments_before_language, trailing, g.languages.default, g.languages.locales.find(l => l !== g.languages.default) || sampleSecondLocale);
                  const isEditing = editingID === g.garden_id;
                  const isCopying = copyingID === g.garden_id;
                  const copyParent = copyParentID ? gardenByID.get(copyParentID) : undefined;
                  const copyNested = !!copyParent && !copyParent.main;
                  const copyFullAddr = copyNested ? `/${copyParent.address}/${copyAddress.trim() || "copy"}` : `/${copyAddress.trim() || "copy"}`;
                  const editParent = g.parent_garden_id ? gardenByID.get(g.parent_garden_id) : undefined;
                  const editNested = !!editParent && !editParent.main;
                  const editFullAddr = editNested ? `/${editParent.address}/${editAddress.trim() || g.address}` : `/${editAddress.trim() || g.address}`;
                  return (
                    <tr key={g.garden_id}>
                      <td>
                        <strong>{g.parent_garden_id && !g.main ? `↳ ${g.name}` : g.name}</strong>
                        {g.main && <> <span className="ps-badge">{t("Main")}</span></>}
                        <div className="ps-muted"><code>{g.key}</code></div>
                        {g.former_addresses && g.former_addresses.length > 0 && (
                          <div className="ps-gardens-former">
                            <span className="ps-muted">{t("Former addresses")}: </span>
                            {g.former_addresses.map(fa => (
                              <span key={fa.full_address} className="ps-gardens-former-chip">
                                <code>{fa.full_address}</code>
                                <button type="button" className="ps-link-button" disabled={busy}
                                  onClick={() => void handleRemoveFormer(g, fa.full_address)}>
                                  {t("Remove")}
                                </button>
                              </span>
                            ))}
                          </div>
                        )}
                        {isEditing && (
                          <div className="ps-gardens-edit-form">
                            <FormTable>
                              <FormTableRow label={t("Name")}>
                                {control => <input {...control} type="text" value={editName} onChange={e => setEditName(e.target.value)} maxLength={120} />}
                              </FormTableRow>
                              {!g.main && g.state !== "separate" && (
                                <>
                                  <FormTableRow label={t("Address")} description={t("Renaming a garden keeps its previous address as a permanent redirect (308).")}>
                                    {control => <input {...control} type="text" value={editAddress} onChange={e => setEditAddress(e.target.value)} maxLength={48} />}
                                  </FormTableRow>
                                  <FormTableRow group label={t("Address style")}>
                                    {() => styleOptions(editFullAddr, editNested, editSegsBefore, setEditSegsBefore, `edit-style-${g.garden_id}`)}
                                  </FormTableRow>
                                </>
                              )}
                              <FormTableRow group label={t("Content types")}>
                                {() => (
                                  <div>
                                    <label className="ps-check">
                                      <input type="checkbox" checked={editAllTypes} onChange={e => setEditAllTypes(e.target.checked)} />
                                      <span>{t("All content types")}</span>
                                    </label>
                                    {!editAllTypes && (
                                      <div className="ps-gardens-types">
                                        {selectableTypes.map(type => (
                                          <label key={type.type_id} className="ps-check">
                                            <input type="checkbox" checked={editTypeIDs.includes(type.type_id)}
                                              onChange={e => setEditTypeIDs(prev => e.target.checked ? [...prev, type.type_id] : prev.filter(id => id !== type.type_id))} />
                                            <span>{type.label}</span>
                                          </label>
                                        ))}
                                      </div>
                                    )}
                                  </div>
                                )}
                              </FormTableRow>
                              <FormTableRow group label={t("Languages")}>
                                {() => (
                                  <div className="ps-inline-controls">
                                    <span>{g.languages.locales.map(tag => `${languageName(tag)} (${tag})`).join(", ")}</span>
                                    <a href={deskHref("settings/languages")}>{t("Manage in Settings › Languages")}</a>
                                  </div>
                                )}
                              </FormTableRow>
                              <FormTableRow group label={t("Theme")}>
                                {() => (
                                  <div className="ps-inline-controls">
                                    <span>
                                      {g.active_theme?.id ? <><code>{g.active_theme.id}</code>{g.active_theme.version ? ` ${g.active_theme.version}` : ""}</> : t("Default theme")}
                                      {g.active_theme?.inherited && <> · {t("Inherited")}</>}
                                    </span>
                                    <a href={deskHref("themes")}>{t("Manage in Appearance › Themes")}</a>
                                  </div>
                                )}
                              </FormTableRow>
                              {lookFields(editLayout, setEditLayout, editTokenSet, setEditTokenSet, editNavigation, setEditNavigation, editMenuKey, setEditMenuKey, editSavedMenus)}
                            </FormTable>
                            <FormActions>
                              <button type="button" className="rc-button rc-button-primary" disabled={busy || !editName.trim()} onClick={() => void saveEdit(g)}>{t("Save changes")}</button>
                              <button type="button" className="rc-button" disabled={busy} onClick={() => setEditingID(null)}>{t("Cancel")}</button>
                            </FormActions>
                          </div>
                        )}
                        {isCopying && (
                          <div className="ps-gardens-edit-form">
                            <p className="ps-muted"><strong>{t("Copy from {name}", {name: g.name})}</strong></p>
                            <FormTable>
                              <FormTableRow label={t("Name")}>
                                {control => <input {...control} type="text" value={copyName} onChange={e => handleCopyNameChange(e.target.value)} maxLength={120} />}
                              </FormTableRow>
                              <FormTableRow label={t("Key")}>
                                {control => <input {...control} type="text" value={copyKey} onChange={e => { setCopyKeyTouched(true); setCopyKey(e.target.value); }} maxLength={48} />}
                              </FormTableRow>
                              <FormTableRow label={t("Address")}>
                                {control => <input {...control} type="text" value={copyAddress} onChange={e => { setCopyAddressTouched(true); setCopyAddress(e.target.value); }} maxLength={48} />}
                              </FormTableRow>
                              <FormTableRow label={t("Parent garden")}>
                                {control => (
                                  <select {...control} value={copyParentID} onChange={e => handleCopyParentChange(e.target.value)}>
                                    <option value="">{t("None (top-level)")}</option>
                                    {parentCandidates.map(p => (
                                      <option key={p.garden_id} value={p.garden_id}>{p.name} ({p.full_address})</option>
                                    ))}
                                  </select>
                                )}
                              </FormTableRow>
                              <FormTableRow group label={t("Address style")}>
                                {() => styleOptions(copyFullAddr, copyNested, copySegsBefore, setCopySegsBefore, `copy-style-${g.garden_id}`)}
                              </FormTableRow>
                              <FormTableRow group label={t("Copy garden")} description={t("Unpublished copies start as drafts. Internal links, menus, page tree, taxonomies, and garden-only media are cloned into the new garden.")}>
                                {() => (
                                  <label className="ps-check">
                                    <input type="checkbox" checked={copyPublish} onChange={e => setCopyPublish(e.target.checked)} />
                                    <span>{t("Publish copied articles that were published in the source garden")}</span>
                                  </label>
                                )}
                              </FormTableRow>
                            </FormTable>
                            <FormActions>
                              <button type="button" className="rc-button rc-button-primary" disabled={busy || !copyName.trim() || !copyKey.trim() || !copyAddress.trim()} onClick={() => void submitCopy(g)}>{t("Copy garden")}</button>
                              <button type="button" className="rc-button" disabled={busy} onClick={() => setCopyingID(null)}>{t("Cancel")}</button>
                            </FormActions>
                          </div>
                        )}
                      </td>
                      <td>
                        <div><code>{ex.primary}</code></div>
                        <div className="ps-muted"><code>{ex.secondary}</code></div>
                      </td>
                      <td>{parent && !parent.main ? parent.name : "—"}</td>
                      <td>
                        {g.active_theme?.id ? (
                          <><code>{g.active_theme.id}</code>{g.active_theme.version ? <> <span className="ps-muted">{g.active_theme.version}</span></> : null}</>
                        ) : (
                          <span className="ps-muted">{t("Default theme")}</span>
                        )}
                        {g.active_theme?.inherited ? (
                          <> <span className="ps-badge is-pending">{t("Inherited")}</span></>
                        ) : (!g.main && g.active_theme?.id ? (
                          <> <span className="ps-badge">{t("Custom")}</span></>
                        ) : null)}
                      </td>
                      <td>{stateLabel(g)}</td>
                      <td>{g.article_count}</td>
                      <td className="ps-gardens-actions">
                        <button type="button" className="ps-link-button" disabled={busy} onClick={() => startEdit(g)}>{t("Edit")}</button>
                        {" · "}
                        <button type="button" className="ps-link-button" disabled={busy} onClick={() => startCopy(g)}>{t("Copy")}</button>
                        {!g.main && g.state !== "separate" && (
                          <>
                            {" · "}
                            <button type="button" className="ps-link-button" disabled={busy} onClick={() => void toggleState(g)}>
                              {g.state === "closed" ? t("Reopen") : t("Close")}
                            </button>
                            {" · "}
                            <button type="button" className="ps-link-button ps-danger" disabled={busy}
                              title={t("Empty the garden (including Trash) and delete any child gardens first.")}
                              onClick={() => void handleDelete(g)}>
                              {t("Delete")}
                            </button>
                          </>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            </div>
          </>
        )}
      </PostBox>

      <PostBox title={t("Add a garden")} labels={labels.postBox}>
        <form onSubmit={event => void handleCreate(event)}>
          <FormTable>
            <FormTableRow label={t("Name")}>
              {control => <input {...control} type="text" required maxLength={120} value={name} onChange={e => handleNameChange(e.target.value)} />}
            </FormTableRow>
            <FormTableRow label={t("Key")}>
              {control => <input {...control} type="text" required maxLength={48} value={key}
                onChange={e => { setKeyTouched(true); setKey(e.target.value); }} />}
            </FormTableRow>
            <FormTableRow label={t("Address")}>
              {control => <input {...control} type="text" required maxLength={48} value={address}
                onChange={e => { setAddressTouched(true); setAddress(e.target.value); }} />}
            </FormTableRow>
            <FormTableRow label={t("Parent garden")}>
              {control => (
                <select {...control} value={parentID} onChange={e => handleParentChange(e.target.value)}>
                  <option value="">{t("None (top-level)")}</option>
                  {parentCandidates.map(p => (
                    <option key={p.garden_id} value={p.garden_id}>{p.name} ({p.full_address})</option>
                  ))}
                </select>
              )}
            </FormTableRow>
            <FormTableRow group label={t("Address style")}>
              {() => styleOptions(previewFullAddr, isNested, segsBefore, setSegsBefore, "create-garden-style")}
            </FormTableRow>
            <FormTableRow label={t("Default language")}>
              {control => (
                <div className="ps-inline-controls">
                  <select {...control} className="form-select" value={customDefaultLocale ? "__custom__" : (languageOptions.includes(defaultLocale) ? defaultLocale : "__custom__")}
                    onChange={e => {
                      const val = e.target.value;
                      if (val === "__custom__") {
                        setCustomDefaultLocale(true);
                        if (languageOptions.includes(defaultLocale)) setDefaultLocale("");
                      } else {
                        setCustomDefaultLocale(false);
                        setDefaultLocale(val);
                        setExtraLocales(prev => prev.filter(tag => tag.toLowerCase() !== val.toLowerCase()));
                      }
                    }}>
                    {languageOptions.map(tag => (
                      <option key={tag} value={tag}>{languageName(tag)} ({tag})</option>
                    ))}
                    <option value="__custom__">{t("Other language tag…")}</option>
                  </select>
                  {(customDefaultLocale || !languageOptions.includes(defaultLocale)) && (
                    <input type="text" className="form-control" maxLength={35} placeholder="en, uk, de…"
                      value={defaultLocale} onChange={e => setDefaultLocale(e.target.value)} />
                  )}
                </div>
              )}
            </FormTableRow>
            <FormTableRow group label={t("Additional languages")} error={langProblem ? <span role="alert">{langProblem}</span> : undefined}>
              {() => (
                <div style={{display: "flex", flexDirection: "column", gap: "0.5rem"}}>
                  {extraLocales.length > 0 && (
                    <div className="ps-gardens-former">
                      {extraLocales.map(tag => (
                        <span key={tag} className="ps-gardens-former-chip">
                          <span>{languageName(tag)} (<code>{tag}</code>)</span>
                          <button type="button" className="ps-link-button"
                            onClick={() => setExtraLocales(prev => prev.filter(item => item !== tag))}>
                            {t("Remove")}
                          </button>
                        </span>
                      ))}
                    </div>
                  )}
                  <div className="ps-inline-controls">
                    <select className="form-select" aria-label={t("Additional languages")} value={extraPicker}
                      onChange={e => {
                        const val = e.target.value;
                        if (val === "__custom__") {
                          setExtraPicker("__custom__");
                        } else if (val) {
                          addExtraLanguage(val);
                        }
                      }}>
                      <option value="">{t("Add a language…")}</option>
                      {availableExtraLanguages.map(tag => (
                        <option key={tag} value={tag}>{languageName(tag)} ({tag})</option>
                      ))}
                      <option value="__custom__">{t("Other language tag…")}</option>
                    </select>
                    {extraPicker === "__custom__" && (
                      <>
                        <input type="text" className="form-control" maxLength={35} placeholder="uk, de, ja…"
                          value={customExtraTag}
                          onChange={e => { setCustomExtraTag(e.target.value); setLangProblem(""); }}
                          onKeyDown={e => { if (e.key === "Enter") { e.preventDefault(); addExtraLanguage(customExtraTag); } }} />
                        <button type="button" className="rc-button" disabled={!customExtraTag.trim()}
                          onClick={() => addExtraLanguage(customExtraTag)}>
                          {t("Add language")}
                        </button>
                      </>
                    )}
                  </div>
                </div>
              )}
            </FormTableRow>
            <FormTableRow group label={t("Content types")}>
              {() => (
                <div>
                  <label className="ps-check">
                    <input type="checkbox" checked={allTypes} onChange={e => setAllTypes(e.target.checked)} />
                    <span>{t("All content types")}</span>
                  </label>
                  {!allTypes && (
                    <div className="ps-gardens-types">
                      {selectableTypes.map(type => (
                        <label key={type.type_id} className="ps-check">
                          <input type="checkbox" checked={selectedTypeIDs.includes(type.type_id)}
                            onChange={e => setSelectedTypeIDs(prev => e.target.checked ? [...prev, type.type_id] : prev.filter(id => id !== type.type_id))} />
                          <span>{type.label}</span>
                        </label>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </FormTableRow>
            {lookFields(layout, setLayout, tokenSet, setTokenSet, navigation, setNavigation, menuKey, setMenuKey, savedMenus)}
          </FormTable>
          <FormActions>
            <button type="submit" className="rc-button rc-button-primary" disabled={busy || !name.trim() || !key.trim() || !address.trim()}>
              {t("Create garden")}
            </button>
          </FormActions>
        </form>
      </PostBox>
    </main>
  );
}
