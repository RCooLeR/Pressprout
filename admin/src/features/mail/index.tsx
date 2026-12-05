import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {MailScreen} from "./mail-screen";

// Tools › Mail: the delivery log, notification templates per language and the transport report.
// One screen with its own addresses below tools/mail. Site-wide operators only; the server
// checks every request again.
export const mailFeature = defineDeskFeature({
  key: "mail",
  screens: [{
    id: "mail", path: "tools/mail", prefix: true, title: deskMessage(workspaceMessages, "Mail"), visible: session => can(session, "settings"), keepsArticle: true,
    render: ({rest, location, setDirty, setBusy}) => <MailScreen rest={rest} query={location.query} onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "tools", screen: "mail", order: 20}],
});
