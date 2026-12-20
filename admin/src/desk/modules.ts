import type {Session} from "../api";

/** The built-in modules a site turns on or off (Settings › Modules), as the server names them. */
export type ModuleID = "forms" | "discussion" | "downloads" | "analytics" | "consent" | "headless-api" | "api-keys" | "agents" |
  "ai-assistant" | "image-generation" | "semantic-search" | "quality" | "import" | "syndication" | "sso" | "network" |
  "collaboration" | "sections" | "aegrail-gate" | "announcements";

/** The role capability each module owns: the role editor hides it while the module is off. */
export const moduleCapabilities: Readonly<Partial<Record<ModuleID, string>>> = {
  forms: "forms", discussion: "discussion", downloads: "downloads", analytics: "analytics", agents: "agents",
};

/** Whether a built-in module is on. A session without a module list (a mocked session) has every module on. */
export function moduleOn(session: Pick<Session, "modules">, id: ModuleID): boolean {
  return session.modules === undefined || session.modules.includes(id);
}

/** Whether the role editor shows a capability: one owned by a module only while that module is on. */
export function capabilityShown(session: Pick<Session, "modules">, capability: string): boolean {
  const owner = (Object.keys(moduleCapabilities) as ModuleID[]).find(id => moduleCapabilities[id] === capability);
  return !owner || moduleOn(session, owner);
}
