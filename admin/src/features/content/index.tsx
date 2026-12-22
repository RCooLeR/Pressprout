import {can, readsDrafts} from "../../api";
import {ContentPromotionDesk} from "../../content-promotion";
import {moduleOn} from "../../desk/modules";
import {discussionMessages, PendingDiscussion} from "../../discussion";
import {Trash} from "./trash";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {workspaceMessages} from "../../workspace-messages";
import {ArticlesScreen, articlesScreen} from "./article-desk";

// Articles: the list and editor, content packages and Trash. Owner session: Content lists
// (the edit routes move to the Classic editor session when it splits the editor out).
export const contentFeature = defineDeskFeature({
  key: "content",
  screens: [
    {id: articlesScreen, path: "articles", aliases: [""], prefix: true, title: deskMessage(workspaceMessages, "Articles"),
      visible: readsDrafts, keepsArticle: true, render: () => <ArticlesScreen/>},
    {id: "pending-comments", path: "pending-comments", title: deskMessage(discussionMessages, "Pending comments"),
      visible: session => can(session, "discussion") && moduleOn(session, "discussion"), render: ({location}) => <PendingDiscussion query={location.query}/>},
    {id: "packages", path: "packages", title: deskMessage(workspaceMessages, "Content packages"), visible: session => can(session, "content"),
      render: ({types, articles}) => <ContentPromotionDesk types={types} onOpen={id => articles.open(id)}/>},
    {id: "trash", path: "trash", title: deskMessage(workspaceMessages, "Trash"), visible: session => can(session, "publish"),
      render: context => <Trash context={context}/>},
  ],
  menu: [
    {section: "articles", screen: articlesScreen, label: deskMessage(workspaceMessages, "All articles"), order: 10},
    {section: "articles", screen: articlesScreen, label: deskMessage(workspaceMessages, "New article"), path: "articles/new", order: 20,
      visible: (_session, {canCreate}) => canCreate},
    {section: "articles", screen: "pending-comments", order: 35},
    {section: "articles", screen: "packages", order: 40},
    {section: "articles", screen: "trash", order: 90},
  ],
});
