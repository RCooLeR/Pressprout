# API & Remote MCP Reference

Pressprout exposes **three clean machine surfaces** backed by the exact same services and authorization rules as the Desk:

1. **Public Content API (`/_pressprout/api/v1/*`)** — Anonymous, cacheable read-only JSON for headless frontends and static builders (`headless-api` module).
2. **Admin REST API (`/api/v1/*`)** — Full versioned editorial & operational REST API (OpenAPI + RFC 9457 Problem Details) authenticated via Desk sessions or Personal Integration Keys (`api-keys` module).
3. **Remote MCP (`/mcp`)** — Streamable HTTP Model Context Protocol server with OAuth 2.1 + PKCE, 180+ tools, 8 Resources, 5 Prompts, Tool Profiles, Approval Inbox, and Compiled Module MCP Bridge (`agents` module).

---

## 1. Public Content API (`/_pressprout/api/v1/*`)

Enable the `headless-api` module in **Settings › Modules**. For browser apps on another origin, pass `--public-content-api-origin https://app.example.org`.

| Endpoint | Returns |
| --- | --- |
| `GET /_pressprout/api/v1/locales` | Configured reader languages, default locale, site titles, and taglines. |
| `GET /_pressprout/api/v1/items` | Paginated published items with filters (`locale`, `type`, `taxonomy`, `term`, `field.<key>`, `q`, `cursor`, `limit`). |
| `GET /_pressprout/api/v1/items/by-path?path=/docs/quickstart` | Single published article with rendered HTML, native block tree, public custom fields, SEO metadata, and `alternates`. |
| `GET /_pressprout/api/v1/menus/{location}` | Published navigation menu bound to a theme location (e.g. `primary`, `footer`). |
| `GET /_pressprout/api/v1/search?q=mcp&locale=en` | Keyword or hybrid semantic search results across published content. |
| `GET /llms.txt` | AI-crawler-friendly Markdown index of the site's published pages and documentation. |

### Example (`fetch`)

```js
const res = await fetch(
  "https://pressprout.org/_pressprout/api/v1/items?locale=en&type=site/documentation&limit=20"
);
const { items, next_cursor } = await res.json();
```

---

## 2. Admin REST API (`/api/v1/*`) & Personal Integration Keys

The Desk itself is simply the first client of `/api/v1/*` — there are no private undocumented endpoints.

- **Discover available operations**: `GET /api/v1/openapi.json` returns the OpenAPI document with every operation ID and its `x-pressprout-operation` classification; `GET /api/v1/session/integration-keys/operations` lists the operations your account may give a personal key.
- **Optimistic concurrency** varies by operation. Check the [operation catalog](../api-operation-catalog.md#reading-classifications) and the OpenAPI request schema. For an `If-Match` parameter, echo the exact quoted ETag from the read. Some operations take a version in the body or have no version precondition. Check replay semantics before retrying a write.
- **Personal Integration Keys**: Create scoped Bearer keys in the Desk under **Integration keys** (`api-keys` module). A key reaches only the operations listed above for keys. Everything else, such as type changes, media uploads, the page tree, form definitions and content packages, answers `401` and needs a Desk session.

### Example: Read and Update a Draft with `curl`

```sh
# 1. Fetch saved draft and inspect strong ETag
curl -sD - \
  -H "Authorization: Bearer $PRESSPROUT_API_KEY" \
  https://example.org/api/v1/content/$CONTENT_ID

# 2. Save updated revision with optimistic concurrency guard
curl -sX PUT \
  -H "Authorization: Bearer $PRESSPROUT_API_KEY" \
  -H 'Content-Type: application/json' \
  -H 'If-Match: "v4"' \
  -d @updated-draft.json \
  https://example.org/api/v1/content/$CONTENT_ID
```

### Example: Create a Draft from HTML

`POST /api/v1/content/html-conversion` converts an HTML fragment into a native block document without saving it, and lists every image and every piece of markup it left out ([contract](../publishing.md#html-fragment-conversion)). It accepts a Desk session (`$DESK_COOKIE` below holds the session cookie) or, without `Origin` and cookie, a personal integration key that holds `content` (`Authorization: Bearer <key>`); agents call the MCP tool `convertHTMLFragment` with the same arguments:

```sh
# 1. Convert; images lists each img src with its alt text and caption
curl -sX POST \
  -H "Origin: https://example.org" -H "Cookie: $DESK_COOKIE" \
  -H 'Content-Type: application/json' \
  -d '{"html": "<h2 id=\"start\">Start</h2><p>Text with <a href=\"/guide\">a link</a>.</p><figure><img src=\"cover.png\" alt=\"Cover\"></figure>"}' \
  https://example.org/api/v1/content/html-conversion

# 2. Upload each image, then convert again with the mappings
#    {"html": "...", "images": [{"src": "cover.png", "version_id": "<media version>"}]}
#    and check that "dropped" is absent or acceptable.

# 3. Create the draft with the returned body
#    POST /api/v1/content {"type_id": "...", "locale": "en", "title": "...", "slug": "...", "body": <body>}
```

### Example: Define a Site Options page and save an edition

Option page definitions and their language editions are written with a site-wide operator's desk session, not a personal key. The definition body is the JSON file that `pressprout options define --file` reads (a `title` and a `fields` array), and `If-Match` carries what `--expected-version` takes: quoted zero to create, the current version to revise. `$DESK` is the admin origin.

```sh
# 1. Open an operator session; login.json holds username and password, plus "code" for an account with an authenticator
curl -s -c session.txt -H "Origin: $DESK" -H 'Content-Type: application/json' \
  -d @login.json "$DESK/api/v1/session"

# 2. Create the definition; the answer is the definition and its ETag is the new version
curl -sD - -X PUT -b session.txt -H "Origin: $DESK" -H 'Content-Type: application/json' \
  -H 'If-Match: "0"' -d @site-options.json "$DESK/api/v1/field-groups/options/site"

# 3. Read the English edition for its ETag ("<definition version>.<edition version>"), then save its values
curl -sD - -b session.txt "$DESK/api/v1/options/site/en"
curl -sX PUT -b session.txt -H "Origin: $DESK" -H 'Content-Type: application/json' \
  -H 'If-Match: "1.0"' -d @site-options-en.json "$DESK/api/v1/options/site/en"
```

A stale `If-Match` returns 412 with the current version in `ETag`, and a revision that saved values no longer fit returns 409 `incompatible-values`. The same route defines taxonomy term (`category`, `tag`) and user profile (`users`) field groups.

---

## 3. Remote MCP Quick Reference (`/mcp`)

### Discovery & Auth Endpoints

| Endpoint | Purpose |
| --- | --- |
| `GET /.well-known/oauth-protected-resource` | RFC 9728 protected resource metadata pointing to `/mcp` and OAuth authorization server. |
| `GET /.well-known/oauth-authorization-server` | OAuth 2.1 + S256 PKCE metadata (authorization, token, revocation, optional loopback `/oauth/register`). |
| `POST /oauth/register` | Opt-in [loopback registration](../remote-mcp.md#opt-in-loopback-only-dynamic-client-registration). Use a different host from the Desk and complete consent within ten minutes. |
| `POST /mcp` | Streamable HTTP MCP transport (supports optional `?profile=` or `X-Pressprout-MCP-Profile: start\|all\|editorial\|builder\|ops`). |

### Tool Families (~180+ Tools)

Tool names come in two forms. Catalogued site operations keep their Admin REST operation ID (`listArticles`, `publish`, `getSiteHealth`); the other agent tools use snake_case names (`get_article`, `purge_cache`). A connection lists only the tools its role, granted scopes and enabled modules allow.

| Domain | Representative MCP Tools |
| --- | --- |
| **Content & Revisions** | `listArticles`, `listArticleFilters`, `get_article`, `convertHTMLFragment`, `createDraft`, `save_article`, `restoreRevision`, `create_preview_link`, `listTranslations`, `createTranslation`, `check_article_quality`, `get_writing_guide`, `set_writing_guide`, `list_recent_edits`, `list_editorial_calendar` |
| **Publishing & Reviews** | `publish`*, `unpublish`*, `getSchedule`, `schedule`*, `cancelSchedule`*, `trashArticle`*, `restoreTrashedArticle`, `requestEditorialReview`, `decideEditorialReview`, `listEditorialReviews`, `appendEditorialReviewComment`, `get_approval_request` |
| **Site Structure & Design** | `get_page_tree`, `place_page_tree_node`, `remove_page_tree_node`, `list_site_sections`, `save_site_section`, `list_reusable_sections`, `list_block_patterns`, `listNavigationMenus`, `saveNavigationMenu`, `assignNavigationLocations`, `listLayouts`, `get_site_design`, `save_site_design`*, `list_theme_releases`, `get_theme_selection` |
| **Schemas & Taxonomies** | `listTypes`, `typeSchema`, `export_schema`, `create_content_type`*, `update_content_type_schema`*, `set_type_settings`, `listTaxonomyTerms`, `createTaxonomyTerm`, `list_option_pages`, `save_option_edition` |
| **Media & Forms** | `listMedia`, `upload_media`, `import_media_from_url`, `set_featured_rendition`, `set_inline_rendition`, `set_public_video`, `set_video_companions`, `setMediaTexts`, `saveMediaRights`, `list_media_version_usage`, `list_public_forms`, `save_public_form`, `listFormSubmissions`, `listDiscussion`, `moderateDiscussion` |
| **SEO, Redirects & Analytics** | `getSEOOverview`, `listEditorialSEODrafts`, `saveEditorialSEO`, `getSiteSEOSettings`, `listSiteRedirects`, `set_article_redirect`, `listPrefixRedirects`, `set_prefix_redirect`, `list_not_found_report`, `getCrawlerReadiness`, `getAnalyticsSummary`, `getConsentSettings` |
| **Diagnostics, Queue & Ops** | `getSiteHealth`, `list_diagnostic_traces`, `list_diagnostic_logs`, `get_cache_stats`, `purge_cache`*, `list_audit_log`, `get_queue_overview`, `list_queue_jobs`, `retry_queue_job`, `run_scheduled_task_now`, `list_webhooks`, `create_webhook`, `test_webhook`, `get_mail_health`, `list_backups`, `create_backup`, `get_operational_settings` |
| **Compiled Module Bridge** | One `module_<job_id>` tool (dots and hyphens become underscores) for every compiled module `JobSpec` with `MCPExpose: true` whose module is enabled, listed for site-wide `settings` grants. |

*\* Tools marked with `*` run the operations `publish`, `unpublish`, `schedule`, `cancelSchedule`, `trashArticle`, `purgeCache`, `saveSiteDesign`, `createContentType` and `updateContentTypeSchema`. These queue in **AI & Agents › Approval inbox** for human approval unless direct execution is explicitly allowed for that connection. There is no MCP tool for theme activation, module switching, maintenance mode or security rules.*

### Built-in MCP Resources (8)

| URI / Template | Access Requirement |
| --- | --- |
| `pressprout://site/overview` | Any authenticated MCP caller |
| `pressprout://types` | Draft read or `settings` |
| `pressprout://types/{id}/schema` | Draft read or `settings` |
| `pressprout://writing-guides/{locale}` | `content` (for locale) or `settings` |
| `pressprout://page-tree` | Draft read |
| `pressprout://articles/{id}` | Draft read (article scope) |
| `pressprout://diagnostics/logs` | Site-wide `settings` |
| `pressprout://queue/overview` | Site-wide `settings` |

### Built-in MCP Prompts (5)

| Prompt Name | Arguments | Purpose |
| --- | --- | --- |
| `draft-article` | `locale`, `topic`, `type_key?` | End-to-end drafting using writing guide, schema, taxonomy, SEO & quality checks. |
| `translate-article` | `content_id`, `target_locale` | Localized translation preserving structure, links & target writing guide. |
| `seo-audit` | `locale?` | Prioritized SEO, redirect, 404 & crawler readiness audit. |
| `triage-404s` | *(none)* | Separates scanner probes from real broken URLs and proposes redirects. |
| `site-health-check` | *(none)* | Full operational check across logs, traces, queue, HTML cache, mail & crawlers. |
