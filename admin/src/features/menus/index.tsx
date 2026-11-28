import {Navigation} from "../../navigation";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Navigation menus. Owner session: Navigation menus.
export const menusFeature = defineDeskFeature({
  key: "menus",
  screens: [{
    id: "navigation", path: "menus", title: deskMessage(workspaceMessages, "Navigation"), visible: session => session.can_operate, untranslated: true,
    render: ({setDirty}) => <Navigation onDirty={setDirty}/>,
  }],
  menu: [{section: "appearance", screen: "navigation", order: 20}],
});
