import {deskShellMessages} from "../desk-shell-messages";
import {analyticsMessages} from "../features/analytics/analytics-messages";
import {seoMessages} from "../features/seo/seo-messages";
import {modulesMessages} from "../features/settings/modules-messages";
import {workspaceMessages} from "../workspace-messages";
import {deskMessage} from "./registry";
import type {DeskMenuSectionDefinition} from "./registry";

// The top level of the admin menu, grouped into Insights, Content & Engagement, Design & Growth,
// and AI & System. Built-in Posts (5), Pages (6), and custom content types (8) are added by
// features/types/type-menu.ts right below Analytics. Features add entries to a section by id;
// a section without visible entries stays out of the menu.
export const deskMenuSections: readonly DeskMenuSectionDefinition[] = [
  {id: "overview", label: deskMessage(workspaceMessages, "Overview"), icon: "overview", order: 2},
  {id: "analytics", label: deskMessage(analyticsMessages, "Analytics"), icon: "analytics", order: 3},
  {id: "media", label: deskMessage(workspaceMessages, "Media"), icon: "media", order: 12},
  {id: "editorial", label: deskMessage(deskShellMessages, "Editorial"), icon: "reviews", order: 16},
  {id: "forms", label: deskMessage(modulesMessages, "Forms"), icon: "contributions", order: 20},
  {id: "announcements", label: deskMessage(modulesMessages, "Announcements"), icon: "announcements", order: 22},
  {id: "downloads", label: deskMessage(workspaceMessages, "Downloads"), icon: "downloads", order: 24},
  {id: "appearance", label: deskMessage(deskShellMessages, "Appearance"), icon: "themes", order: 50},
  {id: "types", label: deskMessage(workspaceMessages, "Content types"), icon: "types", order: 55},
  {id: "seo", label: deskMessage(seoMessages, "SEO"), icon: "seo", order: 60},
  {id: "ai", label: deskMessage(deskShellMessages, "AI & Agents"), icon: "bot", order: 65},
  {id: "users", label: deskMessage(workspaceMessages, "Users"), icon: "users", order: 70},
  {id: "tools", label: deskMessage(deskShellMessages, "Tools"), icon: "diagnostics", order: 75},
  {id: "settings", label: deskMessage(deskShellMessages, "Settings"), icon: "options", order: 80},
  {id: "security", label: deskMessage(deskShellMessages, "Security"), icon: "security", order: 90},
  {id: "network", label: deskMessage(workspaceMessages, "Network"), icon: "network", order: 95},
];
