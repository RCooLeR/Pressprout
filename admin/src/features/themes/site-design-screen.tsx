// Appearance → Site design (/admin/themes/design): edit the site's visual design with a live
// preview, save it as an immutable release for private previews, then review its activation.
// ?version=&digest= reopens a saved design; without them the active design (or the defaults) opens.
import {useEffect, useId, useMemo, useRef, useState} from "react";
import {NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {api, can, managedGardenFor} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref} from "../../desk/router";
import type {BlockName, Design, DesignReceipt, TemplateName} from "./site-design-model";
import {blockLabels, blockOrder, colorFields, contrastRatio, designChanged, templateNames, templates, withOrder} from "./site-design-model";
import type {PartLocale} from "./site-design-parts";
import {VisualPartsEditor, visualPartsPayload, visualPartsValid} from "./site-design-parts";
import {SiteDesignPreview} from "./site-design-preview";
import {visualThemeID, sameRelease} from "./themes-catalog";
import {themesMessages} from "./themes-messages";
import {ThemeLivePreview} from "./theme-live-preview";
import {ThemeReview} from "./theme-review";
import {customizePath} from "./themes-paths";
import {designPath, themesPath} from "./themes-screen";
import {ReorderList} from "./ui/reorder-list";
import {SegmentedButtons} from "./ui/segmented-buttons";
import {useThemeSelection} from "./use-theme-selection";

const designAPI = "/themes/design";
const previewWidths = {desktop: "", tablet: "48rem", phone: "24.375rem"} as const;
type PreviewWidth = keyof typeof previewWidths;

export function SiteDesignScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(themesMessages);
  const labels = useAdminPatternLabels();
  const {location, session, activeGarden, setBusy, setDirty} = context;
  const targetGarden = can(session, "themes") ? activeGarden : managedGardenFor(session, activeGarden, "themes");
  const subGarden = targetGarden && !targetGarden.main ? targetGarden : undefined;
  const targetGardenKey = subGarden?.key;
  const previewHeading = useId();
  const designID = visualThemeID(session.site_id);
  const version = location.query.get("version") ?? "";
  const digest = location.query.get("digest") ?? "";
  const editing = useMemo(() => version && digest && designID ? {id: designID, version, digest} : undefined, [designID, version, digest]);
  const [receipt, setReceipt] = useState<DesignReceipt>();
  const [draft, setDraft] = useState<Design>();
  const [attempt, setAttempt] = useState(0);
  const [problem, setProblem] = useState<"load" | "save">();
  const [saving, setSaving] = useState(false);
  const [selectionBusy, setSelectionBusy] = useState(false);
  const [example, setExample] = useState<"article" | "archive">("article");
  const [width, setWidth] = useState<PreviewWidth>("desktop");
  const [partLocale, setPartLocale] = useState<PartLocale>("en");
  const mutation = useRef<AbortController>(null);
  const state = useThemeSelection(setSelectionBusy, targetGardenKey);
  const dirty = !!draft && !!receipt && designChanged(draft, receipt.design);

  useEffect(() => {
    const controller = new AbortController();
    setReceipt(undefined);
    setDraft(undefined);
    setProblem(undefined);
    const params = new URLSearchParams(editing ?? {});
    if (!editing && targetGardenKey) params.set("garden", targetGardenKey);
    const query = params.size ? "?" + params : "";
    api<DesignReceipt>(designAPI + query, "GET", undefined, undefined, controller.signal).then(value => {
      if (controller.signal.aborted) return;
      setReceipt(value);
      setDraft(value.design);
    }, () => { if (!controller.signal.aborted) setProblem("load"); });
    return () => controller.abort();
  }, [attempt, editing, targetGardenKey]);
  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => { setDirty(dirty); }, [dirty, setDirty]);
  useEffect(() => () => setDirty(false), [setDirty]);
  useEffect(() => { setBusy(saving || selectionBusy); }, [saving, selectionBusy, setBusy]);

  function update<K extends keyof Design>(key: K, value: Design[K]) {
    setDraft(previous => previous && {...previous, [key]: value});
  }
  function setOrder(template: TemplateName, blocks: BlockName[]) {
    if (template !== "header") setExample(template);
    setDraft(previous => previous && withOrder(previous, template, blocks));
  }
  async function save(publishNow: boolean) {
    if (!draft || !visualPartsValid(draft.parts) || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    state.cancel();
    setSaving(true);
    setProblem(undefined);
    try {
      const saved = await api<DesignReceipt>(designAPI, "POST", {design: {...draft, parts: visualPartsPayload(draft.parts)}}, undefined, controller.signal);
      if (controller.signal.aborted) return;
      setReceipt(saved);
      setDraft(saved.design);
      if (publishNow && saved.release) {
        mutation.current = null;
        setSaving(false);
        await state.activateNow(saved.release);
        return;
      }
    } catch {
      if (!controller.signal.aborted) setProblem("save");
    } finally {
      mutation.current = null;
      if (!controller.signal.aborted) setSaving(false);
    }
  }

  const release = receipt?.release;
  const live = sameRelease(release, state.selection?.active);
  const disabled = saving || state.busy;
  const textContrast = draft ? contrastRatio(draft.text, draft.surface) : 0;
  const accentContrast = draft ? contrastRatio(draft.accent, draft.surface) : 0;
  const orderLabels = {
    moveUp: (block: string) => t("Move {block} up", {block}),
    moveDown: (block: string) => t("Move {block} down", {block}),
    moved: (block: string, position: number) => t("{block} moved to position {position}.", {block, position}),
  };

  return <main className="ps-main ps-themes ps-site-design" id="main" aria-busy={!draft && !problem}>
    <ScreenHeader title={t("Site design")} actions={<>
      {dirty && <span className="ps-theme-chip is-draft">{t("Unsaved changes")}</span>}
      {release && <span className="ps-theme-muted">{t("Based on saved version {version}", {version: release.version})}</span>}
      <a className="rc-button" href={deskHref(themesPath)}>{t("All themes")}</a>
    </>}/>
    <NavTabs label={t("Theme screens")} items={[
      {key: "customize", label: t("Customize"), href: deskHref(customizePath), current: false},
      {key: "design", label: t("Site design"), href: deskHref(designPath), current: true},
    ]}/>
    <p className="ps-theme-intro">{t("Design the site's own theme: colours, width, typeface, header and the order of blocks. Saving creates a release you can preview with real articles before it goes live.")}</p>
    {subGarden && <Notice tone="info" inline><p>{t("Managing theme for garden {garden} ({address}).", {garden: subGarden.name, address: subGarden.full_address})}</p></Notice>}
    {state.notice && <Notice tone={state.notice.startsWith("The theme selection changed") ? "warning" : "success"}
      onDismiss={state.dismissNotice} dismissLabel={labels.dismiss}><p>{t(state.notice)}</p></Notice>}
    {state.writeProblem && <Notice tone="error"><p>{t("Could not update the theme selection.")} <span lang="en">{state.writeProblem}</span></p></Notice>}
    {problem && <Notice tone="error">
      <p>{t(problem === "load" ? "Could not load the visual design." : "Could not save the visual design.")}</p>
      {problem === "load" && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry loading")}</button>}
    </Notice>}
    {!draft && !problem && <p role="status" className="ps-theme-loading">{t("Loading the visual design…")}</p>}
    {draft && <div className="ps-site-design-layout">
      <form className="ps-site-design-panel" aria-label={t("Design settings")} onSubmit={event => { event.preventDefault(); void save(true); }}>
        <div className="ps-site-design-actions">
          <button type="submit" className="rc-button rc-button-primary" disabled={disabled || (!!release && !dirty) || !visualPartsValid(draft.parts)}>
            {t("Save & publish")}</button>
          <button type="button" className="rc-button" disabled={disabled || (!!release && !dirty) || !visualPartsValid(draft.parts)}
            onClick={() => void save(false)}>{t("Save draft for preview")}</button>
          <button type="button" className="rc-button" disabled={disabled || !dirty} onClick={() => receipt && setDraft(receipt.design)}>
            {t("Discard changes")}</button>
          {saving && <p role="status">{t("Saving the design…")}</p>}
        </div>
        <fieldset disabled={disabled} className="ps-site-design-sections">
          <details className="ps-site-design-section" open>
            <summary>{t("Colors")}</summary>
            <div className="ps-site-design-fields">
              {colorFields.map(([key, label]) => <div key={key} className="ps-site-design-color">
                <input id={`${previewHeading}-${key}`} type="color" value={draft[key]} onChange={event => update(key, event.target.value)}/>
                <label htmlFor={`${previewHeading}-${key}`}>{t(label)}</label>
                <code>{draft[key]}</code>
              </div>)}
              <p className={textContrast < 4.5 ? "ps-site-design-problem" : "ps-theme-muted"}>
                {t("Text on surface: contrast {ratio}:1", {ratio: textContrast.toFixed(1)})}
                {textContrast < 4.5 && <> {t("Body text needs at least 4.5:1.")}</>}</p>
              <p className={accentContrast < 4.5 ? "ps-site-design-problem" : "ps-theme-muted"}>
                {t("Accent on surface: contrast {ratio}:1", {ratio: accentContrast.toFixed(1)})}
                {accentContrast < 4.5 && <> {t("Links in the accent color need at least 4.5:1.")}</>}</p>
            </div>
          </details>
          <details className="ps-site-design-section" open>
            <summary>{t("Layout and type")}</summary>
            <div className="ps-site-design-fields">
              <div className="ps-site-design-field"><span>{t("Content width")}</span>
                <SegmentedButtons label={t("Content width")} value={draft.width} onChange={value => update("width", value)}
                  options={[{value: "reading", label: t("Reading")}, {value: "wide", label: t("Wide")}]}/></div>
              <div className="ps-site-design-field"><span>{t("Typeface")}</span>
                <SegmentedButtons label={t("Typeface")} value={draft.font} onChange={value => update("font", value)}
                  options={[{value: "sans", label: t("Sans serif")}, {value: "serif", label: t("Serif")}]}/></div>
              <label className="ps-site-design-field">{t("Site header")}
                <select aria-label={t("Site header")} value={draft.header} onChange={event => update("header", event.target.value as Design["header"])}>
                  <option value="title-tagline">{t("Title and tagline")}</option>
                  <option value="title">{t("Title only")}</option>
                  <option value="hidden">{t("Hidden")}</option>
                </select>
              </label>
            </div>
          </details>
          <details className="ps-site-design-section" open>
            <summary>{t("Templates")}</summary>
            <div className="ps-site-design-fields">
              {templateNames.map(template => <details key={template} className="ps-site-design-order">
                <summary>{t(templates[template].label)}</summary>
                <ReorderList labels={orderLabels} onChange={blocks => setOrder(template, blocks)}
                  items={blockOrder(draft, template).map(block => ({key: block, label: t(blockLabels[block])}))}/>
              </details>)}
            </div>
          </details>
          <VisualPartsEditor parts={draft.parts} locale={partLocale} setLocale={setPartLocale} change={parts => update("parts", parts)}
            languages={subGarden?.languages.locales ?? session.site_languages?.locales} gardenKey={targetGardenKey}/>
        </fieldset>
      </form>
      <section className="ps-site-design-stage" aria-labelledby={previewHeading}>
        <div className="ps-site-design-toolbar">
          <h2 id={previewHeading}>{t("Live preview")}</h2>
          <SegmentedButtons label={t("Example template")} value={example} onChange={setExample}
            options={[{value: "article", label: t("Article")}, {value: "archive", label: t("Archive")}]}/>
          <SegmentedButtons label={t("Preview width")} value={width} onChange={setWidth}
            options={[{value: "desktop", label: t("Desktop")}, {value: "tablet", label: t("Tablet")}, {value: "phone", label: t("Phone")}]}/>
        </div>
        <div className="ps-site-design-frame" data-preview-width={width}>
          <div className="ps-site-design-viewport" style={previewWidths[width] ? {maxWidth: previewWidths[width]} : undefined}>
            <SiteDesignPreview draft={draft} example={example} partLocale={partLocale}/>
          </div>
        </div>
        {release && <section className="ps-site-design-saved" aria-labelledby="ps-site-design-saved">
          <h3 id="ps-site-design-saved">{t("Saved design version")}</h3>
          <code>{release.version}</code>
          <span className={live ? "ps-theme-chip" : "ps-theme-chip is-quiet"}>{t(live ? "Active" : "Not active")}</span>
          <p className="ps-theme-muted">{t(dirty ? "Save or discard changes before activating a release." : "Preview the saved release with a real article, then review its activation.")}</p>
          <div className="ps-site-design-saved-actions">
            <button type="button" className="rc-button" disabled={disabled || dirty || live || !state.selection}
              onClick={() => state.review({action: "activate", release})}>{t("Review activation of saved design")}</button>
          </div>
          {session.can_preview && <ThemeLivePreview key={release.digest} release={release}/>}
        </section>}
        {state.approval && <ThemeReview approval={state.approval} gardenName={subGarden?.name} name={t("Site design")} busy={state.busy}
          disableApply={dirty} onApply={() => void state.apply()} onCancel={state.cancel}/>}
      </section>
    </div>}
  </main>;
}
