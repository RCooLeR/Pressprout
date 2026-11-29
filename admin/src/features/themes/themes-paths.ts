// Addresses of the Customize screen, shared by the grid, the details dialog and the screen itself.
import {deskHref} from "../../desk/router";
import type {ThemeRelease} from "./themes-api";

export const customizePath = "themes/customize";

/** Customize the active theme, or open another release or a saved customization. */
export function customizeHref(release?: ThemeRelease) {
  return deskHref(customizePath, release ? {id: release.id, version: release.version, digest: release.digest} : undefined);
}
