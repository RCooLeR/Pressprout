import {Media} from "../../media";
import {MediaExpiryReport} from "../../media-rights";
import {deskShellMessages} from "../../desk-shell-messages";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Media library and the media rights report. Owner session: Media library.
export const mediaFeature = defineDeskFeature({
  key: "media",
  screens: [
    {id: "media", path: "media", title: deskMessage(workspaceMessages, "Media"), visible: session => session.can_operate,
      keepsArticle: true, untranslated: true,
      render: ({session, articles, setDirty}) => <Media session={session} onOpen={id => articles.open(id)} onDirty={setDirty}/>},
    {id: "media-rights", path: "media/rights", title: deskMessage(workspaceMessages, "Media rights"),
      visible: session => !!session.can_review_media_rights, keepsArticle: true, untranslated: true,
      render: ({session, articles}) => <main className="ps-main" id="main">
        <MediaExpiryReport onOpen={id => articles.open(id)} canEdit={session.can_edit} canPublish={session.can_publish}/>
      </main>},
  ],
  menu: [
    {section: "media", screen: "media", label: deskMessage(deskShellMessages, "Library"), order: 10},
    // Operators reach the rights report from a file's versions in the library.
    {section: "media", screen: "media-rights", order: 20, visible: session => !session.can_operate},
  ],
});
