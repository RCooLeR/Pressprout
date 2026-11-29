// Permalink templates and type archive addresses, with the same rules as the server
// (internal/storage/type_archive.go). A template only suggests a path: the Publish box and imports
// offer it, and a published article moves only when someone publishes it at the new path.
import type {ContentType, TypeSettings} from "../../api";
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

export function validPathTemplate(template: string) {
  if (!template) return true;
  if (template.length > 200 || !template.startsWith("/{locale}/") || template.endsWith("/") || template.split("{slug}").length !== 2) return false;
  const tokens = template.match(/\{[^{}]*\}/g) ?? [];
  if (tokens.some(token => !(pathTemplateTokens as readonly string[]).includes(token))) return false;
  if (/[{}]/.test(template.replace(/\{[^{}]*\}/g, ""))) return false;
  const sample = expandPathTemplate(template, {locale: "uk", base: "library/books", typeKey: "book", slug: "sample", date: new Date(Date.UTC(2026, 10, 28))});
  return sample !== "" && sample.startsWith("/uk/");
}

export interface PathValues {
  locale: string; base?: string; typeKey?: string; slug: string; date?: Date;
  /** The site's time zone for {year}, {month} and {day}; UTC when absent. */
  timeZone?: string;
}

/** Fills a template; "" when a value is missing or the result is not a valid path. */
export function expandPathTemplate(template: string, values: PathValues) {
  const pattern = template || defaultPathTemplate;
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
export function suggestedArticlePath(type: ContentType | undefined, locale: string, slug: string, timeZone?: string, date?: Date) {
  return expandPathTemplate(type?.settings?.path_template ?? "", {locale, slug, date, timeZone, typeKey: type?.key, base: type?.settings?.archive_slug});
}

/** Where the type's archive lives in locale: "" when the type has none. */
export function typeArchivePath(type: ContentType, locale = "{locale}") {
  if (type.settings?.archive_disabled) return "";
  if (type.settings?.archive_slug) return `/${locale}/${type.settings.archive_slug}`;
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
