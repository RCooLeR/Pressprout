import {readsDrafts} from "../../api";
import type {Session} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import type {DeskMenuContext, DeskMenuEntry, DeskSectionId} from "../../desk/registry";
import {menuTypes} from "../types/type-menu";
import {PageTreeScreen} from "./page-tree-screen";
import {pagesMessages} from "./pages-messages";
import {SiteSectionsScreen} from "./site-sections-screen";

// Pages › Page tree and Site sections: one tree of translation groups shared by every language,
// and the subtrees that carry their own layout family, token set and navigation. Reading needs
// draft access; the screens themselves say what changing needs.
const readsTree = (session: Session) => readsDrafts(session);
/** Site sections are the "sections" module (the screen names it); the tree is always on. */
const readsSections = (session: Session) => readsTree(session);

/** The entries sit in the Pages type's menu section, or under Editorial when Pages is hidden. */
function pagesMenu(_session: Session, {types = []}: DeskMenuContext): {sections: []; entries: DeskMenuEntry[]} {
  const page = menuTypes(types).find(type => type.key === "page" && (type.namespace ?? "core") === "core");
  const section: DeskSectionId = page ? `type:${page.type_id}` : "editorial";
  return {sections: [], entries: [
    {section, screen: "page-tree", order: page ? 30 : 35},
    {section, screen: "site-sections", order: page ? 40 : 36},
  ]};
}

export const pagesFeature = defineDeskFeature({
  key: "pages",
  screens: [
    {id: "page-tree", path: "pages/tree", title: deskMessage(pagesMessages, "Page tree"), visible: readsTree,
      render: context => <PageTreeScreen context={context}/>},
    {id: "site-sections", module: "sections", path: "pages/sections", prefix: true, title: deskMessage(pagesMessages, "Site sections"), visible: readsSections,
      render: context => <SiteSectionsScreen context={context}/>},
  ],
  menu: [],
  runtimeMenu: pagesMenu,
});
