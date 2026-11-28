import {ContentPromotionDesk} from "../../content-promotion";
import {Trash} from "./trash";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {ArticlesScreen, articlesScreen} from "./article-desk";

// Articles: the library and editor, content packages and Trash. Owner session: Content lists
// (the edit routes move to the Classic editor session when it splits the editor out).
export const contentFeature = defineDeskFeature({
  key: "content",
  screens: [
    {id: articlesScreen, path: "articles", aliases: [""], prefix: true, title: deskMessage(workspaceMessages, "Articles"),
      visible: () => true, keepsArticle: true, render: () => <ArticlesScreen/>},
    {id: "packages", path: "packages", title: deskMessage(workspaceMessages, "Content packages"), visible: session => session.can_edit,
      untranslated: true, render: ({types, articles}) => <ContentPromotionDesk types={types} onOpen={id => articles.open(id)}/>},
    {id: "trash", path: "trash", title: deskMessage(workspaceMessages, "Trash"), visible: session => session.can_publish,
      render: ({articles}) => <Trash revision={articles.trashRevision} onRestored={articles.changed} onOpen={id => articles.open(id)}/>},
  ],
  menu: [
    {section: "articles", screen: articlesScreen, label: deskMessage(workspaceMessages, "All articles"), order: 10},
    {section: "articles", screen: articlesScreen, label: deskMessage(workspaceMessages, "New article"), path: "articles/new", order: 20,
      visible: (_session, {canCreate}) => canCreate},
    {section: "articles", screen: "packages", order: 40},
    {section: "articles", screen: "trash", order: 90},
  ],
});
