import {readsDrafts} from "../../api";
import type {Session} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import type {DeskMenuContext, DeskMenuEntry, DeskSectionId} from "../../desk/registry";
import {menuTypes} from "../types/type-menu";
import {PageTreeScreen} from "./page-tree-screen";
import {pagesMessages} from "./pages-messages";

// Pages › Page tree: one tree of translation groups shared by every language.
// Reading needs draft access; the screen itself says what changing needs.
const readsTree = (session: Session) => readsDrafts(session);

/** The entry sits in the Pages type's menu section, or under Editorial when Pages is hidden. */
function pagesMenu(_session: Session, {types = []}: DeskMenuContext): {sections: []; entries: DeskMenuEntry[]} {
  const page = menuTypes(types).find(type => type.key === "page" && (type.namespace ?? "core") === "core");
  const section: DeskSectionId = page ? `type:${page.type_id}` : "editorial";
  return {sections: [], entries: [
    {section, screen: "page-tree", order: page ? 30 : 35},
  ]};
}

export const pagesFeature = defineDeskFeature({
  key: "pages",
  screens: [
    {id: "page-tree", path: "pages/tree", title: deskMessage(pagesMessages, "Page tree"), visible: readsTree,
      render: context => <PageTreeScreen context={context}/>},
  ],
  menu: [],
  runtimeMenu: pagesMenu,
});
