import {deskMessage, defineDeskFeature} from "../../desk/registry";
import {SiteDesignScreen} from "./site-design-screen";
import {themesMessages} from "./themes-messages";
import {designPath, ThemesScreen, themesPath} from "./themes-screen";

// Appearance → Themes (installed themes, details, activation history) and Appearance → Site design
// (the visual design editor). Owner session: Themes.
export const themesFeature = defineDeskFeature({
  key: "themes",
  screens: [{
    id: "themes", path: themesPath, prefix: true, title: deskMessage(themesMessages, "Themes"), visible: session => Boolean(session.can_manage_themes),
    render: context => <ThemesScreen context={context}/>,
  }, {
    // An exact path wins over the themes prefix.
    id: "theme-design", path: designPath, title: deskMessage(themesMessages, "Site design"), visible: session => Boolean(session.can_manage_themes),
    render: context => <SiteDesignScreen context={context}/>,
  }],
  menu: [
    {section: "appearance", screen: "themes", order: 10},
    {section: "appearance", screen: "theme-design", order: 15},
  ],
});
