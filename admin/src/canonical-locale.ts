/** A BCP 47 tag in canonical form, or "" when the text is not one. */
export function canonicalLocale(value: string): string {
  const trimmed = value.trim();
  if (!trimmed || trimmed.length > 35 || !/^[A-Za-z0-9-]+$/.test(trimmed)) return "";
  try {
    return Intl.getCanonicalLocales(trimmed)[0] ?? "";
  } catch {
    return "";
  }
}
