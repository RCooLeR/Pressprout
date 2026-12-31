# Built-in Modules & Capabilities Matrix

---

## 1. The 18 Switchable Built-in Modules

Every Pressprout executable ships all 18 built-in modules (`internal/builtinmodules`). On first install, `pressprout site init --modules ...` selects the initial modules. Repeating `site init` preserves existing settings. Change them live in **Settings › Modules** (`/admin/settings/modules`) or use `pressprout module enable --module forms` or `pressprout module disable --module forms` to switch forms on or off.

![Settings Modules Grid](../assets/screenshots/desk-modules-matrix.png)

| Module ID | Title | On by Default? | Dependencies | Owned Role Capability | Required Server Flags (if any) | Description |
| --- | --- | :---: | --- | --- | --- | --- |
| `analytics` | Analytics | **Yes** | — | `analytics` | — | First-party cookie-free site statistics and the 404 Not Found monitor. |
| `collaboration` | Collaboration | **Yes** | — | — | — | Real-time editing presence avatars, held field/block locks, and live save merging. |
| `aegrail-gate` | Aegrail Gate | **Yes** | — | — | `--aegrail-gate-state` | Built-in application firewall filtering public requests (pass-through until state flag is set). |
| `forms` | Forms | No | — | `forms` | — | Visual Form Builder, public forms, submissions, and email/module actions. |
| `announcements` | Announcements | No | — | — | — | Site-wide `settings` manages [scheduled messages](../guides/platform-features.md#announcements). Site-wide `analytics` opens the [date range report](../guides/platform-features.md#announcement-analytics) when Analytics is enabled. Lifetime totals and unpublished titles require both grants in the reports. |
| `discussion` | Discussion | No | — | `discussion` | — | Visitor comments, moderation queue, policies, and comment feeds. |
| `downloads` | Downloads | No | — | `downloads` | `--private-files-dir` | Stable public links, private packages, quotas, terms of use and S3 mirror. Issuing grants also needs `--download-grant-key-file`. |
| `consent` | Consent | No | — | — | — | Regional consent banner, policies, receipts, and vendor tags (GA4, GTM, Ads, Clarity, UET, pixels, embeds). |
| `headless-api` | Headless API | No | — | — | — | Anonymous Public Content API (`/_pressprout/api/v1/*`), CORS origins, and `/llms.txt`. |
| `api-keys` | Integration keys | No | — | — | — | Scoped, expiring personal integration keys for scripts and frontends. |
| `agents` | Agents | No | `api-keys` | `agents` | — | Zero-config Remote MCP (`/mcp`), OAuth 2.1, Approval Inbox, Loopback DCR, and stdio editorial MCP bridge. |
| `ai-assistant` | AI assistant | No | — | — | `--ai-text-model` | Local Ollama editorial writing, inline revisions, SEO proposals, media search, and writing guides. |
| `image-generation` | Image generation | No | — | — | `--ai-image-model-file` | Local `stable-diffusion.cpp` illustration jobs directly into the Media Library. |
| `semantic-search` | Semantic search | No | — | — | `--search-vector-dsn-file` | Hybrid vector + keyword reader search (PostgreSQL pgvector / MariaDB vector index). |
| `quality` | Content quality | No | — | — | — | Automated checks for broken internal links, missing alt text, overdue reviews, and stale translations. |
| `import` | Import | No | — | — | — | WordPress WXR, ACF schemas, uploads, terms, menus, redirects, comments, and WP feed compatibility. Article and Event feeds set up with `--wordpress-feed-source` and `--wordpress-event-feed-source` keep serving while the module is off. |
| `syndication` | Syndication | No | — | — | — | Signed cross-site publication feeds and subscriber sync. |
| `sso` | Single sign-on | No | — | — | `--oidc-config-file` | OpenID Connect SSO for the Publishing Desk (explicit account linking and opt-in group mapping/JIT). |

---

## 2. The 21 Role Capabilities × 8 Built-in Roles Matrix

Built-in roles have fixed capability sets (`internal/storage/roles.go`). Create **Custom Roles** (`custom:<slug>`) in **Users › Roles** to combine any subset of these 21 capabilities. Accounts may hold multiple scoped grants (`site_user_grants`) across gardens, languages, content types, and optional end dates.

| Capability | Category | Language-Scoped? | OAuth Agent Scope? | `admin` | `garden_admin` | `editor` | `publisher` | `translator` | `author` | `reviewer` | `viewer` | What It Permits |
| --- | --- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | --- |
| `content` | Area | Yes | Yes | ✅ | ✅ | ✅ | — | ✅ | — | — | — | Create, edit, and save drafts; manage revisions and translations (implies `own_content`, `view`). |
| `seo` | Area | Yes | Yes | ✅ | ✅ | ✅ | — | ✅ | — | — | — | Edit article SEO metadata, redirects, focus keywords, and SEO settings (implies `view`). |
| `publish` | Area | Yes | Yes | ✅ | ✅ | — | ✅ | — | — | — | — | Publish, unpublish, schedule, withdraw, and approve revisions (implies `review`, `trash`, `view`). |
| `media` | Area | No | Yes | ✅ | ✅ | ✅ | — | — | ✅ | — | — | Upload files, approve responsive renditions, edit media texts & rights (garden-scoped). |
| `menus` | Area | No | Yes | ✅ | ✅ | — | — | — | — | — | — | Edit navigation menus and menu location bindings (garden-scoped). |
| `taxonomy` | Area | No | Yes | ✅ | ✅ | ✅ | — | — | — | — | — | Create and manage taxonomies, terms, and term fields (garden-scoped). |
| `discussion` | Area | Yes | Yes | ✅ | ✅ | ✅ | — | — | — | — | — | Moderate visitor comments and manage discussion policies (`discussion` module). |
| `forms` | Area | Yes | Yes | ✅ | ✅ | ✅ | — | — | — | — | — | Build forms, configure actions, and read submissions (`forms` module). |
| `themes` | Area | No | Yes | ✅ | — | — | — | — | — | — | — | Use Visual Theme Designer, preview and activate installed themes (site-wide). |
| `analytics` | Area | No | Yes | ✅ | — | — | — | — | — | — | — | View built-in site statistics and 404 monitor (`analytics` module, site-wide). |
| `downloads` | Area | No | Yes | ✅ | ✅ | — | — | — | — | — | — | Manage download packages, public links, terms, quotas, and grants (`downloads` module, garden-scoped). |
| `users` | Area | No | Yes | ✅ | ✅ | — | — | — | — | — | — | Manage user accounts, custom roles, grants, and private profile fields (garden-scoped for `garden_admin`). |
| `settings` | Area | No | Yes | ✅ | ✅ | — | — | — | — | — | — | Manage site settings, limits, gardens, schemas, modules, security, queue, diagnostics, webhooks, mail, and backups (`garden_admin` manages Reading, Languages, and Site options for its gardens). |
| `agents` | Special | No | No | ✅ | — | — | — | — | — | — | — | Connect an AI agent over Remote MCP (`agents` module). Never delegable as an OAuth scope. |
| `admin_bar` | Staff UX | No | No | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | Display the logged-in **Admin Bar** on public pages (quick edit, new, design, cache purge). |
| `debug_bar` | Staff UX | No | No | ✅ | — | — | — | — | — | — | — | Toggle the **In-Page Debug Bar** and inspect live SQL/cache/error diagnostics for own requests. |
| `view` | Granular | Yes | Via `content` | ✅ | ✅ | *(implied)* | *(implied)* | *(implied)* | — | ✅ | ✅ | Read and preview drafts within the grant's garden, language, and content type scope. |
| `own_content` | Granular | Yes | Via `content` | ✅ | ✅ | *(implied)* | — | *(implied)* | ✅ | — | — | Create and edit only drafts owned by the acting account. |
| `review` | Granular | Yes | Via `content` | ✅ | ✅ | — | *(implied)* | — | — | ✅ | — | Approve or request changes on editorial reviews without holding `publish` (implies `view`). |
| `trash` | Granular | Yes | Via `content` | ✅ | ✅ | — | *(implied)* | — | — | — | — | Move unpublished drafts to Trash and restore from Trash; trashing live pages still requires `publish` (implies `view`). |
| `comment` | Granular | Yes | Via `content` | ✅ | ✅ | *(implied)* | *(implied)* | *(implied)* | *(implied)* | *(implied)* | — | Comment on editorial reviews without changing the draft or review decision. Not granted to `viewer` by default. |

> **Draft reading & preview rule:** Holding any of `content`, `seo`, `publish`, `view`, `review`, or `trash` grants draft read and private preview access within the grant's garden, language, and content type scope (`own_content` covers only the account's own drafts).
