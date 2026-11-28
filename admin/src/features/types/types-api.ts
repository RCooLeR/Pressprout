// Requests of the Content types feature: type settings, type schemas and the field groups of the
// other locations (options pages, taxonomy terms, user profiles).
import {api} from "../../api";
import type {ContentType, Definition, Field, SchemaFieldGroup, TypeSchema, TypeSettings} from "../../api";

export type {TypeSettings};

export interface TypeSettingsStatus {type_id: string; version: number; settings: TypeSettings}

/** Where a field group's fields appear. A content type's group is its schema (key = type ID). */
export type GroupLocation = "type" | "options" | "category" | "tag" | "users";
export const groupLocations: readonly GroupLocation[] = ["type", "options", "category", "tag", "users"];
export const privateLocations: readonly Exclude<GroupLocation, "type">[] = ["options", "category", "tag", "users"];

export interface GroupRef {location: GroupLocation; key: string}

export interface FieldGroupSummary extends GroupRef {
  title: string;
  version?: number;
  /** For type groups: the type it belongs to. */
  type?: ContentType;
}

/** A field group as the builder edits it. */
export interface LoadedGroup extends GroupRef {
  title: string;
  version: number;
  fields: Field[];
  /** The full type definition, for type groups. */
  definition?: Definition;
  /** A content type's edit screen boxes (its schema's field groups); empty means one box. */
  groups?: SchemaFieldGroup[];
  fieldAccess?: TypeSchema["field_access"];
}

interface FieldGroupDocument {location: GroupLocation; key: string; title: string; version: number; fields: Field[]}

/** The editor boxes a type can switch off, in the order the settings screen lists them. */
export const typeSupports = ["editor", "featured_image", "categories", "tags", "seo", "discussion"] as const;
export type TypeSupport = typeof typeSupports[number];

export const groupKey = /^[a-z][a-z0-9-]{0,63}$/;

export function readTypeSettings(typeID: string, signal?: AbortSignal) {
  return api<TypeSettingsStatus>(`/types/${encodeURIComponent(typeID)}/settings`, "GET", undefined, undefined, signal);
}

export function saveTypeSettings(typeID: string, version: number, settings: TypeSettings) {
  return api<TypeSettingsStatus>(`/types/${encodeURIComponent(typeID)}/settings`, "PUT", settings, version);
}

export function readTypeSchema(typeID: string, signal?: AbortSignal) {
  return api<TypeSchema>(`/types/${encodeURIComponent(typeID)}`, "GET", undefined, undefined, signal);
}

export function groupFromSchema(schema: TypeSchema): LoadedGroup {
  return {location: "type", key: schema.definition.type_id, title: schema.definition.label, version: schema.version,
    fields: schema.definition.fields ?? [], definition: schema.definition, fieldAccess: schema.field_access, groups: schema.definition.groups ?? []};
}

export async function readGroup(ref: GroupRef, signal?: AbortSignal): Promise<LoadedGroup> {
  if (ref.location === "type") return groupFromSchema(await readTypeSchema(ref.key, signal));
  const document = await api<FieldGroupDocument>(`/field-groups/${ref.location}/${encodeURIComponent(ref.key)}`, "GET", undefined, undefined, signal);
  return {...ref, title: document.title, version: document.version, fields: document.fields ?? []};
}

/** Saves a group; version 0 creates a group outside a content type. */
export async function saveGroup(group: LoadedGroup, title: string, fields: Field[], groups?: SchemaFieldGroup[]): Promise<LoadedGroup> {
  if (group.location === "type") {
    if (!group.definition) throw new Error("A content type schema needs its definition.");
    return groupFromSchema(await api<TypeSchema>(`/types/${encodeURIComponent(group.key)}`, "PUT",
      {...group.definition, fields, groups: groups?.length ? groups : undefined}, group.version));
  }
  const document = await api<FieldGroupDocument>(`/field-groups/${group.location}/${encodeURIComponent(group.key)}`, "PUT",
    {title, fields}, group.version);
  return {...group, title: document.title, version: document.version, fields: document.fields ?? []};
}

interface Page<T> {items: T[]; next?: string}

async function allPages<T extends {key: string}>(path: string, signal?: AbortSignal): Promise<T[]> {
  const items: T[] = [];
  let after = "";
  // Ten pages of a hundred groups is far beyond what a site defines by hand.
  for (let page = 0; page < 10; page++) {
    const result = await api<Page<T>>(`${path}?limit=100${after ? `&after=${encodeURIComponent(after)}` : ""}`, "GET", undefined, undefined, signal);
    items.push(...result.items);
    if (!result.next) break;
    after = result.next;
  }
  return items;
}

/** The field groups outside content types, each location read on its own. */
export async function listPrivateGroups(signal?: AbortSignal): Promise<FieldGroupSummary[]> {
  const [options, categories, tags, users] = await Promise.all([
    allPages<{key: string; title: string; version: number}>("/options", signal),
    allPages<{key: string; title: string; version: number}>("/taxonomy/field-groups/category", signal),
    allPages<{key: string; title: string; version: number}>("/taxonomy/field-groups/tag", signal),
    allPages<{key: string; title: string; version: number}>("/user-field-groups", signal),
  ]);
  const summaries = (location: GroupLocation, items: {key: string; title: string; version: number}[]) =>
    items.map(item => ({location, key: item.key, title: item.title, version: item.version}));
  return [...summaries("options", options), ...summaries("category", categories), ...summaries("tag", tags), ...summaries("users", users)];
}

export function registerType(identity: {type_id: string; label: string; namespace: string; key: string}) {
  return api<TypeSchema>("/types", "POST", {...identity, fields: []});
}

/** The address of a field group's builder. */
export function groupPath(ref: GroupRef) {
  return `types/fields/${ref.location}/${encodeURIComponent(ref.key)}`;
}

export function parseGroupPath(rest: string): GroupRef | undefined {
  const [location, key, ...extra] = rest.split("/");
  if (extra.length || !key || !(groupLocations as readonly string[]).includes(location)) return undefined;
  const decoded = decodeURIComponent(key);
  if (location === "type" ? !/^[0-9a-f-]{36}$/i.test(decoded) : !groupKey.test(decoded)) return undefined;
  return {location: location as GroupLocation, key: decoded};
}
