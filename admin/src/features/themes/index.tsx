import {can, canAnyGarden} from "../../api";
import type {Session} from "../../api";
import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {CustomizeScreen} from "./customize-screen";
import {SiteDesignScreen} from "./site-design-screen";
import {themesMessages} from "./themes-messages";
import {customizePath} from "./themes-paths";
import {designPath, ThemesScreen, themesPath} from "./themes-screen";

// Appearance → Themes (installed themes, details, activation history), Appearance → Customize (the
// active theme's design tokens) and Appearance → Site design (the visual design editor), all for
// accounts with the themes capability on the site or at least one garden.
const seesThemes = (session: Session | null | undefined) => can(session, "themes") || canAnyGarden(session, "themes");

export const themesFeature = defineDeskFeature({
  key: "themes",
  screens: [{
    id: "themes", path: themesPath, prefix: true, title: deskMessage(themesMessages, "Themes"), visible: seesThemes,
    render: context => <ThemesScreen context={context}/>,
  }, {
    // An exact path wins over the themes prefix.
    id: "theme-design", path: designPath, title: deskMessage(themesMessages, "Site design"),
    visible: seesThemes,
    render: context => <SiteDesignScreen context={context}/>,
  }, {
    id: "theme-customize", path: customizePath, title: deskMessage(themesMessages, "Customize"),
    visible: seesThemes,
    render: context => <CustomizeScreen context={context}/>,
  }],
  menu: [
    {section: "appearance", screen: "themes", order: 10},
    {section: "appearance", screen: "theme-customize", order: 12},
    {section: "appearance", screen: "theme-design", order: 15},
  ],
});
