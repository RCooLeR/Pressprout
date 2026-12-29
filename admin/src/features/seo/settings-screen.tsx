import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, can, errorText} from "../../api";
import type {ContentType, MediaVersion, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import {operationsMessages} from "../settings/operations-messages";
import {useVersionedForm} from "../settings/ui/use-versioned-form";
import {draftIssues, emptyTypeDraft, fingerprint, hasIssues, isVersionConflict, loadImageSummaries, problemType, siteSEORequest, toDraft, toSettings} from "./seo-api";
import type {DraftIssues, SEODraft, SiteSEOReceipt, TypeDraft, VerificationService} from "./seo-api";
import {seoMessages} from "./seo-messages";
import {GeneralTab, RobotsTab, SchemaTab, SocialTab, TitlesTab, WebmasterTab} from "./settings-tabs";
import type {TextKey} from "./settings-tabs";

export const seoTabs = ["general", "titles", "social", "schema", "webmaster", "robots"] as const;
export type SEOTab = typeof seoTabs[number];
export const seoTab = (value: string | null): SEOTab => seoTabs.find(tab => tab === value) ?? "general";

const tabLabels = {general: "General", titles: "Titles & Meta", social: "Social", schema: "Schema", webmaster: "Webmaster tools",
  robots: "robots.txt"} as const;
// The tab each member is edited on, to point at a problem on another tab.
const issueTabs: Record<Exclude<keyof DraftIssues, "types">, SEOTab> = {
  title_pattern: "general", title_separator: "general", verification: "webmaster", robots_txt: "robots",
  description: "general", social_title: "social", social_description: "social", social_image: "social",
  x_username: "social", organization: "schema", organization_url: "schema", organization_logo: "schema", same_as: "schema",
};

// Links to another tab of this form (its tabs and the SEO menu entries) keep the unsaved edits on
// screen, so they skip the desk's leave guard: handle them before the desk's own link handler.
function useTabLinks() {
  useEffect(() => {
    const path = deskHref("seo/settings");
    const onClick = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const anchor = event.target instanceof Element ? event.target.closest("a[href]") : null;
      if (!(anchor instanceof HTMLAnchorElement) || (anchor.target && anchor.target !== "_self") || anchor.hasAttribute("download")) return;
      const url = new URL(anchor.href, window.location.href);
      if (url.origin !== window.location.origin || url.pathname !== path) return;
      event.preventDefault();
      navigate(url.pathname + url.search, {force: true});
    };
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, []);
}

// SEO settings in the Rank Math layout: one versioned form (GET/PUT /api/v1/site/seo) shown on four
// tabs, each a menu entry of the SEO section. Switching tabs keeps unsaved edits; Save changes
// saves every tab together. Operators only; the server checks the grant again.
export function SEOSettings({session, types, tab, onDirty, onBusy}: {
  session: Session; types: ContentType[]; tab: SEOTab; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(seoMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const form = useVersionedForm<SiteSEOReceipt, SEODraft>({request: siteSEORequest, toDraft, fingerprint, onDirty, onBusy, isConflict: isVersionConflict});
  const {draft, saved, latest, outcome} = form;
  const [summaries, setSummaries] = useState(new Map<string, MediaVersion>());
  useTabLinks();

  // Names and rendition state of the saved images, for operators (who see every version).
  useEffect(() => {
    if (!saved) return;
    const ids = [saved.settings.social_image, saved.settings.organization_logo].filter((id): id is string => Boolean(id) && !summaries.has(id ?? ""));
    if (!ids.length) return;
    const controller = new AbortController();
    loadImageSummaries([...new Set(ids)], controller.signal).then(found => {
      if (!controller.signal.aborted) setSummaries(previous => new Map([...previous, ...found]));
    }, () => undefined);
    return () => controller.abort();
  }, [saved]);

  const issues: DraftIssues = draft ? draftIssues(draft) : {types: {}};
  if (draft && saved) {
    // A newly chosen image needs a public rendition; the server refuses it otherwise.
    for (const key of ["social_image", "organization_logo"] as const) {
      const id = draft[key];
      const fresh = id && id !== saved.settings.social_image && id !== saved.settings.organization_logo;
      if (fresh && summaries.get(id)?.featured_rendition === false && !issues[key]) {
        issues[key] = "Turn on the public rendition of this image in the media library, or choose another.";
      }
    }
  }
  const invalid = hasIssues(issues);
  const elsewhere = [...new Set([
    ...Object.keys(issues).filter((key): key is Exclude<keyof DraftIssues, "types"> => key !== "types").map(key => issueTabs[key]),
    ...(Object.keys(issues.types).length ? ["titles" as const] : []),
  ])].filter(other => other !== tab);
  const update = (key: TextKey, value: string) => form.setDraft(previous => previous && {...previous, [key]: value});
  const setType = (key: string, change: Partial<TypeDraft>) => form.setDraft(previous => previous && {
    ...previous, types: {...previous.types, [key]: {...(previous.types[key] ?? emptyTypeDraft()), ...change}},
  });
  const setVerification = (service: VerificationService, value: string) => form.setDraft(previous => previous && {
    ...previous, verification: {...previous.verification, [service]: value},
  });
  const chooseImage = (key: "social_image" | "organization_logo", id: string, version?: MediaVersion) => {
    if (version) setSummaries(previous => new Map(previous).set(version.version_id, version));
    update(key, id);
  };
  const saveError = outcome && !outcome.saved ? outcome.error : undefined;
  const tabProps = draft ? {draft, issues, pending: form.pending, update} : undefined;
  const imageProps = {session, summaries, chooseImage};

  return <main id="main" className="ps-main ps-settings-screen ps-seo-screen" lang={locale}>
    <ScreenHeader title={t("SEO settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={form.clearOutcome}>{t("SEO settings saved. Public pages use them at once.")}</Notice>}
      {saveError !== undefined && <Notice tone="error">{problemType(saveError) === "seo-image-unavailable" ?
        t("A chosen image has no public rendition. Turn it on in the media library, or choose another image.") :
        <>{t("Could not save these settings.")} <span lang="en">{errorText(saveError)}</span></>}</Notice>}
      {form.loadFailed && <Notice tone="error">
        <p>{t("Could not load these settings.")}</p>
        <button type="button" className="rc-button" onClick={form.retry}>{t("Retry")}</button>
      </Notice>}
      {form.conflict && <Notice tone="warning">
        <p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        {!latest && <button type="button" className="rc-button" disabled={form.pending} onClick={() => void form.review()}>{t("Review saved settings")}</button>}
      </Notice>}
    </ScreenHeader>
    <NavTabs label={t("SEO settings sections")} items={(Object.keys(tabLabels) as SEOTab[]).map(key => ({
      key, label: t(tabLabels[key]), href: deskHref("seo/settings", key === "general" ? undefined : {tab: key}), current: key === tab,
    }))}/>
    {!draft && !form.loadFailed && <p role="status">{t("Loading settings…")}</p>}
    {draft && tabProps && <form className="ps-seo-settings" onSubmit={event => {
      event.preventDefault();
      if (form.dirty && !invalid) void form.save(current => toSettings(current));
    }}>
      {tab === "general" && <GeneralTab {...tabProps}/>}
      {tab === "titles" && <TitlesTab {...tabProps} types={types} setType={setType}/>}
      {tab === "social" && <SocialTab {...tabProps} {...imageProps}/>}
      {tab === "schema" && <SchemaTab {...tabProps} {...imageProps}/>}
      {tab === "webmaster" && <WebmasterTab {...tabProps} setVerification={setVerification}/>}
      {tab === "robots" && <RobotsTab {...tabProps} publicOrigin={session.public_origin}/>}
      {form.dirty && elsewhere.length > 0 && <p className="ps-seo-issue" role="status">
        {t("Fix the marked fields on: {tabs}", {tabs: elsewhere.map(other => t(tabLabels[other])).join(", ")})}</p>}
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={form.pending || !form.dirty || invalid || form.conflict}>{t("Save changes")}</button>
        <span className="ps-settings-note">{t("Saves every tab of the SEO settings together.")}</span>
      </FormActions>
    </form>}
    {form.conflict && latest && <PostBox title={t("Latest saved settings")} className="ps-settings-latest">
      <p>{t("Saved version {version}. Keep your edits on top of it, or use the saved settings.", {version: String(latest.version)})}</p>
      <div className="ps-actions">
        <button type="button" className="rc-button" onClick={() => form.keepMine()}>{t("Keep my changes")}</button>
        <button type="button" className="rc-button" onClick={form.takeLatest}>{t("Use saved settings")}</button>
      </div>
    </PostBox>}
    {tab === "general" && can(session, "settings") && <GoogleNewsSitemapBox/>}
  </main>;
}

interface NewsOpsSettings {
  trusted_proxies: string;
  client_ip_header: string;
  news_publication_name: string;
  search_fallback_locale: string;
  content_fallback_locale: string;
  trace_every: number;
  trace_retention_minutes: number;
  backup_allow_download: boolean;
  maintenance_mode?: boolean;
  maintenance_message?: string;
  public_content_security_policy?: string;
  version: number;
}

function GoogleNewsSitemapBox() {
  const to = useMessages(operationsMessages);
  const t = useMessages(seoMessages);
  const [saved, setSaved] = useState<NewsOpsSettings>();
  const [pubName, setPubName] = useState("");
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<{tone: "success" | "error"; text: string}>();

  useEffect(() => {
    const controller = new AbortController();
    api<{settings: NewsOpsSettings}>("/settings/operations", "GET", undefined, undefined, controller.signal).then(resp => {
      if (!controller.signal.aborted && resp?.settings) {
        setSaved(resp.settings);
        setPubName(resp.settings.news_publication_name ?? "");
      }
    }).catch(() => undefined);
    return () => controller.abort();
  }, []);

  if (!saved) return null;
  const dirty = pubName !== (saved.news_publication_name ?? "");
  const saveNews = async () => {
    if (!dirty || busy) return;
    setBusy(true);
    setStatus(undefined);
    try {
      const resp = await api<{settings: NewsOpsSettings}>("/settings/operations", "PUT", {
        expected_version: saved.version,
        trusted_proxies: saved.trusted_proxies,
        client_ip_header: saved.client_ip_header,
        news_publication_name: pubName,
        search_fallback_locale: saved.search_fallback_locale,
        content_fallback_locale: saved.content_fallback_locale,
        trace_every: saved.trace_every,
        trace_retention_minutes: saved.trace_retention_minutes,
        backup_allow_download: saved.backup_allow_download,
        maintenance_mode: Boolean(saved.maintenance_mode),
        maintenance_message: saved.maintenance_message ?? "",
        public_content_security_policy: saved.public_content_security_policy ?? "",
      });
      setSaved(resp.settings);
      setPubName(resp.settings.news_publication_name ?? "");
      setStatus({tone: "success", text: to("Operational settings saved and applied live.")});
    } catch (err) {
      setStatus({tone: "error", text: errorText(err)});
    } finally {
      setBusy(false);
    }
  };

  return <PostBox title={to("Google News publication name")} className="ps-seo-news-box">
    {status && <Notice tone={status.tone} inline><p>{status.text}</p></Notice>}
    <FormTable>
      <FormTableRow label={to("Google News publication name")} description={to("When set, serves the Google News sitemap for core Posts under this exact publication name. Leave empty to keep it off.")}>
        {control => <input {...control} type="text" maxLength={120} className="form-control" style={{maxWidth: "24rem"}}
          placeholder="Example Daily" value={pubName} disabled={busy}
          onChange={event => setPubName(event.target.value)}/>}
      </FormTableRow>
    </FormTable>
    <FormActions>
      <button type="button" className="rc-button" disabled={busy || !dirty} onClick={() => void saveNews()}>{t("Save changes")}</button>
    </FormActions>
  </PostBox>;
}
