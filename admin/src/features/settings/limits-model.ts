import type {LimitRange, LimitsSettings} from "../../api";
import type {limitsMessages} from "./limits-messages";

export const limitsTabs = ["media", "content", "publishing", "agents", "security", "performance"] as const;
export type LimitsTab = typeof limitsTabs[number];
export const limitsTab = (value: string | null): LimitsTab => limitsTabs.find(tab => tab === value) ?? "media";

export type LimitFieldKey = Exclude<keyof LimitsSettings, "version" | "updated_at">;
export type LimitsDraft = Record<LimitFieldKey, string>;

export interface LimitsResponse {
  settings: LimitsSettings;
  defaults: LimitsSettings;
  bounds: Record<LimitFieldKey, LimitRange>;
}

export type LimitsMessageKey = keyof typeof limitsMessages;
export type LimitUnitKey = "MiB" | "KiB" | "MP" | "px" | "minutes" | "seconds" | "hours" | "days";

export interface LimitFieldSpec {
  key: LimitFieldKey;
  tab: LimitsTab;
  label: LimitsMessageKey;
  description: LimitsMessageKey;
  unit?: LimitUnitKey;
}

export const limitsTabLabels: Record<LimitsTab, LimitsMessageKey> = {
  media: "Media & Downloads",
  content: "Content & Structure",
  publishing: "Publishing & Imports",
  agents: "Agents & MCP",
  security: "Sessions & Security",
  performance: "Caching & Retention",
};

export const limitFields: readonly LimitFieldSpec[] = [
  // Media & Downloads
  {key: "max_upload_mib", tab: "media", label: "Maximum upload file size", description: "Maximum size for a single uploaded file, media replacement, or download bundle.", unit: "MiB"},
  {key: "max_image_megapixels", tab: "media", label: "Maximum image megapixels", description: "Maximum total pixel area decoded for thumbnails, previews, and public renditions.", unit: "MP"},
  {key: "max_image_edge_px", tab: "media", label: "Maximum image edge", description: "Longest edge of approved public image renditions (JPEG, WebP, and SVG).", unit: "px"},
  {key: "image_quality", tab: "media", label: "JPEG rendition quality", description: "Compression quality for generated public JPEG renditions and responsive variants."},
  {key: "max_svg_kib", tab: "media", label: "Maximum SVG size", description: "Maximum original and sanitized file size for SVG images.", unit: "KiB"},
  {key: "max_download_package_files", tab: "media", label: "Files per download package", description: "Maximum number of file versions attached to a single download package."},
  {key: "signed_download_link_ttl_minutes", tab: "media", label: "Signed download link lifetime", description: "How long a clickable signed download link remains valid.", unit: "minutes"},
  {key: "ai_image_daily_limit", tab: "media", label: "AI image generation daily limit", description: "Maximum generated images per UTC day across the site (0 pauses new requests)."},
  // Content & Structure
  {key: "max_article_blocks", tab: "content", label: "Blocks per article", description: "Maximum native editor blocks allowed when saving an article or revision."},
  {key: "max_article_body_mib", tab: "content", label: "Article body size", description: "Maximum serialized JSON body size accepted on article save.", unit: "MiB"},
  {key: "max_terms_per_revision", tab: "content", label: "Taxonomy terms per revision", description: "Maximum categories and tags assigned to a single article revision."},
  {key: "max_menu_items", tab: "content", label: "Items per navigation menu", description: "Maximum total entries allowed in one navigation menu."},
  {key: "max_menu_depth", tab: "content", label: "Navigation menu nesting depth", description: "Maximum nested levels allowed in a navigation menu."},
  {key: "max_page_tree_nodes", tab: "content", label: "Pages in page tree", description: "Maximum translation groups placed in the site page tree."},
  {key: "max_page_tree_depth", tab: "content", label: "Page tree nesting depth", description: "Maximum nested hierarchy levels in the page tree."},
  {key: "max_gardens", tab: "content", label: "Gardens per site", description: "Maximum sub-site gardens that can be created on this site."},
  {key: "max_announcements", tab: "content", label: "Announcements", description: "Maximum announcement entries configured on the site."},
  {key: "max_block_patterns", tab: "content", label: "Saved block patterns", description: "Maximum reusable block patterns stored per site."},
  // Publishing & Imports
  {key: "preview_link_ttl_minutes", tab: "publishing", label: "Draft preview link lifetime", description: "Default lifetime for private editorial and agent preview links.", unit: "minutes"},
  {key: "max_campaign_members", tab: "publishing", label: "Articles per campaign", description: "Maximum articles coordinated together in one editorial campaign."},
  {key: "max_content_package_items", tab: "publishing", label: "Articles per content package", description: "Maximum revisions exported or applied in a single content package."},
  {key: "max_wxr_import_mib", tab: "publishing", label: "WordPress WXR upload size", description: "Maximum WordPress WXR XML file size accepted during import.", unit: "MiB"},
  {key: "max_form_fields", tab: "publishing", label: "Fields per public form", description: "Maximum fields allowed in a public form definition and submission."},
  {key: "form_submissions_per_minute", tab: "publishing", label: "Form submissions per minute", description: "Site-wide rate limit for anonymous public form submissions per minute."},
  {key: "max_public_api_page_size", tab: "publishing", label: "Public API & search page size", description: "Maximum items returned per page by the headless public API and public search."},
  {key: "max_site_locales", tab: "publishing", label: "Configured languages per host", description: "Maximum languages that can be configured in Reading settings."},
  // Agents & MCP
  {key: "mcp_max_concurrent_calls", tab: "agents", label: "Concurrent MCP tool calls", description: "Maximum simultaneous large-payload Remote MCP tool calls per process."},
  {key: "mcp_request_timeout_seconds", tab: "agents", label: "MCP request timeout", description: "Execution and remote URL fetch timeout for Remote MCP requests.", unit: "seconds"},
  {key: "mcp_max_upload_mib", tab: "agents", label: "MCP single upload / chunk size", description: "Maximum decoded file size per upload_media or upload_media_chunk call.", unit: "MiB"},
  {key: "mcp_max_read_chunk_kib", tab: "agents", label: "MCP media read chunk size", description: "Maximum bytes returned per read_media_file chunk call.", unit: "KiB"},
  {key: "agent_inbox_per_connection", tab: "agents", label: "Pending inbox requests per agent", description: "Maximum open approval requests per connected agent."},
  {key: "agent_inbox_per_site", tab: "agents", label: "Pending inbox requests per site", description: "Maximum open approval requests across all agents on this site."},
  {key: "agent_request_ttl_days", tab: "agents", label: "Approval request lifetime", description: "Days before an undecided agent approval request expires.", unit: "days"},
  {key: "agent_connections_per_user", tab: "agents", label: "Active agent connections per user", description: "Maximum simultaneous OAuth agent connections per account."},
  {key: "agent_max_preview_links", tab: "agents", label: "Active agent preview links", description: "Maximum live preview links an agent connection may hold at once."},
  {key: "personal_key_max_days", tab: "agents", label: "Integration key max lifetime", description: "Maximum expiration period allowed when creating a personal integration key.", unit: "days"},
  // Sessions & Security
  {key: "desk_session_hours", tab: "security", label: "Desk session lifetime", description: "How long a signed-in Desk browser session lasts before re-authentication.", unit: "hours"},
  {key: "article_password_cookie_hours", tab: "security", label: "Protected article unlock cookie", description: "How long a reader stays unlocked after entering an article password.", unit: "hours"},
  {key: "invitation_ttl_hours", tab: "security", label: "Account invitation lifetime", description: "How long a new staff invitation link remains valid.", unit: "hours"},
  {key: "password_reset_ttl_minutes", tab: "security", label: "Password reset link lifetime", description: "How long a password reset email link remains valid.", unit: "minutes"},
  {key: "sign_in_window_minutes", tab: "security", label: "Sign-in rate-limit window", description: "Rolling window used to count failed sign-in attempts.", unit: "minutes"},
  {key: "sign_in_account_attempts", tab: "security", label: "Sign-in attempts per account", description: "Failed sign-in attempts allowed per account within the window."},
  {key: "sign_in_source_attempts", tab: "security", label: "Sign-in attempts per IP address", description: "Failed sign-in attempts allowed per IP address within the window."},
  {key: "max_ip_rules_per_list", tab: "security", label: "IP rules per allow / block list", description: "Maximum CIDR entries allowed in each IP allow or block list."},
  // Caching & Retention
  {key: "html_cache_max_entries", tab: "performance", label: "HTML cache max entries", description: "Maximum rendered anonymous public pages kept in memory per process."},
  {key: "html_cache_max_mib", tab: "performance", label: "HTML cache memory budget", description: "Maximum total memory used by the in-process public HTML cache.", unit: "MiB"},
  {key: "html_cache_max_entry_kib", tab: "performance", label: "HTML cache max page size", description: "Largest single rendered page eligible for the in-process HTML cache.", unit: "KiB"},
  {key: "image_variant_cache_entries", tab: "performance", label: "Image variant cache entries", description: "Maximum responsive image variants cached in memory per process."},
  {key: "image_variant_cache_mib", tab: "performance", label: "Image variant cache memory", description: "Maximum total memory used by the in-process image variant cache.", unit: "MiB"},
  {key: "seo_overview_scan_limit", tab: "performance", label: "SEO overview scan limit", description: "Maximum articles scanned when generating the SEO overview report."},
  {key: "analytics_retention_days", tab: "performance", label: "Analytics data retention", description: "Days to keep daily traffic statistics and aggregate reports.", unit: "days"},
  {key: "analytics_search_retention_days", tab: "performance", label: "Search query retention", description: "Days to retain aggregated public search query terms.", unit: "days"},
  {key: "analytics_term_threshold", tab: "performance", label: "Search query minimum count", description: "Minimum searches required before a query term appears in analytics reports."},
  {key: "not_found_retention_days", tab: "performance", label: "404 report retention", description: "Days to retain logged 404 missing-path hits.", unit: "days"},
  {key: "security_event_retention_days", tab: "performance", label: "Security event retention", description: "Days to retain blocked IP, rate-limit, and lockout events.", unit: "days"},
  {key: "job_retention_days", tab: "performance", label: "Completed background job retention", description: "Days to retain settled background job records before purging.", unit: "days"},
  {key: "revision_keep_latest", tab: "performance", label: "Revisions to keep per article", description: "Maximum recent revisions retained per article (0 keeps all revisions)."},
  {key: "revision_keep_days", tab: "performance", label: "Keep revisions for (days)", description: "Days to keep older article revisions before pruning (0 keeps revisions indefinitely).", unit: "days"},
];

export const limitFieldTab = Object.fromEntries(limitFields.map(field => [field.key, field.tab])) as Record<LimitFieldKey, LimitsTab>;

export function toLimitsDraft(settings: LimitsSettings): LimitsDraft {
  const out = {} as LimitsDraft;
  for (const field of limitFields) {
    out[field.key] = String(settings[field.key] ?? 0);
  }
  return out;
}

export function fingerprintLimits(draft: LimitsDraft): string {
  return JSON.stringify(limitFields.map(field => draft[field.key].trim()));
}

export function parseIntField(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return undefined;
  const value = Number(trimmed);
  return Number.isSafeInteger(value) ? value : undefined;
}

export interface LimitsIssue {
  key: LimitsMessageKey;
  params: Record<string, string | number>;
}

export function validateLimitsDraft(
  draft: LimitsDraft,
  bounds: Partial<Record<LimitFieldKey, LimitRange>>,
): Partial<Record<LimitFieldKey, LimitsIssue>> {
  const issues: Partial<Record<LimitFieldKey, LimitsIssue>> = {};
  const parsed = {} as Partial<Record<LimitFieldKey, number>>;
  for (const field of limitFields) {
    const range = bounds[field.key];
    const value = parseIntField(draft[field.key]);
    if (range) {
      if (value === undefined || value < range.min || value > range.max) {
        issues[field.key] = {key: "Enter a whole number from {min} to {max}.", params: {min: range.min, max: range.max}};
        continue;
      }
    }
    parsed[field.key] = value;
  }
  if (parsed.agent_inbox_per_site !== undefined && parsed.agent_inbox_per_connection !== undefined &&
      parsed.agent_inbox_per_site < parsed.agent_inbox_per_connection) {
    issues.agent_inbox_per_site = {
      key: "Must be at least the per-agent inbox limit ({other}).",
      params: {other: parsed.agent_inbox_per_connection},
    };
  }
  if (parsed.sign_in_source_attempts !== undefined && parsed.sign_in_account_attempts !== undefined &&
      parsed.sign_in_source_attempts < parsed.sign_in_account_attempts) {
    issues.sign_in_source_attempts = {
      key: "Must be at least the per-account sign-in limit ({other}).",
      params: {other: parsed.sign_in_account_attempts},
    };
  }
  if (parsed.html_cache_max_entry_kib !== undefined && parsed.html_cache_max_mib !== undefined &&
      parsed.html_cache_max_entry_kib > parsed.html_cache_max_mib * 1024) {
    issues.html_cache_max_entry_kib = {
      key: "Cannot exceed the total HTML cache memory budget ({max} KiB).",
      params: {max: parsed.html_cache_max_mib * 1024},
    };
  }
  if (parsed.analytics_search_retention_days !== undefined && parsed.analytics_retention_days !== undefined &&
      parsed.analytics_search_retention_days > parsed.analytics_retention_days) {
    issues.analytics_search_retention_days = {
      key: "Cannot exceed the main analytics retention period ({max} days).",
      params: {max: parsed.analytics_retention_days},
    };
  }
  return issues;
}

export function draftToLimitsPayload(draft: LimitsDraft, expectedVersion: number): Record<string, number> {
  const payload: Record<string, number> = {expected_version: expectedVersion};
  for (const field of limitFields) {
    payload[field.key] = Number(draft[field.key].trim());
  }
  return payload;
}
