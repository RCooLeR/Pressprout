// Keep Unicode names readable; the API remains authoritative for slug validation.
export function suggestTermSlug(label: string): string {
  return label.normalize("NFC").trim().toLocaleLowerCase().replace(/[^\p{L}\p{N}\p{M}_-]+/gu, "-").replace(/^-+|-+$/g, "");
}

export const normalizedTerm = (name: string) => name.normalize("NFC").trim().toLocaleLowerCase();

/** Preflight the whole batch before creating even its first missing tag. */
export function planTags(text: string, selected: ReadonlySet<string>, available: ReadonlyMap<string, {term_id: string} | null>) {
  const names = new Map<string, string>();
  const ids = new Set(selected);
  let missing = 0;
  for (const part of text.split(",")) {
    const key = normalizedTerm(part);
    if (!key || names.has(key)) continue;
    names.set(key, part.trim());
    const term = available.get(key);
    if (term) ids.add(term.term_id);
    else missing++;
  }
  return {names: [...names.values()], count: ids.size + missing};
}
