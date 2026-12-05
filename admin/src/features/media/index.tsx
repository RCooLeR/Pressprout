import {can, readsDrafts} from "../../api";
import {deskShellMessages} from "../../desk-shell-messages";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {MediaLibraryScreen} from "./library";
import {mediaMessages} from "./media-messages";
import {MediaRightsScreen} from "./rights-screen";

// The media picker for the editors (featured image, image fields, the classic editor).
export {MediaPicker} from "./media-picker";
export type {MediaPick, MediaPickerProps} from "./media-picker";

// Media library, uploads and media rights. Owner session: Media library.
export const mediaFeature = defineDeskFeature({
  key: "media",
  screens: [
    {id: "media", path: "media", aliases: ["media/new"], title: deskMessage(mediaMessages, "Media Library"),
      visible: session => can(session, "media"), keepsArticle: true,
      render: context => <MediaLibraryScreen {...context}/>},
    {id: "media-rights", path: "media/rights", title: deskMessage(mediaMessages, "Media rights"),
      visible: session => can(session, "media") || readsDrafts(session), keepsArticle: true,
      render: context => <MediaRightsScreen {...context}/>},
  ],
  menu: [
    {section: "media", screen: "media", label: deskMessage(deskShellMessages, "Library"), order: 10},
    {section: "media", screen: "media", path: "media/new", label: deskMessage(mediaMessages, "Add new media file"), order: 15},
    {section: "media", screen: "media-rights", order: 20},
  ],
});
