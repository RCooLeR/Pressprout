import {can} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {menusMessages} from "./menus-messages";
import {menusPath} from "./menus-addresses";
import {MenusScreen} from "./menus-screen";

// Appearance → Menus: edit menus per language and choose what each theme location shows.
// Owner session: Navigation menus.
export const menusFeature = defineDeskFeature({
  key: "menus",
  screens: [{
    // The id stays "navigation", the screen's id before desk v2.
    id: "navigation", path: menusPath, prefix: true, title: deskMessage(menusMessages, "Menus"), visible: session => can(session, "menus"),
    render: context => <MenusScreen context={context}/>,
  }],
  menu: [{section: "appearance", screen: "navigation", order: 20}],
});
