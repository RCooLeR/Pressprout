import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {canViewAnalytics} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";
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
import {MeasurementSettings} from "./measurement-settings";
import {measurementMessages} from "./measurement-messages";
import {setSiteTimeZone} from "./analytics-range";
import type {Session} from "../../api";

// Report ranges end on today in the site time zone the session carries.
const zoned = (session: Session) => setSiteTimeZone(session.site_dates?.time_zone);

export {useAnalyticsRowAction} from "./row-action";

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
    {id: "analytics-referrers", module: "analytics", path: "analytics/referrers", title: deskMessage(analyticsMessages, "Referrers"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsReferrers location={location}/>)},
    {id: "analytics-searches", module: "analytics", path: "analytics/searches", title: deskMessage(analyticsMessages, "Site searches"), visible: canViewAnalytics,
      render: ({session, location}) => (zoned(session), <AnalyticsSearches location={location}/>)},
    {id: "analytics-not-found", module: "analytics", path: "analytics/not-found", title: deskMessage(analyticsMessages, "Not found"), visible: canViewAnalytics,
      render: ({session}) => <AnalyticsNotFound session={session}/>},
    {id: "analytics-settings", module: "analytics", path: "analytics/settings", title: deskMessage(analyticsMessages, "Analytics settings"), visible: session => can(session, "analytics"),
      render: ({setDirty, setBusy}) => <AnalyticsSettings onDirty={setDirty} onBusy={setBusy}/>},
    {id: "consent-settings", module: "consent", path: "analytics/consent", title: deskMessage(consentMessages, "Consent"), visible: session => can(session, "settings"),
      render: ({setDirty, setBusy, refreshSession}) => <ConsentSettings onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "measurement-settings", module: "consent", path: "analytics/measurement", title: deskMessage(measurementMessages, "Google Analytics"), visible: session => can(session, "settings"),
      render: ({setDirty, setBusy}) => <MeasurementSettings onDirty={setDirty} onBusy={setBusy}/>},
  ],
  menu: [
    // Labels differ from every top-level section name ("Overview", "Articles", "Settings"), which
    // menu lookups by name rely on.
    {section: "analytics", screen: "analytics", label: deskMessage(analyticsMessages, "Statistics"), order: 10},
    {section: "analytics", screen: "analytics-articles", order: 20},
    {section: "analytics", screen: "analytics-listings", order: 25},
    {section: "analytics", screen: "analytics-referrers", order: 30},
    {section: "analytics", screen: "analytics-searches", label: deskMessage(analyticsMessages, "Searches"), order: 40},
    {section: "analytics", screen: "analytics-not-found", order: 50},
    {section: "analytics", screen: "analytics-settings", order: 60},
    {section: "analytics", screen: "measurement-settings", order: 70},
    {section: "analytics", screen: "consent-settings", order: 80},
  ],
});
