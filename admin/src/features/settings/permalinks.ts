// Permalink templates and type archive addresses, with the same rules as the server
// (internal/storage/type_archive.go). A template only suggests a path: the Publish box and imports
// offer it, and a published article moves only when someone publishes it at the new path.
import type {ContentType, SiteLanguages, TypeSettings} from "../../api";
import {zonedParts} from "./date-format";

export const pathTemplateTokens = ["{locale}", "{base}", "{type}", "{slug}", "{year}", "{month}", "{day}"] as const;
export const defaultPathTemplate = "/{locale}/{slug}";
/** The structures WordPress offers, written as Pressprout templates. */
export const pathTemplatePresets = [
  {template: "/{locale}/{slug}", label: "Post name"},
  {template: "/{locale}/{base}/{slug}", label: "Archive slug and name"},
  {template: "/{locale}/{year}/{month}/{day}/{slug}", label: "Day and name"},
  {template: "/{locale}/{year}/{month}/{slug}", label: "Month and name"},
] as const;
export const maxArchiveSlugBytes = 200;

const bytes = (value: string) => new TextEncoder().encode(value).length;

/** One path segment as the server's route normalizer accepts it. */
function validSegment(segment: string) {
  let value: string;
  try { value = decodeURIComponent(segment); } catch { return false; }
  return value !== "" && value !== "." && value !== ".." && !/[/\\%?#]/.test(value) && !/\p{Cc}/u.test(value) && value.normalize("NFC") === value;
}

/** A path below the locale such as books or library/books. */
export function validArchiveSlug(slug: string) {
  if (!slug) return true;
  return bytes(slug) <= maxArchiveSlugBytes && !slug.startsWith("_") && !slug.startsWith("/") && !slug.endsWith("/") &&
    slug.split("/").every(validSegment);
}

/** An optional short URL address code for a non-default language (lowercase letters, digits, single interior hyphens, 1-32 chars). */
export function validAddressCode(code: string) {
  if (!code) return true;
  return code.length <= 32 && /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(code) && !code.includes("--");
}

const platformFirstSegments = new Set([
  "_pressprout", "_media", "theme-assets", "download", "preview", "admin", "api", "oauth", "mcp",
  "login", "robots.txt", "llms.txt", "favicon.ico", ".well-known",
]);

function hasFileExtension(path: string) {
  const clean = path.endsWith("/") ? path.slice(0, -1) : path;
  const last = clean.slice(clean.lastIndexOf("/") + 1);
  const dot = last.lastIndexOf(".");
  if (dot <= 0 || dot >= last.length - 1) return false;
  const ext = last.slice(dot + 1);
  return ext.length <= 8 && /^[a-zA-Z0-9]+$/.test(ext);
}

/** Formats an inside path (decoded, no trailing slash, real BCP 47 tag first) into its public display path. */
export function publicPathDisplay(insidePath: string, languages?: SiteLanguages): string {
  if (!insidePath || !insidePath.startsWith("/")) return insidePath;
  const trailing = languages?.trailing_slash !== false;
  const gardenSegs = languages?.garden?.full_address
    ? languages.garden.full_address.replace(/^\/+|\/+$/g, "").split("/").filter(Boolean)
    : [];
  const segsBefore = Math.max(0, Math.min(languages?.garden?.segments_before_language ?? 0, gardenSegs.length));

  if (insidePath === "/") {
    if (gardenSegs.length === 0) return "/";
    return "/" + gardenSegs.join("/") + (trailing ? "/" : "");
  }
  const trimmed = insidePath.endsWith("/") ? insidePath.slice(0, -1) : insidePath;
  const parts = trimmed.slice(1).split("/");
  if (platformFirstSegments.has(parts[0].toLowerCase())) return trimmed;

  // Detect non-default language prefix at parts[0].
  let langSegment = "";
  let tail = parts;
  if (parts[0] && languages?.locales?.includes(parts[0]) && parts[0] !== languages.default) {
    langSegment = languages.codes?.[parts[0]] || parts[0];
    tail = parts.slice(1);
  } else if (parts[0] && languages?.codes?.[parts[0]] && parts[0] !== languages.default) {
    langSegment = languages.codes[parts[0]];
    tail = parts.slice(1);
  }

  const out: string[] = [];
  if (gardenSegs.length > 0) {
    if (langSegment) {
      out.push(...gardenSegs.slice(0, segsBefore), langSegment, ...gardenSegs.slice(segsBefore), ...tail);
    } else {
      out.push(...gardenSegs, ...tail);
    }
  } else if (langSegment) {
    out.push(langSegment, ...tail);
  } else {
    out.push(...tail);
  }
  const joined = "/" + out.join("/");
  if (trailing && !hasFileExtension(joined)) return joined + "/";
  return joined;
}

/** Builds a SiteLanguages view tailored to one garden of the session (falling back to session.site_languages). */
export function siteLanguagesForGarden(session: {site_languages?: SiteLanguages; gardens?: readonly {garden_id: string; full_address: string; segments_before_language: number; languages: {default: string; locales: string[]; codes?: Record<string, string>}}[]}, gardenID?: string): SiteLanguages | undefined {
  if (!gardenID || !session.gardens?.length) return session.site_languages;
  const garden = session.gardens.find(g => g.garden_id === gardenID);
  if (!garden) return session.site_languages;
  return {
    default: garden.languages.default,
    locales: garden.languages.locales,
    codes: garden.languages.codes,
    trailing_slash: session.site_languages?.trailing_slash,
    garden: garden.full_address && garden.full_address !== "/"
      ? {full_address: garden.full_address, segments_before_language: garden.segments_before_language}
      : undefined,
  };
}

type LanguageSession = Parameters<typeof siteLanguagesForGarden>[0];

/**
 * The languages of a garden to choose from, its default first; the main garden's without one. The session
 * has them for every account, while the reading settings are only for those who hold the settings right.
 */
export function languageChoices(session: LanguageSession, gardenID?: string): string[] {
  const languages = siteLanguagesForGarden(session, gardenID);
  return languages ? [...new Set([languages.default, ...languages.locales])] : [];
}

/** The languages of every garden together, the main garden's first, for what belongs to no single one. */
export function allLanguageChoices(session: LanguageSession): string[] {
  return [...new Set([...languageChoices(session), ...(session.gardens ?? []).flatMap(garden => garden.languages.locales)])];
}

/** Safely joins origin and an inside path formatted with publicPathDisplay. */
export function publicURLDisplay(origin: string | undefined, insidePath: string | undefined, languages?: SiteLanguages): string | undefined {
  if (!origin || !insidePath || !insidePath.startsWith("/") || insidePath.startsWith("//")) return undefined;
  try {
    const display = publicPathDisplay(insidePath, languages);
    const encoded = display.split("/").map(encodeURIComponent).join("/");
    return new URL(encoded, origin).href;
  } catch {
    return undefined;
  }
}

export function validPathTemplate(template: string) {
  if (!template) return true;
  if (template.length > 200 || !template.startsWith("/{locale}/") || template.endsWith("/") || template.split("{slug}").length !== 2) return false;
  const tokens = template.match(/\{[^{}]*\}/g) ?? [];
  if (tokens.some(token => !(pathTemplateTokens as readonly string[]).includes(token))) return false;
  if (/[{}]/.test(template.replace(/\{[^{}]*\}/g, ""))) return false;
  const sample = {base: "library/books", typeKey: "book", slug: "sample", date: new Date(Date.UTC(2026, 10, 28)), defaultLocale: "en"};
  const other = expandPathTemplate(template, {...sample, locale: "uk"});
  return other.startsWith("/uk/") && expandPathTemplate(template, {...sample, locale: "en"}) !== "";
}

export interface PathValues {
  locale: string; base?: string; typeKey?: string; slug: string; date?: Date;
  /** The host's default language: its paths leave out the /{locale} segment. */
  defaultLocale?: string;
  /** The site's time zone for {year}, {month} and {day}; UTC when absent. */
  timeZone?: string;
}

/** Fills a template; "" when a value is missing or the result is not a valid path. {locale} is the language prefix, empty in the default language. */
export function expandPathTemplate(template: string, values: PathValues) {
  const written = template || defaultPathTemplate;
  const pattern = values.locale === values.defaultLocale ? written.replace("/{locale}", "") : written;
  const slug = values.slug.trim();
  const base = values.base || values.typeKey || "";
  if (!values.locale || !slug || slug.includes("/")) return "";
  if (pattern.includes("{base}") && !base) return "";
  if (pattern.includes("{type}") && !values.typeKey) return "";
  const day = zonedParts(values.date ?? new Date(), values.timeZone || "UTC");
  const two = (value: number) => String(value).padStart(2, "0");
  const path = pattern.replaceAll("{locale}", values.locale).replaceAll("{base}", base).replaceAll("{type}", values.typeKey ?? "")
    .replaceAll("{slug}", slug).replaceAll("{year}", String(day.year)).replaceAll("{month}", two(day.month)).replaceAll("{day}", two(day.day));
  const segments = path.slice(1).split("/");
  if (!path.startsWith("/") || bytes(path) > 512 || !segments.every(validSegment)) return "";
  return path;
}

/** The path the type's template suggests for an article, or "" when it cannot. */
export function suggestedArticlePath(type: ContentType | undefined, locale: string, slug: string, timeZone?: string, date?: Date, defaultLocale?: string) {
  return expandPathTemplate(type?.settings?.path_template ?? "", {locale, slug, date, timeZone, defaultLocale, typeKey: type?.key,
    base: type?.settings?.archive_slug});
}

/** The host's default language and another of its languages, for address examples. */
export function exampleLanguages(languages?: SiteLanguages): {main: string; other?: string} {
  const main = languages?.default ?? "en";
  return {main, other: languages?.locales.find(locale => locale !== main)};
}

/** Where the type's archive lives in locale: "" when the type has none. A slug lives at /{slug} in the default language. */
export function typeArchivePath(type: ContentType, locale = "{locale}", defaultLocale?: string, languages?: SiteLanguages) {
  if (type.settings?.archive_disabled) return "";
  if (type.settings?.archive_slug) {
    const inside = locale === defaultLocale ? `/${type.settings.archive_slug}` : `/${locale}/${type.settings.archive_slug}`;
    return languages ? publicPathDisplay(inside, languages) : inside;
  }
  return `/_pressprout/${locale}/archive/${type.namespace ?? ""}/${type.key}`;
}

/** The permalink fields of a settings document that differ from the defaults. */
export function cleanPermalinkSettings(settings: TypeSettings): TypeSettings {
  const clean: TypeSettings = {};
  if (settings.path_template && settings.path_template !== defaultPathTemplate) clean.path_template = settings.path_template;
  if (settings.archive_disabled) clean.archive_disabled = true;
  else if (settings.archive_slug) clean.archive_slug = settings.archive_slug;
  return clean;
}

/** The first permalink problem of a settings document, as a settings message key. */
export function permalinkProblem(settings: TypeSettings): "" | "Use a template that starts with /{locale}/ and contains {slug} once." |
  "Use a path such as books or library/books, without slashes at either end." {
  if (!validPathTemplate(settings.path_template ?? "")) return "Use a template that starts with /{locale}/ and contains {slug} once.";
  if (!validArchiveSlug(settings.archive_slug ?? "")) return "Use a path such as books or library/books, without slashes at either end.";
  return "";
}
