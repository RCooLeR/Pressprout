import {deskShellMessages} from "../desk-shell-messages";
import {analyticsMessages} from "../features/analytics/analytics-messages";
import {seoMessages} from "../features/seo/seo-messages";
import {workspaceMessages} from "../workspace-messages";
import {deskMessage} from "./registry";
import type {DeskMenuSectionDefinition} from "./registry";

// The top level of the admin menu, in WordPress order. Features add entries to a section by its
// id (DeskMenuEntry.section); a section without visible entries stays out of the menu, and a
// section's link opens its first visible entry. A new top-level section is a one-line change here.
// As in WordPress with its common plugins: Analytics right after Overview (like Jetpack Stats) and
// SEO right after Settings (like Rank Math).
export const deskMenuSections: readonly DeskMenuSectionDefinition[] = [
  {id: "overview", label: deskMessage(workspaceMessages, "Overview"), icon: "overview", order: 2},
  {id: "analytics", label: deskMessage(analyticsMessages, "Analytics"), icon: "analytics", order: 3},
  {id: "articles", label: deskMessage(workspaceMessages, "Articles"), icon: "articles", order: 5},
  {id: "media", label: deskMessage(workspaceMessages, "Media"), icon: "media", order: 10},
  {id: "editorial", label: deskMessage(deskShellMessages, "Editorial"), icon: "reviews", order: 25},
  {id: "downloads", label: deskMessage(workspaceMessages, "Downloads"), icon: "downloads", order: 30},
  {id: "appearance", label: deskMessage(deskShellMessages, "Appearance"), icon: "themes", order: 60},
  {id: "users", label: deskMessage(workspaceMessages, "Users"), icon: "users", order: 70},
  {id: "tools", label: deskMessage(deskShellMessages, "Tools"), icon: "diagnostics", order: 75},
  {id: "settings", label: deskMessage(deskShellMessages, "Settings"), icon: "options", order: 80},
  {id: "seo", label: deskMessage(seoMessages, "SEO"), icon: "seo", order: 82},
  {id: "types", label: deskMessage(workspaceMessages, "Content types"), icon: "types", order: 85},
  {id: "security", label: deskMessage(deskShellMessages, "Security"), icon: "security", order: 90},
  {id: "network", label: deskMessage(workspaceMessages, "Network"), icon: "network", order: 95},
];
