import {can, canSiteWide} from "../../api";
import {CrawlerReadiness} from "./crawler-readiness";
import {crawlerReadinessMessages} from "./crawler-readiness-messages";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {SEODashboard} from "./dashboard";
import {SEODrafts} from "./seo-drafts";
import {seoMessages} from "./seo-messages";
import {seoTab, SEOSettings} from "./settings-screen";

// The SEO section in the Rank Math layout: a dashboard over the drafts the reader may edit, the
// site's SEO defaults on six tabs (General · Titles & Meta · Social · Schema · Webmaster tools ·
// robots.txt, one operator form over GET/PUT /api/v1/site/seo) and the SEO drafts list, moved here
// from Editorial. The old address /admin/seo keeps opening SEO drafts. Redirects and the 404 report
// stay under Tools.
export const seoFeature = defineDeskFeature({
  key: "seo",
  screens: [
    {id: "crawler-readiness", path: "seo/crawler-readiness", title: deskMessage(crawlerReadinessMessages, "Crawler readiness"),
      visible: session => can(session, "settings"), render: () => <CrawlerReadiness/>},
    {id: "seo-dashboard", path: "seo/dashboard", title: deskMessage(seoMessages, "SEO dashboard"), visible: session => can(session, "seo"),
      render: ({session}) => <SEODashboard session={session}/>},
    {id: "seo-settings", path: "seo/settings", title: deskMessage(seoMessages, "SEO settings"), visible: session => canSiteWide(session, "seo"),
      render: ({session, types, location, setDirty, setBusy}) => <SEOSettings session={session} types={types}
        tab={seoTab(location.query.get("tab"))} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "seo-drafts", path: "seo/drafts", aliases: ["seo"], title: deskMessage(workspaceMessages, "SEO drafts"),
      visible: session => can(session, "seo"),
      render: ({session, types, articles, setDirty, setBusy}) => <SEODrafts types={types} session={session} onOpen={id => articles.open(id)}
        onDirty={setDirty} onBusy={setBusy}/>},
  ],
  menu: [
    {section: "seo", screen: "crawler-readiness", label: deskMessage(crawlerReadinessMessages, "Crawler readiness"), order: 56},
    {section: "seo", screen: "seo-dashboard", label: deskMessage(seoMessages, "Dashboard"), order: 10},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "General"), order: 20},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "Titles & Meta"), query: {tab: "titles"}, order: 30},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "Social"), query: {tab: "social"}, order: 40},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "Schema"), query: {tab: "schema"}, order: 50},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "Webmaster tools"), query: {tab: "webmaster"}, order: 52},
    {section: "seo", screen: "seo-settings", label: deskMessage(seoMessages, "robots.txt"), query: {tab: "robots"}, order: 54},
    {section: "seo", screen: "seo-drafts", order: 60},
  ],
});
