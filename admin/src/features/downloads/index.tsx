import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {DownloadEdit} from "./download-edit";
import {DownloadLog} from "./download-log";
import {DownloadNew} from "./download-new";
import {DownloadsList} from "./downloads-list";
import {downloadsMessages} from "./downloads-messages";

// Downloads, in the Download Monitor layout: All downloads with state views, Add new, the edit
// screen with versions, terms, grants, statistics and access boxes, and the download log. A
// download belongs to a garden: the screens show those that the account manages.
export const downloadsFeature = defineDeskFeature({
  key: "downloads",
  module: "downloads",
  screens: [
    // downloads lists the packages; downloads/<id> edits one, as users/<id> edits an account.
    {id: "downloads", path: "downloads", prefix: true, title: deskMessage(workspaceMessages, "Downloads"), visible: session => can(session, "downloads"),
      render: ({rest, session, location, setDirty, setBusy, close, activeGarden}) => rest
        ? <DownloadEdit key={rest} id={rest} session={session} location={location} onDirty={setDirty} onBusy={setBusy} close={close}/>
        : <DownloadsList session={session} gardenID={activeGarden?.garden_id} location={location} onBusy={setBusy} close={close}/>},
    {id: "download-new", path: "downloads/new", title: deskMessage(downloadsMessages, "Add new download"), visible: session => can(session, "downloads"),
      render: ({session, setDirty, setBusy, close}) => <DownloadNew session={session} onDirty={setDirty} onBusy={setBusy} close={close}/>},
    {id: "download-log", path: "downloads/logs", title: deskMessage(downloadsMessages, "Download log"), visible: session => can(session, "downloads"),
      render: ({location, close}) => <DownloadLog location={location} close={close}/>},
  ],
  menu: [
    {section: "downloads", screen: "downloads", label: deskMessage(downloadsMessages, "All downloads"), order: 10},
    {section: "downloads", screen: "download-new", label: deskMessage(downloadsMessages, "Add new"), order: 20},
    {section: "downloads", screen: "download-log", label: deskMessage(downloadsMessages, "Logs"), order: 30},
  ],
});
