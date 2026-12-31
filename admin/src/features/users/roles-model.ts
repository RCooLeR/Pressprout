import type {Capability, SiteUserGrant} from "../../api";
import type {CustomRole, Grant, ManagedUser} from "./api";

// Role and grant rules the screens share. The server enforces each of them; the desk repeats the
// cheap ones so a form can explain a problem before it sends anything.

export const builtInRoles = ["admin", "garden_admin", "editor", "publisher", "translator", "reviewer", "author", "viewer"] as const;
export type BuiltInRoleID = typeof builtInRoles[number];

export const isBuiltInRole = (role: string): role is BuiltInRoleID => (builtInRoles as readonly string[]).includes(role);

/** Built-in roles first in their fixed order, then custom roles by label. */
export function roleOrder(roles: readonly string[], custom: readonly CustomRole[]): string[] {
  const label = (id: string) => custom.find(role => role.id === id)?.label ?? id;
  const builtIn = builtInRoles.filter(role => roles.includes(role));
  const others = roles.filter(role => !isBuiltInRole(role)).sort((left, right) => label(left).localeCompare(label(right)));
  return [...builtIn, ...others];
}

export type GrantProblem = "" | "locale-required";

/** The grant as the API takes it: trimmed, an empty language left out, none for administrators. */
export function grantBody(grant: Grant): Grant {
  if (grant.role === "admin") return {role: "admin"};
  const locale = grant.locale?.trim();
  return {role: grant.role, ...(locale ? {locale} : {})};
}

export function grantProblem(grant: Grant): GrantProblem {
  const body = grantBody(grant);
  if (body.role === "translator" && !body.locale) return "locale-required";
  return "";
}

export function sameGrant(left: Grant, right: Grant): boolean {
  const a = grantBody(left), b = grantBody(right);
  return a.role === b.role && (a.locale ?? "") === (b.locale ?? "");
}

/** The grant a bulk role change asks for: the account keeps its scope unless the role allows none. */
export function bulkGrant(current: Grant, role: string): Grant | undefined {
  if (role === "admin") return {role};
  if (role === "garden_admin") return undefined;
  const next = grantBody({...current, role});
  return grantProblem(next) ? undefined : next;
}

export const MAX_USER_GRANTS = 20;

export type SiteGrantProblem = "" | "locale-required" | "garden-required" | "type-required";

export function defaultSiteGrant(role = "editor"): SiteUserGrant {
  return {
    role,
    all_gardens: role !== "garden_admin",
    ...(role === "garden_admin" ? {gardens: []} : {}),
    all_locales: role !== "translator",
    ...(role === "translator" ? {locales: []} : {}),
    all_types: true,
  };
}

export function siteGrantsFromUser(user: Pick<ManagedUser, "role" | "locale" | "grants">): SiteUserGrant[] {
  if (Array.isArray(user.grants)) {
    return user.grants.map(g => ({
      role: g.role,
      all_gardens: g.all_gardens,
      ...(g.gardens?.length ? {gardens: [...g.gardens]} : {}),
      all_locales: g.all_locales,
      ...(g.locales?.length ? {locales: [...g.locales]} : {}),
      all_types: g.all_types,
      ...(g.types?.length ? {types: [...g.types]} : {}),
      ...(g.ends_at ? {ends_at: g.ends_at} : {}),
    }));
  }
  if (!user.role) return [];
  const locale = user.locale?.trim();
  return [{
    role: user.role,
    all_gardens: true,
    all_locales: !locale,
    ...(locale ? {locales: [locale]} : {}),
    all_types: true,
  }];
}

function uniqueSorted(values: readonly string[] | undefined): string[] {
  const seen = new Set<string>();
  for (const raw of values ?? []) {
    const trimmed = raw.trim();
    if (trimmed) seen.add(trimmed);
  }
  return [...seen].sort();
}

export function normalizeSiteGrant(grant: SiteUserGrant): SiteUserGrant {
  if (grant.role === "admin") {
    return {role: "admin", all_gardens: true, all_locales: true, all_types: true};
  }
  const allGardens = grant.role === "garden_admin" ? false : grant.all_gardens;
  const gardens = allGardens ? [] : uniqueSorted(grant.gardens);
  const allLocales = grant.role === "translator" ? false : grant.all_locales;
  const locales = allLocales ? [] : uniqueSorted(grant.locales);
  const allTypes = grant.all_types;
  const types = allTypes ? [] : uniqueSorted(grant.types);
  const endsAt = grant.ends_at?.trim() || "";
  return {
    role: grant.role,
    all_gardens: allGardens,
    ...(!allGardens ? {gardens} : {}),
    all_locales: allLocales,
    ...(!allLocales ? {locales} : {}),
    all_types: allTypes,
    ...(!allTypes ? {types} : {}),
    ...(endsAt ? {ends_at: endsAt} : {}),
  };
}

export function normalizeSiteGrants(grants: readonly SiteUserGrant[]): SiteUserGrant[] {
  return grants.map(normalizeSiteGrant);
}

export function siteGrantProblem(grant: SiteUserGrant): SiteGrantProblem {
  const clean = normalizeSiteGrant(grant);
  if (clean.role === "admin") return "";
  if (!clean.all_gardens && !(clean.gardens?.length)) return "garden-required";
  if (!clean.all_locales && !(clean.locales?.length)) return "locale-required";
  if (!clean.all_types && !(clean.types?.length)) return "type-required";
  return "";
}

export function sameSiteGrants(left: readonly SiteUserGrant[], right: readonly SiteUserGrant[]): boolean {
  const a = normalizeSiteGrants(left);
  const b = normalizeSiteGrants(right);
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    const x = a[i], y = b[i];
    if (x.role !== y.role || x.all_gardens !== y.all_gardens || x.all_locales !== y.all_locales || x.all_types !== y.all_types) return false;
    if ((x.ends_at ?? "") !== (y.ends_at ?? "")) return false;
    const xg = x.gardens ?? [], yg = y.gardens ?? [];
    if (xg.length !== yg.length || xg.some((v, idx) => v !== yg[idx])) return false;
    const xl = x.locales ?? [], yl = y.locales ?? [];
    if (xl.length !== yl.length || xl.some((v, idx) => v !== yl[idx])) return false;
    const xt = x.types ?? [], yt = y.types ?? [];
    if (xt.length !== yt.length || xt.some((v, idx) => v !== yt[idx])) return false;
  }
  return true;
}

/** Client-side preview of whether `after` preserves or widens every currently active grant in `before`.
 * The server authoritatively decides revocation inside the transaction. */
export function grantsPreserveExisting(after: readonly SiteUserGrant[], before: readonly SiteUserGrant[], nowMs = Date.now()): boolean {
  const normAfter = normalizeSiteGrants(after);
  const normBefore = normalizeSiteGrants(before);
  const isActive = (g: SiteUserGrant) => !g.ends_at || Date.parse(g.ends_at) > nowMs;
  const covers = (wider: SiteUserGrant, narrower: SiteUserGrant): boolean => {
    if (!isActive(wider)) return false;
    if (wider.role !== "admin" && wider.role !== narrower.role) return false;
    if (narrower.role === "admin" && wider.role !== "admin") return false;
    if (!wider.all_gardens) {
      if (narrower.all_gardens) return false;
      const wg = new Set(wider.gardens ?? []);
      if (!(narrower.gardens ?? []).every(id => wg.has(id))) return false;
    }
    if (!wider.all_locales) {
      if (narrower.all_locales) return false;
      const wl = new Set(wider.locales ?? []);
      if (!(narrower.locales ?? []).every(loc => wl.has(loc))) return false;
    }
    if (!wider.all_types) {
      if (narrower.all_types) return false;
      const wt = new Set(wider.types ?? []);
      if (!(narrower.types ?? []).every(id => wt.has(id))) return false;
    }
    if (wider.ends_at) {
      if (!narrower.ends_at || Date.parse(wider.ends_at) < Date.parse(narrower.ends_at)) return false;
    }
    return true;
  };
  return normBefore.filter(isActive).every(oldGrant => normAfter.some(newGrant => covers(newGrant, oldGrant)));
}

function safeTimeZone(tz?: string): string {
  if (!tz) return "UTC";
  try {
    new Intl.DateTimeFormat("en-CA", {timeZone: tz}).format(new Date(0));
    return tz;
  } catch {
    return "UTC";
  }
}

function wallClockAsUTC(ms: number, timeZone: string): number {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric", month: "2-digit", day: "2-digit",
    hour: "2-digit", minute: "2-digit", second: "2-digit",
    hourCycle: "h23",
  }).formatToParts(new Date(ms));
  const num = (type: string) => Number(parts.find(p => p.type === type)?.value ?? "0");
  return Date.UTC(num("year"), num("month") - 1, num("day"), num("hour") % 24, num("minute"), num("second"));
}

/** Converts an inclusive last-day YYYY-MM-DD date in the site's time zone into the UTC RFC3339
 * timestamp for 00:00:00 of the following day (when access stops). */
export function endDateToSiteMidnightUTC(dateYYYYMMDD: string, timeZone?: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateYYYYMMDD.trim());
  if (!match) return "";
  const tz = safeTimeZone(timeZone);
  const year = Number(match[1]), month = Number(match[2]), day = Number(match[3]);
  const targetWall = Date.UTC(year, month - 1, day + 1, 0, 0, 0);
  let candidate = targetWall;
  for (let pass = 0; pass < 3; pass++) {
    const observed = wallClockAsUTC(candidate, tz);
    const diff = observed - targetWall;
    if (diff === 0) break;
    candidate -= diff;
  }
  return new Date(candidate).toISOString().replace(/\.000Z$/, "Z");
}

/** Converts a stored ends_at UTC timestamp back to the inclusive last-day YYYY-MM-DD date
 * in the site's time zone for an <input type="date">. */
export function utcEndsAtToDateInput(endsAtISO: string | undefined, timeZone?: string): string {
  if (!endsAtISO) return "";
  const ms = Date.parse(endsAtISO);
  if (Number.isNaN(ms)) return "";
  const tz = safeTimeZone(timeZone);
  // Subtract one second so 00:00:00 of next day maps cleanly to the inclusive last day.
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: tz, year: "numeric", month: "2-digit", day: "2-digit",
  }).formatToParts(new Date(ms - 1000));
  const get = (type: string) => parts.find(p => p.type === type)?.value ?? "";
  return `${get("year")}-${get("month")}-${get("day")}`;
}

/** Area capabilities available to integration keys. Roles use the server's matrix. */
export const customCapabilities = ["content", "seo", "publish", "media", "menus", "taxonomy", "discussion", "forms", "themes",
  "analytics", "downloads", "users", "settings"] as const satisfies readonly Capability[];
/** The capabilities used inside the grant's language; the others need a grant without one. */
export const languageCapabilities: readonly string[] = ["content", "seo", "publish", "discussion", "forms", "admin_bar", "view", "own_content", "review", "trash", "comment"];

/** Change only the selected matrix row, preserving even capabilities hidden by disabled modules. */
export function toggleCapability(selected: readonly string[], capability: string, on: boolean): string[] {
  const chosen = new Set(selected);
  if (on) chosen.add(capability);
  else chosen.delete(capability);
  return [...chosen];
}

export function sameCapabilities(left: readonly string[], right: readonly string[]): boolean {
  const a = new Set(left), b = new Set(right);
  return a.size === b.size && [...a].every(capability => b.has(capability));
}

const roleNamePattern = /^[a-z][a-z0-9-]{0,39}$/;
/** The part of a custom role ID after "custom:". */
export const validRoleName = (name: string) => roleNamePattern.test(name);

/** A suggested role name from its label: lowercase Latin letters, digits and hyphens, or "" when the label has none. */
export function roleNameFromLabel(label: string): string {
  const latin = label.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();
  return latin.replace(/[^a-z0-9]+/g, "-").replace(/^[^a-z]+/, "").slice(0, 40).replace(/-+$/, "");
}

/** A label the server accepts: 1 to 128 bytes, no surrounding spaces. */
export function roleLabelUsable(label: string): boolean {
  return label.trim() === label && label !== "" && new TextEncoder().encode(label).length <= 128;
}

const usernamePattern = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
export const validUsername = (value: string) => usernamePattern.test(value);

/** Usable as a password by the server's rule: 15 to 1024 UTF-8 bytes worth of characters. */
export function passwordUsable(value: string): boolean {
  return [...value].length >= 15 && new TextEncoder().encode(value).length <= 1024;
}

/** A random passphrase-strength password, as the "Generate password" button offers. */
export function generatePassword(length = 24): string {
  const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789-_.!";
  const bytes = crypto.getRandomValues(new Uint8Array(length * 2));
  let result = "";
  for (const byte of bytes) {
    // Skip values that would bias the alphabet.
    if (byte >= Math.floor(256 / alphabet.length) * alphabet.length) continue;
    result += alphabet[byte % alphabet.length];
    if (result.length === length) break;
  }
  return result.length === length ? result : generatePassword(length);
}
