export class APIError extends Error {
  constructor(public readonly status: number, message: string, public readonly payload?: unknown) { super(message); }
}

// JSON field values may carry decimals and integers outside JavaScript's exact
// range. Keep their original literals so an unrelated draft edit preserves them.
class ExactNumber {
  constructor(private readonly literal: string) {}
  toString() { return this.literal; }
}

export type JSONInteger = number | ExactNumber;

const tokenPattern = /"(?:[^"\\]|\\[\s\S])*"|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
const exactLiteral = (token: string) => !token.startsWith('"') &&
  (!Number.isSafeInteger(Number(token)) || String(Number(token)) !== token);

export function parseJSON(text: string): unknown {
  // Validate before rewriting tokens so malformed input cannot become valid.
  const checked = JSON.parse(text);
  const tokens = Array.from(text.matchAll(tokenPattern), ([token]) => token);
  if (!tokens.some(exactLiteral)) return checked;
  // Pick a marker absent from decoded strings, including escaped equivalents.
  let prefix = "~pressprout-number~";
  const strings = tokens.filter(token => token.startsWith('"')).map(token => JSON.parse(token) as string);
  while (strings.some(value => value.startsWith(prefix))) prefix += "~";
  const rewritten = text.replace(tokenPattern, token => exactLiteral(token) ? JSON.stringify(prefix + token) : token);
  return JSON.parse(rewritten, (_key, value: unknown) =>
    typeof value === "string" && value.startsWith(prefix) ? new ExactNumber(value.slice(prefix.length)) : value);
}

export function writeJSON(value: unknown, pretty = false, depth = 0): string {
  return serializeJSON(value, pretty, depth, false);
}

/** Stable object-property ordering for content guards; array order and exact numbers stay intact. */
export function canonicalJSON(value: unknown): string {
  return serializeJSON(value, false, 0, true);
}

function serializeJSON(value: unknown, pretty: boolean, depth: number, canonical: boolean): string {
  if (value instanceof ExactNumber) return value.toString();
  const indent = pretty ? `\n${"  ".repeat(depth + 1)}` : "";
  const close = pretty ? `\n${"  ".repeat(depth)}` : "";
  const wrap = (open: string, entries: string[], end: string) => entries.length ? `${open}${indent}${entries.join(`,${indent}`)}${close}${end}` : open + end;
  if (Array.isArray(value)) return wrap("[", value.map(item => serializeJSON(item, pretty, depth + 1, canonical)), "]");
  if (typeof value === "object" && value !== null) {
    const entries = Object.entries(value).filter(([, child]) => child !== undefined);
    if (canonical) entries.sort(([left], [right]) => left < right ? -1 : left > right ? 1 : 0);
    return wrap("{", entries.map(([key, child]) =>
      `${JSON.stringify(key)}:${pretty ? " " : ""}${serializeJSON(child, pretty, depth + 1, canonical)}`), "}");
  }
  return JSON.stringify(value) ?? "null";
}

export const sessionExpired = "pressprout:session-expired";

export async function api<T>(path: string, method = "GET", body?: unknown, version?: JSONInteger | string, signal?: AbortSignal, options?: {acceptLanguage?: string; onETag?: (tag: string | null) => void}): Promise<T> {
  const headers = new Headers({Accept: "application/json"});
  if (options?.acceptLanguage) headers.set("Accept-Language", options.acceptLanguage);
  if (body !== undefined) headers.set("Content-Type", "application/json");
  if (version !== undefined) headers.set("If-Match", `"${version}"`);
  const response = await fetch(`/api/v1${path}`, {method, headers, credentials: "same-origin", body: body === undefined ? undefined : writeJSON(body), signal});
  const raw = await response.text();
  let payload: unknown = null;
  if (raw) {
    try { payload = parseJSON(raw); }
    catch (error) { if (response.ok) throw error; }
  }
  if (!response.ok) {
    if (response.status === 401 && path !== "/session" && typeof window !== "undefined") {
      window.dispatchEvent(new Event(sessionExpired));
    }
    const problem = payload as {detail?: string; title?: string} | null;
    throw new APIError(response.status, problem?.detail ?? problem?.title ?? `Request failed (${response.status}).`, payload);
  }
  options?.onETag?.(response.headers.get("ETag"));
  return payload as T;
}

export function errorText(error: unknown) { return error instanceof Error ? error.message : "The request could not be completed."; }

/** An area capability, each holding its whole area, or agents: connecting an AI agent. */
export type Capability = "content" | "seo" | "publish" | "media" | "menus" | "taxonomy" | "discussion" | "forms" | "themes" |
  "analytics" | "downloads" | "users" | "settings" | "agents" | "admin_bar" | "debug_bar" |
  "view" | "own_content" | "review" | "trash" | "comment";

/** Whether the session can use a capability. */
export function can(session: {capabilities?: readonly string[]} | null | undefined, capability: Capability): boolean {
  return !!session?.capabilities?.includes(capability);
}

/** Whether the session can move articles to Trash or restore them from Trash. */
export function canTrash(session: {capabilities?: readonly string[]} | null | undefined): boolean {
  return can(session, "publish") || can(session, "trash");
}

/** Whether the session holds a capability for the whole site: a grant narrowed to a language does not. */
export function canSiteWide(session: {capabilities?: readonly string[]; locale?: string} | null | undefined, capability: Capability): boolean {
  return can(session, capability) && !session?.locale;
}

export type GardenCapability = "taxonomy" | "users" | "settings" | "seo" | "downloads" | "themes";

/** Whether the session exercises a per-garden capability on one specific garden. */
export function gardenHasCapability(garden: GardenSummary | undefined, capability: GardenCapability): boolean {
  if (!garden) return false;
  switch (capability) {
    case "taxonomy": return Boolean(garden.manages_terms);
    case "users": return Boolean(garden.manages_users);
    case "settings": return Boolean(garden.manages_settings);
    case "seo": return Boolean(garden.manages_seo);
    case "downloads": return Boolean(garden.manages_downloads);
    case "themes": return Boolean(garden.manages_themes);
  }
}

/** Whether the session exercises a per-garden capability on at least one garden. */
export function canAnyGarden(session: {gardens?: readonly GardenSummary[]} | null | undefined, capability: GardenCapability): boolean {
  return Boolean(session?.gardens?.some(garden => gardenHasCapability(garden, capability)));
}

/** Resolves the active garden when it holds capability, else the first garden in session that does. */
export function managedGardenFor(session: {gardens?: readonly GardenSummary[]} | null | undefined, activeGarden: GardenSummary | undefined, capability: GardenCapability): GardenSummary | undefined {
  if (activeGarden && gardenHasCapability(activeGarden, capability)) return activeGarden;
  return session?.gardens?.find(garden => gardenHasCapability(garden, capability));
}

/** Whether the session can read and preview drafts: content, SEO, publishing, view, own_content, review or trash include it. */
export function readsDrafts(session: {capabilities?: readonly string[]} | null | undefined): boolean {
  return can(session, "content") || can(session, "seo") || can(session, "publish") ||
    can(session, "view") || can(session, "own_content") || can(session, "review") || can(session, "trash");
}

/** Whether the session manages public forms and their spam protection. */
export function managesForms(session: {capabilities?: readonly string[]; locale?: string} | null | undefined): boolean {
  return can(session, "settings") || canSiteWide(session, "forms");
}

/** Whether the session can list content types: draft readers, and those who manage types or public forms. */
export function readsTypes(session: {capabilities?: readonly string[]; locale?: string} | null | undefined): boolean {
  return readsDrafts(session) || managesForms(session);
}

export interface SiteUserGrant {
  role: string;
  all_gardens: boolean;
  gardens?: string[];
  all_locales: boolean;
  locales?: string[];
  all_types: boolean;
  types?: string[];
  ends_at?: string;
}

export interface Session {
  username: string; role: string; public_origin: string; locale?: string;
  /** Complete active multi-grant list held by this session. */
  grants?: SiteUserGrant[];
  /** The capabilities this session can use: content, SEO, publishing and discussion within the grant's language,
   * forms within its language, and the other areas only on a grant without a language restriction. */
  capabilities: Capability[];
  ai_assistance?: boolean;
  ai_composition?: boolean;
  ai_image_generation?: boolean;
  ai_media_suggestions?: boolean;
  ai_insertions?: boolean;
  ai_writing_guides?: boolean;
  external_editorial?: boolean;
  remote_mcp?: boolean;
  remote_mcp_disabled_by_restore?: boolean;
  /** The built-in modules that are on (Settings › Modules); their screens, menu entries and panels show only then. */
  modules?: string[];
  /** Linked external analytics provider hubs (google, microsoft, meta, linkedin, etc.) for dynamic submenus. */
  analytics_providers?: string[];
  /** The collaboration module is on: editing presence, holds and live merge in the article editor. */
  live_editing?: boolean;
  can_list_theme_releases?: boolean;
  can_preview?: boolean;
  can_purge?: boolean;
  site_id?: string; user_id?: string;
  environment?: string;
  aegrail_gate?: boolean;
  totp_enrollment_required?: boolean;
  /** The site's General settings for dates (time zone, formats, first weekday), for the calendar and list filters. */
  site_dates?: {time_zone: string; date_format: string; time_format: string; week_start: number};
  /** Active configurable site limits from Settings › Limits. */
  limits?: LimitsSettings;
  max_terms_per_revision?: number;
  max_schema_transfer_bytes?: number;
  max_field_group_transfer_bytes?: number;
  max_library_offset?: number;
  /** The public host's languages (Reading settings): the default is served at /, the others below /<tag>/. */
  site_languages?: SiteLanguages;
  /** Gardens configured on this site; empty or 1 entry hides the desk garden switcher. */
  gardens?: GardenSummary[];
  seo_preview?: {
    title_pattern: string; title_separator: string; description: string; social_title: string; social_description: string;
    site_titles: Record<string, string>; types: Record<string, {title_pattern: string; description: string}>;
  };
}
export interface LimitRange {min: number; max: number; default: number;}
export interface LimitsSettings {
  max_upload_mib: number;
  max_image_megapixels: number;
  max_image_edge_px: number;
  image_quality: number;
  max_svg_kib: number;
  max_download_package_files: number;
  signed_download_link_ttl_minutes: number;
  ai_image_daily_limit: number;
  max_article_blocks: number;
  max_article_body_mib: number;
  max_terms_per_revision: number;
  max_menu_items: number;
  max_menu_depth: number;
  max_page_tree_nodes: number;
  max_page_tree_depth: number;
  max_gardens: number;
  max_announcements: number;
  max_block_patterns: number;
  preview_link_ttl_minutes: number;
  max_campaign_members: number;
  max_content_package_items: number;
  max_wxr_import_mib: number;
  max_form_fields: number;
  form_submissions_per_minute: number;
  max_public_api_page_size: number;
  max_site_locales: number;
  mcp_max_concurrent_calls: number;
  mcp_request_timeout_seconds: number;
  mcp_max_upload_mib: number;
  mcp_max_read_chunk_kib: number;
  agent_inbox_per_connection: number;
  agent_inbox_per_site: number;
  agent_request_ttl_days: number;
  agent_connections_per_user: number;
  agent_max_preview_links: number;
  personal_key_max_days: number;
  desk_session_hours: number;
  article_password_cookie_hours: number;
  invitation_ttl_hours: number;
  password_reset_ttl_minutes: number;
  sign_in_window_minutes: number;
  sign_in_account_attempts: number;
  sign_in_source_attempts: number;
  max_ip_rules_per_list: number;
  html_cache_max_entries: number;
  html_cache_max_mib: number;
  html_cache_max_entry_kib: number;
  image_variant_cache_entries: number;
  image_variant_cache_mib: number;
  seo_overview_scan_limit: number;
  analytics_retention_days: number;
  analytics_search_retention_days: number;
  analytics_term_threshold: number;
  not_found_retention_days: number;
  security_event_retention_days: number;
  job_retention_days: number;
  revision_keep_latest: number;
  revision_keep_days: number;
  version: number;
  updated_at?: string;
}
/** Where a public host serves each language: the default at /, every other language below /<tag>/ or /<code>/. */
export interface SiteLanguages {
  default: string; locales: string[]; codes?: Record<string, string>; trailing_slash?: boolean;
  garden?: {full_address: string; segments_before_language: number};
}
/** A publication garden within the site, as returned by GET /api/v1/session. */
export interface GardenSummary {
  garden_id: string; key: string; name: string; main: boolean;
  /** This account may create and change the categories and tags of the garden. */
  manages_terms?: boolean;
  /** This account may manage user grants inside this garden. */
  manages_users?: boolean;
  /** This account may manage reading settings and site options for this garden. */
  manages_settings?: boolean;
  /** This account may manage redirects and SEO settings for this garden. */
  manages_seo?: boolean;
  /** This account may manage downloads in this garden. */
  manages_downloads?: boolean;
  /** This account may manage themes in this garden. */
  manages_themes?: boolean;
  parent_garden_id?: string; address: string; full_address: string;
  segments_before_language: number; state: string; effective_state: string;
  all_types: boolean; type_ids?: string[];
  layout?: string; token_set?: string; navigation?: "" | "tree" | "menu" | "none"; menu_key?: string;
  effective_layout?: string; effective_token_set?: string; effective_navigation?: "" | "tree" | "menu" | "none"; effective_menu_key?: string;
  languages: {default: string; locales: string[]; codes?: Record<string, string>};
}
/** A registered type; settings appear once an operator saved them (desk menu, labels, editor boxes). */
export interface ContentType {type_id: string; key: string; label: string; namespace?: string; settings?: TypeSettings;}
export interface TypeSettings {
  singular_label?: string; plural_label?: string; menu_label?: string; all_items_label?: string; add_new_label?: string; description?: string;
  hide_from_menu?: boolean; menu_position?: number; menu_icon?: string; supports?: string[];
  /** The editor new and switchable articles of this type start in; absent means "classic". */
  editor?: "classic" | "block";
  /** Suggests new articles' paths, such as "/{locale}/{base}/{slug}" (Settings › Permalinks). */
  path_template?: string;
  /** The type has no public archive. */
  archive_disabled?: boolean;
  /** The archive lives at /{locale}/{slug} instead of /_pressprout/{locale}/archive/{namespace}/{key}. */
  archive_slug?: string;
}
export interface ArticleLinkSummary {content_id: string; type_id: string; locale: string; title: string;}
export interface MediaVersion {
  file_id: string; version_id: string; name: string; bytes: number; detected_type: string; created_at?: string; editorial: boolean;
  garden_id?: string; all_gardens?: boolean;
  featured_rendition?: boolean; inline_rendition?: boolean; public_video?: boolean;
}
export type ReferenceEditor = "article" | "image" | "file" | "video";
export interface ArticleSummary extends ArticleLinkSummary {
  garden_id?: string;
  translation_group_id?: string;
  type_key?: string;
  version: number; draft_revision: number; published_revision?: number; generation?: number; visibility?: string; path?: string;
  public_url?: string;
  last_path?: string; last_path_taken?: boolean;
  trashed?: boolean;
}
export interface WordPressAttribution {author_id?: string; published_at?: string;}
/** A picture of a revision without a released public copy, so visitors do not see it. */
export interface UnpreparedPicture {version_id: string; placement: "cover" | "content"; can_prepare: boolean; name?: string;}
export interface HiddenRichField {value_id: string; field_id: string; field_key: string; label?: string;}
export interface Article extends ArticleSummary {slug: string; body: unknown; values: unknown; schema_version: number; shared_edition_id?: string; term_ids?: string[]; dropped_term_ids?: string[]; layout_key?: string; featured_image_version_id?: string | null; wordpress_attribution?: WordPressAttribution; module_overrides?: Record<string, number>; publication_event_id?: string; hidden_rich_text_fields?: HiddenRichField[]; unprepared_pictures?: UnpreparedPicture[]; can_edit?: boolean; can_publish?: boolean; can_edit_seo?: boolean;}
export interface ArticleLayout {key: string; label: string;}
export interface ThemeRelease {id: string; version: string; digest: string;}
export interface ThemeSelection {
  generation: JSONInteger;
  active: ThemeRelease | null;
  previous: ThemeRelease | null;
  actor_id?: string;
  garden_id?: string;
  inherited?: boolean;
  inherited_from_garden_id?: string;
  own_active?: ThemeRelease | null;
}
export interface NotFoundReport {
  enabled: boolean;
  items: {path: string; hits: number; last_seen: string}[];
}
export interface FieldPredicate {field_id: string; operator: "==" | "!=" | "==empty" | "!=empty" | "unchecked"; value?: string;}
export type FieldConditions = FieldPredicate[][];
export type EditorDefault = string | boolean | string[];
export interface ConditionalFieldDefault {when: FieldConditions; value: EditorDefault;}
export interface FieldTab {group_id: string; id: string; label: string; placement: "top" | "left";}
export interface Field {id: string; key: string; label?: string; instructions?: string; retired?: boolean; group?: string; kind: string; parent_id?: string; layout?: string; required?: boolean; required_to_publish?: boolean; min_rows?: number; max_rows?: number; layout_min_rows?: number; layout_max_rows?: number; max_length?: number; min_value?: string; max_value?: string; filterable?: boolean; public?: boolean; visibility?: "private" | "theme_only" | "public_api"; searchable?: boolean; one_layout?: boolean; translation_policy?: string; choices?: {value: string; label: string}[]; choice_list?: boolean; conditions?: FieldConditions; text_editor?: "textarea" | "code" | "html_source" | "color"; reference_editor?: ReferenceEditor; reference_list?: boolean; fallback_default_locale?: boolean; target_types?: string[]; editor_tab?: FieldTab; editor_default?: EditorDefault; conditional_defaults?: ConditionalFieldDefault[]; presentation?: FieldPresentation;}
/** How the desk draws a field (editor-only, except format and range bounds, which also check values). */
export interface FieldPresentation {
  hidden?: boolean;
  control?: "select" | "radio" | "button_group" | "checkboxes" | "checkbox" | "switch" | "range" | "message";
  format?: "email" | "url" | "time" | "link";
  width?: number; placeholder?: string; prepend?: string; append?: string; on_text?: string; off_text?: string; message?: string;
  range_min?: string; range_max?: string; range_step?: string;
  row_layout?: "block" | "table" | "row"; row_title?: string; button_label?: string; thumbnail?: LayoutThumbnail; description?: string;
}
export const layoutThumbnails = ["hero", "cards", "accordion", "benefits", "cta", "slider", "stats", "tabs", "text-image", "quote", "list", "form", "gallery", "text"] as const;
export type LayoutThumbnail = typeof layoutThumbnails[number];
/** A box of a content type's fields on the edit screen, like an ACF field group. */
export interface SchemaFieldGroup {
  key: string; title?: string; description?: string;
  /** Under the body editor (default), between the title and the body editor, or in the sidebar. */
  position?: "normal" | "after_title" | "side";
  order?: number; collapsed?: boolean; style?: "boxed" | "seamless"; label_placement?: "top" | "left";
}
export interface Definition {site_id: string; type_id: string; namespace: string; key: string; label: string; fields: Field[]; groups?: SchemaFieldGroup[];}
export interface SchemaWarning {code: string; old_key?: string; new_key?: string; affected_published_count?: number; message: string;}
export interface TypeSchema {version: number; definition: Definition; update?: {phase: string; target_version: number; definition: Definition}; warnings?: SchemaWarning[];}
