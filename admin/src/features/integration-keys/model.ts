import {formReviewOperation, draftCreationOperation, translationCreationOperation, wholeSiteOperation} from "../admin-operations/model";

export interface KeyScope {locale?: string; type_id?: string; content_id?: string;}
export interface KeyPolicy {operations: string[]; scope: KeyScope; expires_at: string;}
export interface IntegrationKey {
  id: string; owner_id: string; name: string; version: number;
  status: "active" | "expired" | "revoked" | "owner_changed" | "restore_disarmed" | "owner_erased";
  policy: KeyPolicy; operation_versions?: Record<string, number>; created_at: string; updated_at: string; revoked_at?: string; last_used_at?: string;
}
export interface KeyPage {
  available: boolean; unavailable_reason?: "https_required"; can_create_read: boolean; can_create_history: boolean; can_create_save: boolean;
  items: IntegrationKey[]; next?: string;
  limits: {max_active_per_owner: number; max_active_per_site: number; max_expiry_days: number; max_retained_per_owner: number; max_retained_per_site: number};
}
export interface IssuedKey {key: IntegrationKey; credential: string;}
export interface KeyForm {name: string; read: boolean; history: boolean; save: boolean; adminOperations: string[]; locale: string; type: string; content: string; expires: string; original?: IntegrationKey;}

export function localDateTime(instant: string): string {
  const date = new Date(instant);
  const part = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${part(date.getMonth()+1)}-${part(date.getDate())}T${part(date.getHours())}:${part(date.getMinutes())}`;
}
export function editKey(key?: IntegrationKey): KeyForm {
  return {name: key?.name ?? "", read: key?.policy.operations.includes("article") ?? true,
    history: key?.policy.operations.includes("history") ?? false, save: key?.policy.operations.includes("save") ?? false,
    adminOperations: key?.policy.operations.filter(operation => !["article", "history", "save"].includes(operation)) ?? [],
    locale: key?.policy.scope.locale ?? "", type: key?.policy.scope.type_id ?? "", content: key?.policy.scope.content_id ?? "",
    expires: key ? localDateTime(key.policy.expires_at) : "", original: key};
}
export function keyPolicy(form: KeyForm): KeyPolicy | undefined {
  if (form.adminOperations.includes("listTaxonomyTerms") && (form.type || form.content) ||
    form.adminOperations.some(id => draftCreationOperation(id) || formReviewOperation(id)) && form.content ||
    form.adminOperations.some(translationCreationOperation) && form.locale ||
    form.save && !form.read || form.adminOperations.some(wholeSiteOperation) && (form.locale || form.type || form.content)) return;
  const operations: KeyPolicy["operations"] = [];
  if (form.read) operations.push("article");
  if (form.history) operations.push("history");
  if (form.save) operations.push("save");
  operations.push(...form.adminOperations);
  if (!operations.length || operations.length > 1024 || new Set(operations).size !== operations.length) return;
  const parsed = new Date(form.expires);
  if (!form.expires || !Number.isFinite(parsed.getTime()) || localDateTime(parsed.toISOString()) !== form.expires) return;
  const expires = form.original && form.expires === localDateTime(form.original.policy.expires_at)
    ? form.original.policy.expires_at : parsed.toISOString();
  return {operations,
    scope: {locale: form.locale || undefined, type_id: form.type || undefined, content_id: form.content || undefined}, expires_at: expires};
}
export function validKeyForm(form: KeyForm, days: number, now = Date.now()): boolean {
  const policy = keyPolicy(form);
  if (!policy || !Number.isFinite(days) || days < 1 || days > 90) return false;
  const expiry = new Date(policy.expires_at).getTime();
  if (expiry <= now || expiry > now + days * 86400000) return false;
  const old = form.original?.policy;
  if (old && (expiry > new Date(old.expires_at).getTime() || policy.operations.some(operation => !old.operations.includes(operation)) ||
    old.scope.locale && old.scope.locale !== form.locale || old.scope.type_id && old.scope.type_id !== form.type ||
    old.scope.content_id && old.scope.content_id !== form.content)) return false;
  return !!form.name && form.name.trim() === form.name && [...form.name].length <= 80 && !/[\p{Cc}\u2028\u2029]/u.test(form.name);
}
