import {lazy, Suspense, type ReactNode} from "react";
import {useMessages} from "../../desk-language";
import {accountMessages} from "../../account-messages";
import {can, canSiteWide} from "../../api";
import {moduleOn} from "../../desk/modules";
import {deskMessage, defineDeskFeature, type DeskMenuEntry, type DeskScreen} from "../../desk/registry";
import {modulesMessages} from "../settings/modules-messages";
import {NotFoundReport} from "../settings/not-found-report";
import {canViewAnalytics} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";
import {AnalyticsAnnouncements} from "./announcements";
import {AnalyticsArticle} from "./article-stats";
import {AnalyticsArticles} from "./articles";
import {AnalyticsListings} from "./listings";
import {AnalyticsNotFound} from "./not-found";
import {AnalyticsOverview} from "./overview";
import {AnalyticsReferrers} from "./referrers";
import {AnalyticsSearches} from "./searches";
import {AnalyticsSettings} from "./settings";
import {ConsentSettings} from "./consent-settings";
import {consentMessages} from "./consent-messages";
import {orderedProviders, providerCatalog, type ProviderID} from "./provider-api";
import {providerMessages} from "./provider-messages";
import {setSiteTimeZone} from "./analytics-range";
import type {Session} from "../../api";

// Provider dashboards are only needed when a linked provider is opened.
function DashboardUnavailable() {
  const t = useMessages(analyticsMessages);
  const account = useMessages(accountMessages);
  return <div role="alert">{t("Could not load the statistics.")} <button type="button"
    onClick={() => window.location.reload()}>{account("Reload page")}</button></div>;
}
const unavailable = () => ({default: DashboardUnavailable});
const GoogleDashboard = lazy(() => import("./google-dashboard").then(m => ({default: m.GoogleDashboard}), unavailable));
const MicrosoftDashboard = lazy(() => import("./microsoft-dashboard").then(m => ({default: m.MicrosoftDashboard}), unavailable));
const GenericProviderDashboard = lazy(() => import("./provider-dashboard").then(m => ({default: m.GenericProviderDashboard}), unavailable));

function Dashboard({children}: {children: ReactNode}) {
  const t = useMessages(analyticsMessages);
  return <Suspense fallback={<p role="status">{t("Loading statistics…")}</p>}>{children}</Suspense>;
}

// Report ranges end on today in the site time zone the session carries.
const zoned = (session: Session) => setSiteTimeZone(session.site_dates?.time_zone);

export {useAnalyticsRowAction} from "./row-action";

// Reports of linked providers work with Analytics or Consent on, as on the server; the visitor tags
// and declared services behind them stay with Consent.
const canViewProvider = (session: Session) => (can(session, "settings") || can(session, "analytics")) &&
  (moduleOn(session, "analytics") || moduleOn(session, "consent"));
const hasLinkedProvider = (session: Session, provider: ProviderID) =>
  Boolean(session.analytics_providers?.includes(provider));

const genericProviders = orderedProviders.filter(
  (p): p is Exclude<ProviderID, "google" | "microsoft"> => p !== "google" && p !== "microsoft",
);

const genericProviderScreens: DeskScreen[] = genericProviders.map(provider => ({
  id: `analytics-provider-${provider}`,
  path: `analytics/${provider}`,
  title: deskMessage(providerMessages, providerCatalog[provider].name as keyof typeof providerMessages),
  visible: session => canViewProvider(session) && hasLinkedProvider(session, provider),
  render: ({session, refreshSession}) => <Dashboard><GenericProviderDashboard provider={provider} session={session} refreshSession={refreshSession}/></Dashboard>,
}));

// Analytics, like Jetpack Stats or Rank Math Analytics: first-party statistics counted on the
// server without cookies or personal data. Operators, editors and publishers with a site-wide
// grant read the reports; operators change the collection setting. Owner session: Analytics.
export const analyticsFeature = defineDeskFeature({
  key: "analytics",
  screens: [
    {id: "analytics", module: "analytics", path: "analytics", title: deskMessage(analyticsMessages, "Analytics"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsOverview session={session} location={location}/>)},
    // analytics/articles lists views by article; analytics/articles/<id> shows one article.
    {id: "analytics-articles", module: "analytics", path: "analytics/articles", prefix: true, title: deskMessage(analyticsMessages, "Article views"), visible: canViewAnalytics,
      render: ({rest, session, location}) => (zoned(session), rest)
        ? <AnalyticsArticle key={rest} id={rest} session={session} location={location}/>
        : <AnalyticsArticles session={session} location={location}/>},
    {id: "analytics-listings", module: "analytics", path: "analytics/listings", title: deskMessage(analyticsMessages, "Listing views"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsListings location={location}/>)},
    {id: "analytics-announcements", module: "analytics", path: "analytics/announcements", title: deskMessage(modulesMessages, "Announcements"),
      visible: session => canViewAnalytics(session) && moduleOn(session, "announcements"),
      render: ({session, location}) => (zoned(session), <AnalyticsAnnouncements session={session} location={location}/>)},
    {id: "analytics-referrers", module: "analytics", path: "analytics/referrers", title: deskMessage(analyticsMessages, "Referrers"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsReferrers location={location}/>)},
    {id: "analytics-searches", module: "analytics", path: "analytics/searches", title: deskMessage(analyticsMessages, "Site searches"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsSearches location={location}/>)},
    {id: "analytics-not-found", module: "analytics", path: "analytics/not-found", title: deskMessage(analyticsMessages, "Not found"), visible: canViewAnalytics,
      render: ({session, articles}) => canSiteWide(session, "seo")
        ? <NotFoundReport canRedirect onChoose={(id, path) => articles.open(id, {redirectPath: path})}/>
        : <AnalyticsNotFound session={session}/>},
    {id: "analytics-settings", module: "analytics", path: "analytics/settings", title: deskMessage(analyticsMessages, "Analytics settings"), visible: session => can(session, "analytics"),
      render: ({setDirty, setBusy}) => <AnalyticsSettings onDirty={setDirty} onBusy={setBusy}/>},
    {id: "analytics-google", path: "analytics/google", aliases: ["analytics/measurement"], title: deskMessage(providerMessages, "Google"),
      visible: session => canViewProvider(session) && (hasLinkedProvider(session, "google") || can(session, "settings")),
      render: ({session, refreshSession}) => <Dashboard><GoogleDashboard session={session} refreshSession={refreshSession}/></Dashboard>},
    {id: "analytics-microsoft", path: "analytics/microsoft", title: deskMessage(providerMessages, "Microsoft"),
      visible: session => canViewProvider(session) && hasLinkedProvider(session, "microsoft"),
      render: ({session, refreshSession}) => <Dashboard><MicrosoftDashboard session={session} refreshSession={refreshSession}/></Dashboard>},
    ...genericProviderScreens,
    {id: "consent-settings", module: "consent", path: "analytics/consent", title: deskMessage(consentMessages, "Services & Consent"), visible: session => can(session, "settings"),
      render: ({session, setDirty, setBusy, refreshSession}) => <ConsentSettings session={session} onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
  ],
  menu: [
    // Labels differ from every top-level section name ("Overview", "Articles", "Settings"), which
    // menu lookups by name rely on.
    {section: "analytics", screen: "analytics", label: deskMessage(analyticsMessages, "Statistics"), order: 10},
    {section: "analytics", screen: "analytics-articles", order: 20},
    {section: "analytics", screen: "analytics-listings", order: 25},
    {section: "analytics", screen: "analytics-referrers", order: 30},
    {section: "analytics", screen: "analytics-searches", label: deskMessage(analyticsMessages, "Searches"), order: 40},
    {section: "analytics", screen: "analytics-settings", order: 60},
    {section: "announcements", screen: "analytics-announcements", label: deskMessage(analyticsMessages, "Statistics"), order: 20},
    {section: "settings", screen: "consent-settings", order: 19},
  ],
  runtimeMenu: session => {
    const linked = session.analytics_providers ?? [];
    const entries: DeskMenuEntry[] = [];
    orderedProviders.forEach((provider, index) => {
      if (!linked.includes(provider)) return;
      const screen = provider === "google"
        ? "analytics-google"
        : provider === "microsoft"
          ? "analytics-microsoft"
          : `analytics-provider-${provider}`;
      entries.push({
        section: "analytics",
        screen,
        label: deskMessage(providerMessages, providerCatalog[provider].name as keyof typeof providerMessages),
        order: 70 + index,
      });
    });
    return {sections: [], entries};
  },
});
