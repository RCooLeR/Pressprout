import type {DeskFeature} from "./registry";
import {analyticsFeature} from "../features/analytics";
import {contentFeature} from "../features/content";
import {downloadsFeature} from "../features/downloads";
import {editorialFeature} from "../features/editorial";
import {mailFeature} from "../features/mail";
import {mediaFeature} from "../features/media";
import {menusFeature} from "../features/menus";
import {remoteMCPFeature} from "../features/remote-mcp";
import {overviewFeature} from "../features/overview";
import {pagesFeature} from "../features/pages";
import {securityFeature} from "../features/security";
import {seoFeature} from "../features/seo";
import {settingsFeature} from "../features/settings";
import {taxonomiesFeature} from "../features/taxonomies";
import {themesFeature} from "../features/themes";
import {typesFeature} from "../features/types";
import {usersFeature} from "../features/users";

// The desk's features, one line each (and one import above), in alphabetical order. A feature
// module in src/features/<feature>/index.tsx declares its screens and menu entries; see
// "Add a desk screen" in the repository README.
export const deskFeatures: readonly DeskFeature[] = [
  analyticsFeature,
  contentFeature,
  downloadsFeature,
  editorialFeature,
  mailFeature,
  mediaFeature,
  menusFeature,
  overviewFeature,
  pagesFeature,
  remoteMCPFeature,
  securityFeature,
  seoFeature,
  settingsFeature,
  taxonomiesFeature,
  themesFeature,
  typesFeature,
  usersFeature,
];
