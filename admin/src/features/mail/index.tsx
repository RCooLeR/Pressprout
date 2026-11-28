import {MailDesk} from "../../mail";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// The mail log. Owner session: Mail and notification templates.
export const mailFeature = defineDeskFeature({
  key: "mail",
  screens: [{
    id: "mail", path: "tools/mail", title: deskMessage(workspaceMessages, "Mail"), visible: session => session.can_operate, keepsArticle: true,
    untranslated: true, render: () => <MailDesk/>,
  }],
  menu: [{section: "tools", screen: "mail", order: 20}],
});
