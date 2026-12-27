import {customCapabilities, languageCapabilities} from "../users/roles-model";

// A key holds a subset of its owner's capabilities, optionally narrowed to one language, until it
// expires. The owner's current grant still applies to every request.
export interface KeyPolicy {capabilities: string[]; locale?: string; expires_at: string;}
export interface IntegrationKey {
  id: string; owner_id: string; name: string; version: number;
  status: "active" | "expired" | "revoked" | "owner_changed" | "restore_disarmed" | "owner_erased";
  policy: KeyPolicy; created_at: string; updated_at: string; revoked_at?: string; last_used_at?: string;
}
export interface KeyPage {
  available: boolean; unavailable_reason?: "https_required";
  items: IntegrationKey[]; next?: string;
  limits: {max_active_per_owner: number; max_active_per_site: number; max_expiry_days: number; max_retained_per_owner: number; max_retained_per_site: number};
}
export interface IssuedKey {key: IntegrationKey; credential: string;}
export interface KeyForm {name: string; capabilities: string[]; locale: string; expires: string; original?: IntegrationKey;}

export function localDateTime(instant: string): string {
  const date = new Date(instant);
  const part = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${part(date.getMonth()+1)}-${part(date.getDate())}T${part(date.getHours())}:${part(date.getMinutes())}`;
}
export function editKey(key?: IntegrationKey): KeyForm {
  return {name: key?.name ?? "", capabilities: key?.policy.capabilities ?? [], locale: key?.policy.locale ?? "",
    expires: key ? localDateTime(key.policy.expires_at) : "", original: key};
}
/** A capability a key may hold: inside a language only language capabilities and media apply. */
export function keyCapabilityAllowed(capability: string, locale: string): boolean {
  return (customCapabilities as readonly string[]).includes(capability) && (!locale || capability === "media" || languageCapabilities.includes(capability));
}
export function keyPolicy(form: KeyForm): KeyPolicy | undefined {
  const locale = form.locale.trim();
  const capabilities = customCapabilities.filter(capability => form.capabilities.includes(capability));
  if (!capabilities.length || capabilities.length !== form.capabilities.length ||
    capabilities.some(capability => !keyCapabilityAllowed(capability, locale))) return;
  const parsed = new Date(form.expires);
  if (!form.expires || !Number.isFinite(parsed.getTime()) || localDateTime(parsed.toISOString()) !== form.expires) return;
  const expires = form.original && form.expires === localDateTime(form.original.policy.expires_at)
    ? form.original.policy.expires_at : parsed.toISOString();
  return {capabilities, ...(locale ? {locale} : {}), expires_at: expires};
}
export function mcpLifetime(form: KeyForm, now = Date.now()) {
  const deadline = (form.original ? Date.parse(form.original.created_at) : now) + 30 * 86400000;
  if (deadline <= now) return "closed";
  const expiry = form.original && form.expires === localDateTime(form.original.policy.expires_at)
    ? form.original.policy.expires_at : form.expires;
  return Date.parse(expiry) > deadline ? "long" : "within";
}
export function validKeyForm(form: KeyForm, days: number, now = Date.now()): boolean {
  const policy = keyPolicy(form);
  if (!policy || !Number.isFinite(days) || days < 1 || days > 90) return false;
  const expiry = new Date(policy.expires_at).getTime();
  if (expiry <= now || expiry > now + days * 86400000) return false;
  const old = form.original?.policy;
  if (old && (expiry > new Date(old.expires_at).getTime() || policy.capabilities.some(capability => !old.capabilities.includes(capability)) ||
    old.locale && old.locale !== (policy.locale ?? ""))) return false;
  if (old && policy.capabilities.length === old.capabilities.length && policy.locale === (old.locale || undefined) &&
    expiry === Date.parse(old.expires_at)) return false;
  return !!form.name && form.name.trim() === form.name && [...form.name].length <= 80 && !/[\p{Cc}\u2028\u2029]/u.test(form.name);
}
