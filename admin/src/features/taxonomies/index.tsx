import {can} from "../../api";
import type {Session} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import type {DeskMenuContext, DeskMenuEntry, DeskScreen, DeskSectionId} from "../../desk/registry";
import {menuTypes} from "../types/type-menu";
import {taxonomyDescriptors, taxonomyIndexPath} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {TaxonomyIndex, TaxonomyScreen} from "./taxonomy-screen";

// Categories and tags sit under Posts (like WordPress), or fall back to Editorial when Posts is hidden.
const taxonomyScreens: DeskScreen[] = taxonomyDescriptors.map(taxonomy => ({
  id: taxonomy.screen,
  path: taxonomy.path,
  prefix: true,
  title: deskMessage(taxonomiesMessages, taxonomyTexts[taxonomy.key].plural),
  visible: session => can(session, "taxonomy"),
  render: context => <TaxonomyScreen key={taxonomy.key} taxonomy={taxonomy} context={context}/>,
}));

function taxonomyMenu(_session: Session, {types = []}: DeskMenuContext): {sections: []; entries: DeskMenuEntry[]} {
  const post = menuTypes(types).find(type => type.key === "post" && (type.namespace ?? "core") === "core");
  const section: DeskSectionId = post ? `type:${post.type_id}` : "editorial";
  return {
    sections: [],
    entries: taxonomyDescriptors.map(taxonomy => ({
      section,
      screen: taxonomy.screen,
      order: post ? taxonomy.menuOrder : taxonomy.menuOrder + 30,
    })),
  };
}

export const taxonomiesFeature = defineDeskFeature({
  key: "taxonomies",
  screens: [
    ...taxonomyScreens,
    // The former single screen's address and id: it opens Categories.
    {id: "taxonomy", path: taxonomyIndexPath, prefix: true, title: deskMessage(taxonomiesMessages, "Taxonomies"),
      visible: session => can(session, "taxonomy"), render: ({rest}) => <TaxonomyIndex rest={rest}/>},
  ],
  menu: [],
  runtimeMenu: taxonomyMenu,
});
