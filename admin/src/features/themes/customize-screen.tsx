// Appearance → Customize (/admin/themes/customize): the design tokens of the active theme. Saving
// writes a generated child release with only the changed values and the token stylesheet, which
// is previewed and activated like any release. ?id=&version=&digest= opens another installed
// release or a saved customization.
import {useEffect, useMemo, useRef, useState} from "react";
import {NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {can, errorText, managedGardenFor} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import type {DeskScreenContext} from "../../desk/registry";
import {deskHref} from "../../desk/router";
import {customizePath} from "./themes-paths";
import {designPath, themesPath} from "./themes-screen";
import type {TokenValues} from "./customize-model";
import {changedValues, contrast, invalidTokens, sameValues, sampleRoles, tokenGroups, tokenValues} from "./customize-model";
import {TokenField} from "./customize-fields";
import {CustomizePreview} from "./customize-preview";
import type {ThemeDetails, ThemeRelease} from "./themes-api";
import {loadDetails, saveCustomization} from "./themes-api";
import {isVisualTheme, sameRelease} from "./themes-catalog";
import {themesMessages} from "./themes-messages";
import {ThemeLivePreview} from "./theme-live-preview";
import {ThemeReview} from "./theme-review";
import {useThemeSelection} from "./use-theme-selection";

/** What the screen edits: the base theme's tokens and the values it opened with. */
interface Subject {base: ThemeDetails; opened: TokenValues; saved?: ThemeRelease}

type LoadState = {state: "loading"} | {state: "ready"; subject: Subject} | {state: "none"} | {state: "generated"} |
  {state: "untokened"; base: ThemeDetails} | {state: "problem"; detail: string};

/** target: the release to customize, null for the default theme, undefined while the selection loads. */
function useSubject(target: ThemeRelease | null | undefined, attempt: number) {
  const [load, setLoad] = useState<LoadState>({state: "loading"});
  useEffect(() => {
    if (target === undefined) return;
    const controller = new AbortController();
    setLoad({state: "loading"});
    (async () => {
      if (!target) return setLoad({state: "none"});
      if (isVisualTheme(target.id)) return setLoad({state: "generated"});
      const details = await loadDetails(target, controller.signal);
      // A saved customization opens with its own values over its base theme.
      const base = details.customized && details.parents[0] ? await loadDetails(details.parents[0], controller.signal) : details;
      if (!base.tokens.length) return setLoad({state: "untokened", base});
      setLoad({state: "ready", subject: {base, opened: tokenValues(details.tokens), saved: details.customized ? details : undefined}});
    })().catch(error => { if (!controller.signal.aborted) setLoad({state: "problem", detail: errorText(error)}); });
    return () => controller.abort();
  }, [target === undefined, target?.id, target?.version, target?.digest, attempt]);
  return [load, setLoad] as const;
}

export function CustomizeScreen({context}: {context: DeskScreenContext}) {
  const t = useMessages(themesMessages);
  const labels = useAdminPatternLabels();
  const {location, session, activeGarden, setBusy, setDirty} = context;
  const targetGarden = can(session, "themes") ? activeGarden : managedGardenFor(session, activeGarden, "themes");
  const subGarden = targetGarden && !targetGarden.main ? targetGarden : undefined;
  const targetGardenKey = subGarden?.key;
  const query = location.query;
  const requested = useMemo<ThemeRelease | undefined>(() => {
    const id = query.get("id") ?? "", version = query.get("version") ?? "", digest = query.get("digest") ?? "";
    return id && version && digest ? {id, version, digest} : undefined;
  }, [query.get("id"), query.get("version"), query.get("digest")]);
  const [attempt, setAttempt] = useState(0);
  const [selectionBusy, setSelectionBusy] = useState(false);
  const state = useThemeSelection(setSelectionBusy, targetGardenKey);
  const target = requested ?? (state.selection ? state.selection.active ?? null : undefined);
  const [load, setLoad] = useSubject(target, attempt);
  const [values, setValues] = useState<TokenValues>({});
  const [saving, setSaving] = useState(false);
  const [saveProblem, setSaveProblem] = useState("");
  const mutation = useRef<AbortController>(null);
  const subject = load.state === "ready" ? load.subject : undefined;

  useEffect(() => { if (subject) setValues(subject.opened); }, [subject]);
  useEffect(() => () => mutation.current?.abort(), []);
  const dirty = !!subject && !sameValues(values, subject.opened);
  useEffect(() => { setDirty(dirty); }, [dirty, setDirty]);
  useEffect(() => () => setDirty(false), [setDirty]);
  useEffect(() => { setBusy(saving || selectionBusy); }, [saving, selectionBusy, setBusy]);

  const tokens = subject?.base.tokens ?? [];
  const roles = useMemo(() => sampleRoles(tokens), [tokens]);
  const invalid = invalidTokens(tokens, values);
  const changes = subject ? changedValues(subject.base.tokens, values) : {};
  const baseName = subject ? subject.base.name ?? subject.base.id : "";

  async function save(publishNow: boolean) {
    if (!subject || invalid.length || !Object.keys(changes).length || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    state.cancel();
    setSaving(true);
    setSaveProblem("");
    try {
      const {release} = await saveCustomization(subject.base, changes, controller.signal);
      if (controller.signal.aborted) return;
      setLoad({state: "ready", subject: {...subject, opened: {...tokenValues(subject.base.tokens), ...changes}, saved: release}});
      if (publishNow) {
        mutation.current = null;
        setSaving(false);
        await state.activateNow(release);
        return;
      }
    } catch (error) {
      if (!controller.signal.aborted) setSaveProblem(errorText(error));
    } finally {
      mutation.current = null;
      if (!controller.signal.aborted) setSaving(false);
    }
  }

  const saved = subject?.saved;
  const live = sameRelease(saved, state.selection?.active);
  const disabled = saving || state.busy;
  const surface = roles.surface && values[roles.surface], text = roles.text && values[roles.text];
  const ratio = surface && text && /^#[0-9a-f]{6}$/i.test(surface) && /^#[0-9a-f]{6}$/i.test(text) ? contrast(surface.toLowerCase(), text.toLowerCase()) : 0;

  return <main className="ps-main ps-themes ps-customize" id="main" aria-busy={load.state === "loading"}>
    <ScreenHeader title={t("Customize")} actions={<>
      {dirty && <span className="ps-theme-chip is-draft">{t("Unsaved changes")}</span>}
      {subject && <span className="ps-theme-muted">{t("Theme: {name} {version}", {name: baseName, version: subject.base.version})}</span>}
      <a className="rc-button" href={deskHref(themesPath)}>{t("All themes")}</a>
    </>}/>
    <NavTabs label={t("Theme screens")} items={[
      {key: "customize", label: t("Customize"), href: deskHref(customizePath), current: true},
      {key: "design", label: t("Site design"), href: deskHref(designPath), current: false},
    ]}/>
    <p className="ps-theme-intro">{t("Change the colours, sizes and fonts the active theme declares as design tokens. Saving creates a release of your values on top of the theme, ready to preview with real articles before it goes live.")}</p>
    {subGarden && <Notice tone="info" inline><p>{t("Managing theme for garden {garden} ({address}).", {garden: subGarden.name, address: subGarden.full_address})}</p></Notice>}
    {state.notice && <Notice tone={state.notice.startsWith("The theme selection changed") ? "warning" : "success"}
      onDismiss={state.dismissNotice} dismissLabel={labels.dismiss}><p>{t(state.notice)}</p></Notice>}
    {state.writeProblem && <Notice tone="error"><p>{t("Could not update the theme selection.")} <span lang="en">{state.writeProblem}</span></p></Notice>}
    {saveProblem && <Notice tone="error"><p>{t("Could not save the customization.")} <span lang="en">{saveProblem}</span></p></Notice>}
    {state.readProblem && !requested && <Notice tone="error"><p>{t("Could not load the theme selection.")} <span lang="en">{state.readProblem}</span></p>
      <button type="button" className="rc-button" onClick={state.refresh}>{t("Retry")}</button></Notice>}
    {load.state === "loading" && !state.readProblem && <p role="status" className="ps-theme-loading">{t("Loading the theme's design tokens…")}</p>}
    {load.state === "problem" && <Notice tone="error"><p>{t("Could not load the theme's design tokens.")} <span lang="en">{load.detail}</span></p>
      <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry loading")}</button></Notice>}
    {load.state === "none" && <Notice tone="info"><p>{t("The site uses the default theme, which has no design tokens. Activate an installed theme that declares tokens, or design the site's own theme.")}</p>
      <p><a href={deskHref(designPath)}>{t("Open Site design")}</a></p></Notice>}
    {load.state === "generated" && <Notice tone="info"><p>{t("The active theme is the site's own design. Change it under Site design.")}</p>
      <p><a href={deskHref(designPath)}>{t("Open Site design")}</a></p></Notice>}
    {load.state === "untokened" && <Notice tone="info"><p>{t("{name} declares no design tokens, so it has nothing to customize. Its author can add tokens to theme.json.", {name: load.base.name ?? load.base.id})}</p></Notice>}
    {subject && <div className="ps-site-design-layout">
      <form className="ps-site-design-panel" aria-label={t("Design tokens")} onSubmit={event => { event.preventDefault(); void save(true); }}>
        <div className="ps-site-design-actions">
          <button type="submit" className="rc-button rc-button-primary" disabled={disabled || !dirty || !!invalid.length || !Object.keys(changes).length}>
            {t("Save & publish")}</button>
          <button type="button" className="rc-button" disabled={disabled || !dirty || !!invalid.length || !Object.keys(changes).length}
            onClick={() => void save(false)}>{t("Save draft for preview")}</button>
          <button type="button" className="rc-button" disabled={disabled || !dirty} onClick={() => setValues(subject.opened)}>{t("Discard changes")}</button>
          <button type="button" className="rc-button" disabled={disabled || !Object.keys(changes).length}
            onClick={() => setValues(tokenValues(subject.base.tokens))}>{t("Use the theme's values")}</button>
          {saving && <p role="status">{t("Saving the customization…")}</p>}
          {!Object.keys(changes).length && <p className="ps-theme-muted">{t("Every value matches the theme. Change one to save a customization.")}</p>}
        </div>
        <fieldset disabled={disabled} className="ps-site-design-sections">
          {tokenGroups.map(group => {
            const members = tokens.filter(token => token.type === group.type);
            return members.length > 0 && <details key={group.type} className="ps-site-design-section" open>
              <summary>{t(group.label)}</summary>
              <div className="ps-site-design-fields">
                {members.map(token => <TokenField key={token.key} token={token} initial={token.value} value={values[token.key] ?? token.value}
                  onChange={value => setValues(previous => ({...previous, [token.key]: value}))}/>)}
                {group.type === "color" && ratio > 0 && <p className={ratio < 4.5 ? "ps-site-design-problem" : "ps-theme-muted"}>
                  {t("Text on background: contrast {ratio}:1", {ratio: ratio.toFixed(1)})}
                  {ratio < 4.5 && <> {t("Body text needs at least 4.5:1.")}</>}</p>}
              </div>
            </details>;
          })}
        </fieldset>
      </form>
      <section className="ps-site-design-stage" aria-labelledby="ps-customize-preview">
        <div className="ps-site-design-toolbar"><h2 id="ps-customize-preview">{t("Live preview")}</h2></div>
        <div className="ps-site-design-frame"><CustomizePreview tokens={tokens} values={values} roles={roles}/></div>
        <p className="ps-theme-muted">{t("The sample shows the values the theme most likely uses for its page, text, links and fonts. Preview a saved customization with a real article to see every template.")}</p>
        {saved && <section className="ps-site-design-saved" aria-labelledby="ps-customize-saved">
          <h3 id="ps-customize-saved">{t("Saved customization")}</h3>
          <code>{saved.version}</code>
          <span className={live ? "ps-theme-chip" : "ps-theme-chip is-quiet"}>{t(live ? "Active" : "Not active")}</span>
          <p className="ps-theme-muted">{t(dirty ? "Save or discard changes before activating a release." : "Preview the saved release with a real article, then review its activation.")}</p>
          <div className="ps-site-design-saved-actions">
            <button type="button" className="rc-button" disabled={disabled || dirty || live || !state.selection}
              onClick={() => state.review({action: "activate", release: saved})}>{t("Review activation of the customization")}</button>
          </div>
          {session.can_preview && <ThemeLivePreview key={saved.digest} release={saved}/>}
        </section>}
        {state.approval && <ThemeReview approval={state.approval} gardenName={subGarden?.name} name={t("Customized {name}", {name: baseName})} busy={state.busy}
          disableApply={dirty} onApply={() => void state.apply()} onCancel={state.cancel}/>}
      </section>
    </div>}
  </main>;
}

