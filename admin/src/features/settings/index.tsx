import {can, canAnyGarden, canSiteWide, managedGardenFor, managesForms} from "../../api";
import {Diagnostics} from "../../diagnostics";
import {SiteOptions} from "../../site-options";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {BackupsScreen} from "./backups";
import {AnnouncementsScreen} from "./announcements";
import {AuditLogScreen} from "./audit-log-screen";
import {DiscussionSettings} from "./discussion";
import {ExportScreen} from "./export";
import {FormsBuilderScreen} from "./forms-builder-screen";
import {gardensMessages} from "./gardens-messages";
import {GardensScreen} from "./gardens-screen";
import {GeneralSettings} from "./general";
import {ImportScreen} from "./import";
import {LanguagesSettings} from "./languages";
import {limitsMessages} from "./limits-messages";
import {LimitsSettingsScreen, limitsTab} from "./limits";
import {modulesMessages} from "./modules-messages";
import {ModulesScreen} from "./modules";
import {Network} from "./network";
import {NotFoundReport} from "./not-found-report";
import {OperationsSettings} from "./operations";
import {operationsMessages} from "./operations-messages";
import {permalinksMessages} from "./permalinks-messages";
import {PermalinksScreen} from "./permalinks-screen";
import {QueueScreen} from "./queue-screen";
import {WebhooksScreen} from "./webhooks-screen";
import {Reading} from "./reading";
import {SearchSettings} from "./search";
import {searchMessages} from "./search-messages";
import {RedirectsScreen} from "./redirects";
import {settingsMessages} from "./settings-messages";
import {toolsMessages} from "./tools-messages";

// Settings (General, Reading, Discussion, Permalinks, Site options, the network directory) and Tools (Import,
// Export, Redirects, 404 report, Backups, Diagnostics), in the WordPress settings and tools
// layout. Every screen needs a site-wide operator grant; the server checks it again.
export const settingsFeature = defineDeskFeature({
  key: "settings",
  screens: [
    {id: "general", path: "settings/general", title: deskMessage(settingsMessages, "General settings"), visible: session => can(session, "settings"),
      render: ({session, setDirty, setBusy, refreshSession}) => <GeneralSettings session={session} onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "writing", module: "collaboration", path: "settings/writing", title: deskMessage(settingsMessages, "Writing settings"), visible: session => can(session, "settings"),
      render: ({session, setDirty, setBusy, refreshSession}) => <GeneralSettings session={session} onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "languages", path: "settings/languages", title: deskMessage(settingsMessages, "Languages"), visible: session => can(session, "settings") || canAnyGarden(session, "settings"),
      render: ({session, activeGarden, setDirty, setBusy, refreshSession}) => <LanguagesSettings session={session}
        garden={can(session, "settings") ? activeGarden : managedGardenFor(session, activeGarden, "settings")}
        onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "modules", path: "settings/modules", title: deskMessage(modulesMessages, "Modules"), visible: session => can(session, "settings"),
      render: ({refreshSession}) => <ModulesScreen refreshSession={refreshSession}/>},
    {id: "gardens", path: "settings/gardens", title: deskMessage(gardensMessages, "Gardens"), visible: session => can(session, "settings"),
      render: ({types, session, setBusy, refreshSession}) => <GardensScreen types={types} languages={session.site_languages} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "reading", path: "settings/reading", title: deskMessage(workspaceMessages, "Reading settings"), visible: session => can(session, "settings") || canAnyGarden(session, "settings"),
      render: ({session, activeGarden, setDirty, setBusy, refreshSession}) => <Reading session={session}
        garden={can(session, "settings") ? activeGarden : managedGardenFor(session, activeGarden, "settings")}
        onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "announcements", module: "announcements", path: "settings/announcements", title: deskMessage(modulesMessages, "Announcements"), visible: session => can(session, "settings"),
      render: ({session, setDirty, setBusy}) => <AnnouncementsScreen session={session} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "discussion", module: "discussion", path: "settings/discussion", title: deskMessage(settingsMessages, "Discussion settings"), visible: session => canSiteWide(session, "discussion"),
      render: ({setDirty, setBusy}) => <DiscussionSettings onDirty={setDirty} onBusy={setBusy}/>},
    {id: "search", path: "settings/search", title: deskMessage(searchMessages, "Search settings"), visible: session => can(session, "settings"),
      render: ({setDirty, setBusy}) => <SearchSettings onDirty={setDirty} onBusy={setBusy}/>},
    {id: "permalinks", path: "settings/permalinks", title: deskMessage(permalinksMessages, "Permalink settings"), visible: session => can(session, "settings"),
      render: ({types, reloadTypes, setDirty, setBusy, session, refreshSession}) => <PermalinksScreen types={types} reloadTypes={reloadTypes} onDirty={setDirty} onBusy={setBusy}
        languages={session.site_languages} refreshSession={refreshSession}/>},
    {id: "options", path: "settings/options", title: deskMessage(workspaceMessages, "Site options"), visible: session => can(session, "settings") || canAnyGarden(session, "settings"),
      render: ({session, activeGarden, setDirty, setBusy}) => <SiteOptions
        canDefine={canSiteWide(session, "settings")}
        garden={can(session, "settings") ? activeGarden : managedGardenFor(session, activeGarden, "settings")}
        gardens={session.gardens} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "operations", path: "settings/operations", title: deskMessage(operationsMessages, "Operations"), visible: session => can(session, "settings"),
      render: ({session, setDirty, setBusy}) => <OperationsSettings session={session} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "limits", path: "settings/limits", title: deskMessage(limitsMessages, "Limits"), visible: session => can(session, "settings"),
      render: ({location, setDirty, setBusy, refreshSession}) => <LimitsSettingsScreen tab={limitsTab(location.query.get("tab"))} onDirty={setDirty} onBusy={setBusy} refreshSession={refreshSession}/>},
    {id: "network", module: "network", path: "network", title: deskMessage(workspaceMessages, "Network"), visible: session => Boolean(session.can_manage_network),
      render: ({session, setDirty, setBusy}) => <Network primaryID={session.site_id} onDirty={setDirty} onBusy={setBusy}/>},
    {id: "import", module: "import", path: "tools/import", title: deskMessage(toolsMessages, "Import"), visible: session => can(session, "settings"),
      render: ({session, setBusy}) => <ImportScreen session={session} onBusy={setBusy}/>},
    {id: "export", path: "tools/export", title: deskMessage(toolsMessages, "Export"), visible: session => can(session, "settings"),
      render: ({session, types}) => <ExportScreen types={types} canEdit={can(session, "content")}/>},
    {id: "redirects", path: "tools/redirects", title: deskMessage(toolsMessages, "Redirects"), visible: session => canSiteWide(session, "seo") || canAnyGarden(session, "seo"),
      keepsArticle: true,
      render: ({session, activeGarden, location, articles, setBusy}) => {
        const rawView = location.query.get("view");
        const view = rawView === "prefix" ? "prefix" : rawView === "external" ? "external" : "article";
        const garden = can(session, "settings") ? activeGarden : managedGardenFor(session, activeGarden, "seo");
        return <RedirectsScreen view={view} garden={garden} gardens={session.gardens} onOpenArticle={id => articles.open(id)} onBusy={setBusy}/>;
      }},
    {id: "not-found", module: "analytics", path: "tools/404", title: deskMessage(workspaceMessages, "404 report"), visible: session => canSiteWide(session, "seo"),
      keepsArticle: true,
      render: ({session, articles}) => <NotFoundReport canRedirect={canSiteWide(session, "seo")} onChoose={(id, path) => articles.open(id, {redirectPath: path})}/>},
    {id: "backups", path: "tools/backups", title: deskMessage(toolsMessages, "Backups"), visible: session => can(session, "settings"),
      render: () => <BackupsScreen/>},
    {id: "form-builder", module: "forms", path: "tools/forms", title: deskMessage(workspaceMessages, "Form builder"), visible: managesForms,
      render: ({session, activeGarden, types}) => <FormsBuilderScreen session={session} activeGarden={activeGarden} types={types}/>},
    {id: "queue", path: "tools/queue", title: deskMessage(workspaceMessages, "Queue"), visible: session => can(session, "settings"),
      render: () => <QueueScreen/>},
    {id: "webhooks", path: "tools/webhooks", title: deskMessage(workspaceMessages, "Webhooks"), visible: session => can(session, "settings"),
      render: () => <WebhooksScreen/>},
    {id: "audit", path: "tools/audit", title: deskMessage(workspaceMessages, "Audit log"), visible: session => can(session, "settings") || can(session, "users"),
      render: () => <AuditLogScreen/>},
    {id: "diagnostics", path: "tools/diagnostics", title: deskMessage(workspaceMessages, "Diagnostics"), visible: session => can(session, "settings") || can(session, "debug_bar"),
      keepsArticle: true,
      // Publication event links from before desk addresses pointed at /admin/?publication_event=.
      claimsIndex: (query, session) => can(session, "settings") && Boolean(query.get("publication_event")),
      render: ({session}) => <Diagnostics canManage={can(session, "settings")}/>},
  ],
  menu: [
    {section: "settings", screen: "general", order: 5},
    {section: "settings", screen: "modules", order: 6},
    {section: "settings", screen: "gardens", order: 7},
    {section: "settings", screen: "languages", order: 9},
    {section: "settings", screen: "reading", order: 10},
    {section: "settings", screen: "discussion", order: 15},
    {section: "settings", screen: "search", order: 16},
    {section: "settings", screen: "permalinks", order: 18},
    {section: "settings", screen: "options", order: 20},
    {section: "settings", screen: "operations", order: 25},
    {section: "settings", screen: "limits", order: 26},
    {section: "announcements", screen: "announcements", order: 10},
    {section: "forms", screen: "form-builder", order: 20},
    {section: "seo", screen: "redirects", order: 57},
    {section: "seo", screen: "not-found", order: 58},
    {section: "tools", screen: "import", order: 10},
    {section: "tools", screen: "export", order: 15},
    {section: "tools", screen: "backups", order: 40},
    {section: "tools", screen: "queue", order: 60},
    {section: "tools", screen: "webhooks", order: 70},
    {section: "tools", screen: "audit", order: 80},
    {section: "tools", screen: "diagnostics", order: 90},
    {section: "network", screen: "network", order: 10},
  ],
});
