import type {MenuSummary} from "./menus-api";

// Addresses and labels the menus screens share.

/** The name operators see for a theme location: the theme's label, the desk's own name for the
 * built-in primary location, or undefined to show the key alone. */
export function locationLabel(location: {location: string; label?: string}, primary: string): string | undefined {
  return location.label || (location.location === "primary" ? primary : undefined);
}

/** /admin/menus edits one menu of the language in ?locale=. */
export const menusPath = "menus";
/** /admin/menus/locations chooses the menu each theme location shows. */
export const locationsPath = "menus/locations";

export function canonicalLocale(value: string | null): string | undefined {
  if (!value) return undefined;
  try {
    const locale = Intl.getCanonicalLocales(value.trim())[0];
    return locale && locale.length <= 35 ? locale : undefined;
  } catch {
    return undefined;
  }
}

/** The language's own name ("Українська", "Polski"), for the language pills. */
export function languageName(locale: string): string {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(locale);
    return name ? name.charAt(0).toLocaleUpperCase(locale) + name.slice(1) : locale;
  } catch {
    return locale;
  }
}

/** "Main menu (primary)", or the key alone for an unnamed menu. */
export function menuLabel(menu: Pick<MenuSummary, "key" | "name">) {
  return menu.name ? `${menu.name} (${menu.key})` : menu.key;
}
