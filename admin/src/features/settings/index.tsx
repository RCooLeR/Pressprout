import {Diagnostics} from "../../diagnostics";
import {Network} from "../../network";
import {NotFoundReport} from "../../not-found-report";
import {Reading} from "../../reading";
import {SiteOptions} from "../../site-options";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Settings (reading, site options, network) and tools (404 report, diagnostics). Owner session:
// Settings and tools.
export const settingsFeature = defineDeskFeature({
  key: "settings",
  screens: [
    {id: "reading", path: "settings/reading", title: deskMessage(workspaceMessages, "Reading settings"), visible: session => session.can_operate,
      render: ({setDirty, setBusy}) => <Reading onDirty={setDirty} onBusy={setBusy}/>},
    {id: "options", path: "settings/options", title: deskMessage(workspaceMessages, "Site options"), visible: session => session.can_operate,
      render: ({setDirty, setBusy}) => <SiteOptions onDirty={setDirty} onBusy={setBusy}/>},
    {id: "network", path: "network", title: deskMessage(workspaceMessages, "Network"), visible: session => Boolean(session.can_manage_network),
      render: ({setDirty, setBusy}) => <Network onDirty={setDirty} onBusy={setBusy}/>},
    {id: "not-found", path: "tools/404", title: deskMessage(workspaceMessages, "404 report"), visible: session => session.can_operate,
      keepsArticle: true, untranslated: true,
      render: ({session, articles}) => <NotFoundReport canPublish={session.can_publish} onChoose={(id, path) => articles.open(id, {redirectPath: path})}/>},
    {id: "diagnostics", path: "tools/diagnostics", title: deskMessage(workspaceMessages, "Diagnostics"), visible: session => session.can_operate,
      keepsArticle: true, untranslated: true,
      // Publication event links from before desk addresses pointed at /admin/?publication_event=.
      claimsIndex: (query, session) => session.can_operate && Boolean(query.get("publication_event")),
      render: () => <Diagnostics/>},
  ],
  menu: [
    {section: "settings", screen: "reading", order: 10},
    {section: "settings", screen: "options", order: 20},
    {section: "tools", screen: "not-found", order: 10},
    {section: "tools", screen: "diagnostics", order: 90},
    {section: "network", screen: "network", order: 10},
  ],
});
