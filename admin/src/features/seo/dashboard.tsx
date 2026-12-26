import {crawlerReadinessMessages} from "./crawler-readiness-messages";
import {useEffect, useState} from "react";
import {Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {errorText, can, canSiteWide} from "../../api";
import type {JSONInteger, MediaVersion, Session} from "../../api";
import {DeskIcon} from "../../desk-icons";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {loadImageSummaries, loadOverview, siteSEORequest} from "./seo-api";
import type {SEOOverview, SiteSEO} from "./seo-api";
import {seoMessages} from "./seo-messages";
import {SEOQuickStartWizard} from "./seo-wizard";
import {StatTiles} from "./ui/stat-tiles";
import {StatusList} from "./ui/status-list";
import type {StatusItem} from "./ui/status-list";

interface DashboardData {overview: SEOOverview; settings?: SiteSEO; version?: JSONInteger; images: Map<string, MediaVersion>}

const settingsHref = (tab?: string) => deskHref("seo/settings", tab ? {tab} : undefined);

// The SEO dashboard: counts over the drafts the reader may edit (GET /seo/overview), their open
// quality findings, and for SEO managers the state of the site's SEO defaults, with links to the
// screens that change each one. Redirects and the 404 report live under SEO.
export function SEODashboard({session}: {session: Session}) {
  const t = useMessages(seoMessages);
  const readinessText = useMessages(crawlerReadinessMessages);
  const {locale} = useDeskLanguage();
  const [data, setData] = useState<DashboardData>();
  const [problem, setProblem] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  const [wizardOpen, setWizardOpen] = useState(false);
  const [wizardNotice, setWizardNotice] = useState(false);
  const siteSEO = canSiteWide(session, "seo");

  useEffect(() => {
    const controller = new AbortController();
    const {signal} = controller;
    setProblem(undefined);
    (async () => {
      const [overview, saved] = await Promise.all([loadOverview(signal), siteSEO ? siteSEORequest("GET", undefined, undefined, signal) : undefined]);
      const ids = saved ? [saved.settings.social_image, saved.settings.organization_logo].filter((id): id is string => Boolean(id)) : [];
      const images = await loadImageSummaries([...new Set(ids)], signal).catch(() => new Map<string, MediaVersion>());
      if (!signal.aborted) setData({overview, settings: saved?.settings, version: saved?.version, images});
    })().catch(error => { if (!signal.aborted) setProblem(error); });
    return () => controller.abort();
  }, [attempt, siteSEO]);

  const format = new Intl.NumberFormat(locale);
  const count = (value: number) => format.format(value);
  const overview = data?.overview;
  const stateLabels = {done: t("Set"), attention: t("Needs attention")};

  const showWizardAction = Boolean(siteSEO && data?.settings && data.version !== undefined);
  const showReadinessAction = can(session, "settings");
  const headerActions = showWizardAction || showReadinessAction ? <>
    {showReadinessAction && <a className="rc-button" href={deskHref("seo/crawler-readiness")}>{readinessText("Crawler readiness")}</a>}
    {showWizardAction && (
      <button type="button" className="ps-primary btn btn-primary ps-inline-icon-heading" onClick={() => { setWizardNotice(false); setWizardOpen(v => !v); }}>
        <DeskIcon name="wand" size={15}/><span>{wizardOpen ? t("Close wizard") : t("Quick setup wizard")}</span>
      </button>
    )}
  </> : undefined;

  return <main id="main" className="ps-main ps-seo-screen" lang={locale}>
    <ScreenHeader title={t("SEO dashboard")} actions={headerActions}>
      {wizardNotice && <Notice tone="success">{t("SEO defaults saved.")}</Notice>}
      {problem !== undefined && <Notice tone="error">
        <p>{t("Could not load the SEO overview.")} <span lang="en">{errorText(problem)}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
      {overview && !overview.complete && <Notice tone="warning">{t("This site has more than 5,000 drafts: the counts cover the first 5,000.")}</Notice>}
    </ScreenHeader>
    <p className="ps-screen-lead">{t("Counts over the current drafts you can edit, their quality findings and the site's SEO defaults.")}</p>
    {wizardOpen && data?.settings && data.version !== undefined && <SEOQuickStartWizard
      settings={data.settings}
      version={data.version}
      origin={session.public_origin}
      onClose={() => setWizardOpen(false)}
      onSaved={() => { setWizardOpen(false); setWizardNotice(true); setAttempt(v => v + 1); }}/>}
    {!data && problem === undefined && <p role="status">{t("Loading the SEO overview…")}</p>}
    {overview && <>
      <StatTiles label={t("Drafts at a glance")} items={[
        {key: "drafts", value: count(overview.drafts), label: t("Drafts checked"), href: deskHref("seo/drafts")},
        {key: "description", value: count(overview.missing_description), label: t("No search description of their own"),
          href: deskHref("seo/drafts"), attention: overview.missing_description > 0},
        {key: "focus", value: count(overview.missing_focus), label: t("No focus phrases"), attention: overview.missing_focus > 0},
        {key: "noindex", value: count(overview.noindex), label: t("Drafts requesting no indexing"), href: deskHref("seo/drafts")},
        {key: "pending", value: count(overview.pending_changes), label: t("Published, with unpublished changes")},
      ]}/>
      {overview.uneditable > 0 && <p className="ps-seo-note">{t("Drafts in an older body format: {count}. Open them in the editor to change their SEO.",
        {count: count(overview.uneditable)})}</p>}
      <div className="ps-seo-boxes">
        {data.settings && <PostBox title={t("Site defaults")} className="ps-seo-defaults">
          <StatusList stateLabels={stateLabels} items={siteDefaults(data.settings, data.images, t)}/>
        </PostBox>}
        {overview.quality && <PostBox title={t("Quality findings")} className="ps-seo-quality">
          <StatusList stateLabels={stateLabels} items={[
            {key: "alt", title: t("Images without alt text"), value: count(overview.quality.missing_alt ?? 0)},
            {key: "links", title: t("Broken links to this site"), value: count(overview.quality.broken_local_link ?? 0)},
          ]}/>
          <p className="ps-seo-box-foot"><a href={deskHref("quality")}>{t("Open quality findings")}</a></p>
        </PostBox>}
        {siteSEO && <PostBox title={t("Redirects and 404s")} className="ps-seo-tools">
          <StatusList stateLabels={stateLabels} items={[
            {key: "redirects", title: t("Article and prefix redirects"), detail: t("SEO › Redirects"),
              action: {label: t("Open"), href: deskHref("tools/redirects")}},
            {key: "404", title: t("Addresses visitors could not find"), detail: t("SEO › 404 report"),
              action: {label: t("Open"), href: deskHref("tools/404")}},
          ]}/>
        </PostBox>}
        <PostBox title={t("Sitemaps")} className="ps-seo-sitemaps">
          <StatusList stateLabels={stateLabels} items={sitemaps(session.public_origin, t)}/>
        </PostBox>
      </div>
    </>}
  </main>;
}

type Translate = ReturnType<typeof useMessages<typeof seoMessages>>;

function siteDefaults(settings: SiteSEO, images: Map<string, MediaVersion>, t: Translate): StatusItem[] {
  const image = settings.social_image ? images.get(settings.social_image) : undefined;
  const typed = Object.keys(settings.types ?? {}).length;
  return [
    {key: "title", title: t("Title pattern"), state: settings.title_pattern ? "done" : "attention",
      detail: settings.title_pattern ? <code>{settings.title_pattern}</code> : t("Not set: search titles are the article titles alone."),
      action: {label: settings.title_pattern ? t("Edit") : t("Add"), href: settingsHref()}},
    {key: "description", title: t("Default search description"), state: settings.description ? "done" : "attention",
      detail: settings.description ? settings.description : t("Not set: articles without their own description have none."),
      action: {label: settings.description ? t("Edit") : t("Add"), href: settingsHref()}},
    {key: "types", title: t("Content type defaults"),
      detail: typed ? t("Content types with their own title pattern or description: {count}.", {count: typed}) : t("Every content type uses the site-wide defaults."),
      action: {label: t("Edit"), href: settingsHref("titles")}},
    {key: "image", title: t("Default social image"), state: settings.social_image && image?.featured_rendition !== false ? "done" : "attention",
      detail: !settings.social_image ? t("Not set: shared articles without a featured image show no picture.") :
        image?.featured_rendition === false ? t("{name}: its public rendition is off, so shared links show no picture.", {name: image.name}) :
        image?.name ?? t("Chosen"),
      action: {label: settings.social_image ? t("Edit") : t("Add"), href: settingsHref("social")}},
    {key: "organization", title: t("Organization"), state: settings.organization_url ? "done" : "attention",
      detail: settings.organization_url ? `${settings.organization_name} · ${settings.organization_url}` :
        t("Not set: structured data names no publisher for articles."),
      action: {label: settings.organization_url ? t("Edit") : t("Add"), href: settingsHref("schema")}},
  ];
}

function sitemaps(origin: string, t: Translate): StatusItem[] {
  const link = (path: string) => {
    try { return new URL(path, origin).toString(); } catch { return path; }
  };
  return [
    {key: "index", title: t("Sitemap index"), detail: <code>/sitemap.xml</code>,
      action: {label: t("View"), href: link("/sitemap.xml"), external: true}},
    {key: "images", title: t("Image sitemap"), detail: t("Featured, inline and gallery images with a public rendition, on servers that store media files."),
      action: {label: t("View"), href: link("/sitemap-images.xml"), external: true}},
  ];
}
