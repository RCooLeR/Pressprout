import {Users} from "../../users";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Users and their site roles. Owner session: Users and roles.
export const usersFeature = defineDeskFeature({
  key: "users",
  screens: [{
    id: "users", path: "users", title: deskMessage(workspaceMessages, "Users"), visible: session => session.can_operate, untranslated: true,
    render: ({session, setDirty, setBusy, close}) => <Users session={session} onDirty={setDirty} onBusy={setBusy} close={close}/>,
  }],
  menu: [{section: "users", screen: "users", order: 10}],
});
