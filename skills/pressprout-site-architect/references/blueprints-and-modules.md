# Pressprout Site Blueprints, Built-in Modules & Capabilities

Verified against `internal/builtinmodules/modules.go` and
`internal/storage/roles.go`.

---

## 1. All 20 Built-in Modules

Built-in module IDs are single-segment identifiers (compiled Go modules always
contain a dot, e.g. `acme.newsletter`).

| Module ID | Default | Dependencies | Required Server Flags | Purpose |
| --- | --- | --- | --- | --- |
| `analytics` | **On** | — | — | Built-in privacy-friendly statistics & 404 monitor |
| `collaboration` | **On** | — | — | Live editing presence, held places, live merge |
| `aegrail-gate` | **On** | — | `--aegrail-gate-state` | Built-in WAF/firewall (fails open without state) |
| `consent` | Off | — | — | Consent banner, regional policy, GA4/GTM/Ads/Clarity/UET/pixels |
| `forms` | Off | — | — | Visual form builder, submissions, notifications, actions |
| `announcements` | Off | — | — | Scheduled public banners, corner cards and dialogs by language and path |
| `discussion` | Off | — | — | Visitor comments, moderation, comment feeds |
| `downloads` | Off | — | `--private-files-dir`, `--download-grant-key-file` | Gated downloads, grants, quotas, terms, S3 mirror |
| `headless-api` | Off | — | *(optional)* `--public-content-api-origin` | Public read API (`/_pressprout/api/v1/*`) & `/llms.txt` |
| `api-keys` | Off | — | — | Personal Integration Keys for `/api/v1/*` and `/mcp` |
| `agents` | Off | `api-keys` | `--admin-origin` | Remote MCP (`/mcp`), OAuth 2.1, Approval Inbox, editorial MCP |
| `ai-assistant` | Off | — | `--ai-text-model` | Local Ollama writing, SEO suggestions, writing guides |
| `image-generation` | Off | — | `--ai-image-model-file` | Local `stable-diffusion.cpp` media library generation |
| `semantic-search` | Off | — | `--search-vector-dsn-file` | Hybrid vector + keyword public search |
| `quality` | Off | — | — | Content quality sweeps, findings, stale-translation checks |
| `import` | Off | — | — | WordPress/ACF/feed/upload imports & WP feed compat |
| `syndication` | Off | — | — | Signed cross-site publication feeds |
| `sso` | Off | — | `--oidc-config-file` | OpenID Connect SSO for the Desk |
| `network` | Off | — | — | Multi-site directory & site provisioning |
| `sections` | Off | — | — | Inheritable Site Sections (layouts, menus, token sets) |

---

## 2. The 16 Role Capabilities

- **13 area capabilities** (assignable site-wide or to one BCP 47 locale, and
  also the OAuth scopes for Remote MCP agent connections):
  `content`, `seo`, `publish`, `media`, `menus`, `taxonomy`, `discussion`,
  `forms`, `themes`, `analytics`, `downloads`, `users`, `settings`.
  *(Reading drafts is granted by `content`, `seo`, or `publish`.)*
- **3 special staff capabilities** (never OAuth scopes or Personal Integration
  Key capabilities):
  - `agents` — authorizes a user to connect an AI agent over Remote MCP
    (`admin` only by default).
  - `admin_bar` — displays the public frontend Admin Bar for signed-in staff
    (enabled for all 4 built-in roles by default).
  - `debug_bar` — lets a user toggle the in-page Debug Bar and inspect request
    traces & warning/error logs (`admin` only by default).

---

## 3. Four Tested Site Blueprints

### A. Product + Documentation Portal (like `pressprout.org`)
- **Types**: `core/page` (marketing pages with hero/section fields),
  `site/documentation` (`topic_id`, `section_key`, `display_order`, `summary`),
  `core/post` (changelog/blog).
- **Routing**: Static `/` Home Page, `/docs` landing Page, `/docs/<slug>`
  guides, `/blog` Posts Page, `/llms.txt` for AI crawlers.
- **Modules**: `analytics`, `consent`, `headless-api`, `api-keys`, `agents`,
  `aegrail-gate`, `collaboration`, `forms`.

### B. Multilingual Newsroom / Magazine
- **Locales**: Default locale at `/`, secondary locales at `/<tag>/`, each with
  localized Site Title, Tagline, Writing Guide, RSS/Atom feeds, and Google News
  sitemap.
- **Workflows**: Editorial Reviews, scheduled publish + auto-withdraw windows,
  Editorial Campaigns, Live Collaboration, Content Quality sweeps.
- **Modules**: `collaboration`, `quality`, `discussion`, `analytics`, `consent`,
  `ai-assistant`, `semantic-search`, `aegrail-gate`.

### C. Corporate / B2B Resource Hub
- **Structure**: Page Tree + **Site Sections** (`sections` module) splitting
  `/products/*`, `/solutions/*`, `/resources/*`, `/legal/*` with distinct menus,
  layouts, and design token sets.
- **Features**: Filterable custom fields, Protected Downloads (`downloads`),
  lead forms (`forms`), Site Options, OIDC staff login (`sso`).
- **Modules**: `sections`, `forms`, `downloads`, `analytics`, `consent`, `sso`,
  `aegrail-gate`.

### D. Headless or Hybrid App (SPA / Static Frontend + Pressprout Backend)
- **API**: `headless-api` with `--public-content-api-origin`, plus Outbound
  Webhooks (`content.published`, `content.unpublished`) to trigger edge/CDN
  revalidation.
- **Hybrid**: Render SEO-critical routes with Go `html/template` and mount
  lightweight JS islands (HTMX/React/Vue/Svelte) in theme assets.
- **Modules**: `headless-api`, `api-keys`, `agents`, `analytics`, `aegrail-gate`.
