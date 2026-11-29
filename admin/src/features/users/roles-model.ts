import type {CustomRole, Grant} from "./api";

// Role and grant rules the screens share. The server enforces each of them; the desk repeats the
// cheap ones so a form can explain a problem before it sends anything.

export const builtInRoles = ["admin", "editor", "publisher", "translator"] as const;
export type BuiltInRoleID = typeof builtInRoles[number];

export const isBuiltInRole = (role: string): role is BuiltInRoleID => (builtInRoles as readonly string[]).includes(role);

/** Built-in roles first in their fixed order, then custom roles by label. */
export function roleOrder(roles: readonly string[], custom: readonly CustomRole[]): string[] {
  const label = (id: string) => custom.find(role => role.id === id)?.label ?? id;
  const builtIn = builtInRoles.filter(role => roles.includes(role));
  const others = roles.filter(role => !isBuiltInRole(role)).sort((left, right) => label(left).localeCompare(label(right)));
  return [...builtIn, ...others];
}

const articleID = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const nilID = "00000000-0000-0000-0000-000000000000";

export type GrantProblem = "" | "locale-required" | "article-invalid";

/** The grant as the API takes it: trimmed, empty scopes left out, none for administrators. */
export function grantBody(grant: Grant): Grant {
  if (grant.role === "admin") return {role: "admin"};
  const locale = grant.locale?.trim();
  const content = grant.content_id?.trim();
  return {role: grant.role, ...(locale ? {locale} : {}), ...(content ? {content_id: content} : {})};
}

export function grantProblem(grant: Grant): GrantProblem {
  const body = grantBody(grant);
  if (body.role === "translator" && !body.locale) return "locale-required";
  if (body.content_id && (!articleID.test(body.content_id) || body.content_id === nilID)) return "article-invalid";
  return "";
}

export function sameGrant(left: Grant, right: Grant): boolean {
  const a = grantBody(left), b = grantBody(right);
  return a.role === b.role && (a.locale ?? "") === (b.locale ?? "") && (a.content_id ?? "") === (b.content_id ?? "");
}

/** The grant a bulk role change asks for: the account keeps its scope unless the role allows none. */
export function bulkGrant(current: Grant, role: string): Grant | undefined {
  if (role === "admin") return {role};
  const next = grantBody({...current, role});
  return grantProblem(next) ? undefined : next;
}

/**
 * The capabilities a custom role can carry, in the matrix's order. "Manage users and settings"
 * (site.operate) is never one of them: it stays with built-in Administrators, so no role edit can
 * take away the ability to manage users.
 */
export const customCapabilities = ["content.read_draft", "content.preview", "content.edit", "content.publish",
  "discussion.moderate", "forms.review", "site.design_themes", "site.manage_themes"] as const;
export const isCustomCapability = (capability: string) => (customCapabilities as readonly string[]).includes(capability);
export const readDrafts = "content.read_draft";

/** A capability set as the server takes it: custom capabilities only, in matrix order, with Read drafts whenever another is chosen. */
export function roleCapabilities(selected: readonly string[]): string[] {
  const chosen = new Set(selected.filter(isCustomCapability));
  if (chosen.size) chosen.add(readDrafts);
  return customCapabilities.filter(capability => chosen.has(capability));
}

/** Turns one capability on or off. Read drafts can only go once nothing else needs it. */
export function toggleCapability(selected: readonly string[], capability: string, on: boolean): string[] {
  if (!isCustomCapability(capability)) return roleCapabilities(selected);
  if (!on && capability === readDrafts && selected.some(other => other !== readDrafts && isCustomCapability(other))) return roleCapabilities(selected);
  return roleCapabilities(on ? [...selected, capability] : selected.filter(other => other !== capability));
}

export function sameCapabilities(left: readonly string[], right: readonly string[]): boolean {
  const a = roleCapabilities(left), b = roleCapabilities(right);
  return a.length === b.length && a.every((capability, index) => capability === b[index]);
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
