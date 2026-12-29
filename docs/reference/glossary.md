# Glossary

| Term | Meaning in Pressprout |
| --- | --- |
| **Admin Bar** | Top toolbar shown on public pages to signed-in staff holding the `admin_bar` capability (environment badge, Edit page, + New, Design, Cache Purge, Debug toggle). Never cached for visitors. |
| **Aegrail Gate** | Pressprout's built-in inbound application firewall (`aegrail-gate` module) providing rate limiting, bot/probe defense, GeoIP rules, and sanitized attack history. |
| **Approval Inbox** | Desk queue (**AI & Agents › Approval inbox**) where high-impact Remote MCP agent requests (5 article lifecycle ops + 4 site-wide ops) wait for explicit human approval or rejection. |
| **Built-in Module** | One of the 20 first-party switchable features (`forms`, `agents`, `analytics`, `aegrail-gate`, etc.) shipped in every binary and toggled per site in **Settings › Modules**. |
| **Capability** | One of 20 permission bits assigned to built-in or custom roles (13 area capabilities + `agents`, `admin_bar`, `debug_bar`, `view`, `own_content`, `review`, `trash`). |
| **Compiled Module** | A trusted Go extension written against `pkg/extension` (`1.4.0`) and compiled into a custom site binary via `pkg/host`. Uses a dotted ID (`vendor.name`). |
| **Content Type** | A site-defined schema (`Post`, `Page`, `Documentation`, `Event`, etc.) owning versioned custom field definitions, validation rules, and optional archive settings. |
| **Debug Bar** | Collapsible in-page diagnostic drawer shown on public pages for staff holding `debug_bar` who toggled it on: displays request timings, SQL queries + N+1 detection, HTML cache state, templates, and request warnings/errors. |
| **Dependency Generation** | Monotonic SQL counter embedded in HTML cache keys so committing a publish, menu edit, or theme change atomically retires dependent cached pages. |
| **Desk** | Pressprout's embedded React + TypeScript browser publishing workspace served at `/admin/`. |
| **Durable Job Queue** | Pressprout's SQL-backed background job engine (`background_jobs`, `scheduled_tasks`, `worker_heartbeats`) monitored in **Tools › Queue** with zero external broker required. |
| **Edition** | One localized `content_item` belonging to a **Translation Group** (for example the English or Ukrainian edition of an article), with its own independent draft, revision history, slug, and publication schedule. |
| **Garden** | An isolated content section or sub-site inside a Pressprout installation (**Settings › Gardens**), with its own URL prefix (or separate host), languages, page tree, menus, taxonomies, media scope, and user access grants. |
| **Loopback DCR** | Opt-in RFC 7591 Dynamic Client Registration (`POST /oauth/register`) strictly fenced to `127.0.0.1` / `[::1]` / `localhost` redirect URIs so local desktop/CLI AI clients can connect cleanly to Remote MCP. |
| **MCP Profile** | Optional `?profile=` query parameter or `X-Pressprout-MCP-Profile` HTTP header (`start`, `all`, `editorial`, `builder`, `ops`) narrowing the advertised Remote MCP tool list for focused LLM contexts. |
| **Page Tree** | Hierarchical parent/child organization of pages (**Pages › Page Tree**), independent of flat URL slugs unless structured together. |
| **Personal Integration Key** | A scoped, expiring Bearer API token created by a user for scripts, CI/CD, or draft-only Remote MCP access (`api-keys` module). |
| **Revision** | An immutable numbered snapshot `(content_id, revision)` written on every draft save. Publishing points a host to an exact revision without mutating past revisions. |
| **Reusable Section** | An approved shared content block composition authored once and embedded across multiple articles; republishing it updates every referencing page. |
| **Site Section** | A Page Tree root configured with the `sections` module whose layout template, navigation menu, design token set, and allowed content types cascade down to child pages. |
| **Translation Group** | Shared UUID (`translation_groups`) linking localized editions of the same logical article across languages so editors, `hreflang` tags, and language switchers stay connected. |
| **Visual Theme Designer** | Desk interface (**Appearance › Themes › Visual Design**) that compiles validated design tokens (palette, fonts, spacing, dark mode) into a previewable, rollback-safe generated child theme. |
