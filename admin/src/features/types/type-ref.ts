import type {ContentType} from "../../api";

type TypeRef = Pick<ContentType, "type_id" | "key" | "namespace">;

/** The type's namespace, defaulting to "core" for built-in types whose summary omits it. */
export function typeNamespace(type: Pick<TypeRef, "namespace">): string {
  return type.namespace || "core";
}

/** True when two or more registered types on the site share this type's short key. */
export function hasDuplicateTypeKey(type: Pick<TypeRef, "key">, types: readonly Pick<TypeRef, "key">[]): boolean {
  let count = 0;
  for (const candidate of types) {
    if (candidate.key === type.key && ++count > 1) return true;
  }
  return false;
}

/**
 * The `?type=` address parameter for a content type: the short key when unique on the site,
 * or `<namespace>/<key>` when another type shares the key. Sites without duplicate keys keep
 * the short addresses and bookmarks they have today.
 */
export function typeQueryValue(type: Pick<TypeRef, "key" | "namespace">, types: readonly Pick<TypeRef, "key">[]): string {
  return hasDuplicateTypeKey(type, types) ? `${typeNamespace(type)}/${type.key}` : type.key;
}

/** Appends `<namespace>/<key>` when another type on the site shares this key, so controls distinguish them. */
export function typeDisambiguatedLabel(label: string, type: Pick<TypeRef, "key" | "namespace">, types: readonly Pick<TypeRef, "key">[]): string {
  return hasDuplicateTypeKey(type, types) ? `${label} (${typeNamespace(type)}/${type.key})` : label;
}

export type ResolvedTypeQuery<T extends TypeRef = ContentType> =
  | {status: "none"}
  | {status: "matched"; type: T}
  | {status: "ambiguous"; key: string; matches: T[]}
  | {status: "unknown"; raw: string};

/**
 * Resolves a desk `?type=` value (`<key>` or `<namespace>/<key>`) against the site's types.
 * An ambiguous short key matches no type so callers can ask the reader to choose instead of
 * silently opening the first match.
 */
export function resolveTypeQuery<T extends TypeRef>(raw: string | undefined, types: readonly T[]): ResolvedTypeQuery<T> {
  const value = (raw ?? "").trim();
  if (!value) return {status: "none"};
  const slash = value.indexOf("/");
  if (slash >= 0) {
    const namespace = value.slice(0, slash);
    const key = value.slice(slash + 1);
    const match = namespace && key ? types.find(type => typeNamespace(type) === namespace && type.key === key) : undefined;
    return match ? {status: "matched", type: match} : {status: "unknown", raw: value};
  }
  const matches = types.filter(type => type.key === value);
  if (matches.length === 1) return {status: "matched", type: matches[0]};
  if (matches.length > 1) return {status: "ambiguous", key: value, matches};
  return {status: "unknown", raw: value};
}
