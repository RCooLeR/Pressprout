// Keep Unicode names readable; the API remains authoritative for slug validation.
export function suggestTermSlug(label: string): string {
  return label.normalize("NFC").trim().toLocaleLowerCase().replace(/[^\p{L}\p{N}\p{M}_-]+/gu, "-").replace(/^-+|-+$/g, "");
}
