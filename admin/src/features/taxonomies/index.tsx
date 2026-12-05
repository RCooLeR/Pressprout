import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import type {DeskScreen} from "../../desk/registry";
import {taxonomyDescriptors, taxonomyIndexPath} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {TaxonomyIndex, TaxonomyScreen} from "./taxonomy-screen";

// Categories and tags, one screen each under Articles, as in WordPress. Owner session: Taxonomies.
const taxonomyScreens: DeskScreen[] = taxonomyDescriptors.map(taxonomy => ({
  id: taxonomy.screen,
  path: taxonomy.path,
  prefix: true,
  title: deskMessage(taxonomiesMessages, taxonomyTexts[taxonomy.key].plural),
  visible: session => can(session, "taxonomy"),
  render: context => <TaxonomyScreen key={taxonomy.key} taxonomy={taxonomy} context={context}/>,
}));

export const taxonomiesFeature = defineDeskFeature({
  key: "taxonomies",
  screens: [
    ...taxonomyScreens,
    // The former single screen's address and id: it opens Categories.
    {id: "taxonomy", path: taxonomyIndexPath, prefix: true, title: deskMessage(taxonomiesMessages, "Taxonomies"),
      visible: session => can(session, "taxonomy"), render: ({rest}) => <TaxonomyIndex rest={rest}/>},
  ],
  menu: taxonomyDescriptors.map(taxonomy => ({section: "articles" as const, screen: taxonomy.screen, order: taxonomy.menuOrder})),
});
