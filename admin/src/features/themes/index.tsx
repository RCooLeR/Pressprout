import {Themes} from "../../themes";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Themes. Owner session: Themes.
export const themesFeature = defineDeskFeature({
  key: "themes",
  screens: [{
    id: "themes", path: "themes", title: deskMessage(workspaceMessages, "Themes"), visible: session => Boolean(session.can_manage_themes),
    render: ({session, setBusy}) => <Themes onBusy={setBusy} siteID={session.site_id}/>,
  }],
  menu: [{section: "appearance", screen: "themes", order: 10}],
});
