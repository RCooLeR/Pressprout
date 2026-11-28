import {DownloadsDesk} from "../../downloads";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";

// Downloads. Owner session: Downloads.
export const downloadsFeature = defineDeskFeature({
  key: "downloads",
  screens: [{
    id: "downloads", path: "downloads", title: deskMessage(workspaceMessages, "Downloads"), visible: session => session.can_operate, untranslated: true,
    render: ({setDirty, setBusy}) => <DownloadsDesk onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "downloads", screen: "downloads", order: 10}],
});
