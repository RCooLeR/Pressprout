---
name: pressprout-site-architect
description: >-
  Design Pressprout site architectures, content type schemas, multilingual URL
  layouts, Page Trees, Site Sections, navigation menus, module selections, and
  WordPress migrations. Use when planning a new Pressprout site, choosing
  between built-in modules, modeling content types and taxonomies, designing
  headless/hybrid topologies, or migrating from WordPress/ACF with SEO and
  redirect preservation. Don't use for writing Go module code or editing theme
  templates directly.
---

# Pressprout Site Architect

Use this skill when designing a new Pressprout site, restructuring an existing
one, choosing built-in modules, or planning a WordPress/ACF migration. Read
[references/blueprints-and-modules.md](./references/blueprints-and-modules.md)
for the complete 19-module catalog, 16 capabilities, and 4 tested real-world
site blueprints.

## 1. Core Architectural Primitives

Design around Pressprout's native building blocks instead of reinventing them
with custom code:

- **One site per installation** (enable `network` only when explicitly managing
  a multi-site directory).
- **Multilingual URL routing (BCP 47)**:
  - Default locale serves deterministically at `/` (no browser-guessing at `/`).
  - Every secondary locale serves under `/<tag>/` (`/uk`, `/de`, `/pt-BR`).
  - Locale path fencing is strict: publications, schedules, campaigns,
    redirects, and imports reject paths outside their locale prefix.
  - Translations across locales link via `translation_group_id` and automatically
    emit `hreflang` alternates. Moving an article creates a `308` redirect.
- **Homepage & Blog routing (`Settings › Reading`)**, per locale:
  - *Latest articles* at `/` (blogs/newsrooms)
  - *Published article or page* at `/` (product/docs/corporate sites)
  - *Static Homepage + Separate Posts Page* (e.g. `/` + `/blog` with pinned
    posts first)
- **Page Tree & Site Sections**:
  - **Page Tree** (always on) provides one cross-locale parent/child hierarchy
    for pages.
  - **Site Sections** (`sections` built-in module) let any subtree inherit its
    own layout family (`section_layouts`), navigation menu, design token set
    (`token_sets`), and allowed content types (`site_section_types`) — ideal for
    hosting `/`, `/docs/*`, `/handbook/*`, and `/campaigns/*` cleanly inside one
    theme.
- **Reusable Sections vs Block Patterns**:
  - **Reusable Sections**: single source of truth embedded across many pages
    (legal disclaimers, CTAs, pricing bands); republishing updates everywhere.
  - **Block Patterns**: copy-on-insert layout starters editors customize per
    article.
- **Site Options (`Option pages`)**: structured global key-value editions (footer
  contact details, announcement banners, social links) localized per language.

## 2. Content Modeling Checklist

When designing Content Types and Taxonomies:

1. **Keep built-in `Page` (`core/page`) and `Post` (`core/post`) for standard
   pages and editorial posts**; add custom types (`site/<key>`) for structured
   domains (e.g. `site/documentation`, `site/case-study`, `site/resource`).
2. **Use native `pressprout.blocks` v1 for editorial prose** and reserve custom
   fields for structured, filterable, or theme-placed data (e.g. `summary`,
   `section_key`, `display_order`, `published_year`, `cta_url`, reference
   images).
3. **Prefer taxonomies over free-text fields** whenever readers need archive
   pages, faceted filtering (`taxonomy` / `term` query params on the Public
   Content API), or navigation grouping.
4. **Match theme `layouts` and `navigation_locations`**: every article layout
   assigned in content modeling must exist in the active theme's `theme.json`
   `"layouts"` map, and menus must bind to declared `"navigation_locations"`.

## 3. Selecting Built-in Modules & Roles

Enable only what the site actually uses (disabled modules return `404`
`module_disabled`, skip background jobs, and hide Desk routes/capabilities):

- **Default-on (3)**: `analytics`, `collaboration`, `aegrail-gate` (fails open
  until `--aegrail-gate-state` is configured).
- **Check dependencies & server flags**:
  - `agents` requires `api-keys` (and `--admin-origin` for OAuth discovery).
  - `downloads` requires `--private-files-dir` and `--download-grant-key-file`.
  - `ai-assistant` requires `--ai-text-model` (Ollama).
  - `image-generation` requires `--ai-image-model-file`.
  - `semantic-search` requires `--search-vector-dsn-file`.
  - `sso` requires `--oidc-config-file`.
  - `headless-api` enables `/_pressprout/api/v1/*` and `/llms.txt` (set
    `--public-content-api-origin` for cross-origin browser SPAs).
- **Roles & capabilities**: grant least privilege across the 13 area
  capabilities (scoped site-wide or to one locale), plus the 3 staff-only
  capabilities (`agents` for Remote MCP connections, `admin_bar` for the
  frontend Admin Bar, and `debug_bar` for the in-page Debug Bar & diagnostics).

## 4. WordPress & ACF Migration Playbook

When migrating a site from WordPress:

1. Enable the `import` built-in module (**Settings › Modules**).
2. Inventory WordPress post types, taxonomies, ACF field groups, media, and URL
   structures first; create matching Pressprout Content Types and custom fields.
3. Import via **Tools › Imports** or CLI (`pressprout import ...`) in staging
   first; inspect mapped blocks, custom fields, and media renditions.
4. Preserve SEO equity:
   - Keep identical URL paths where possible.
   - Add exact article redirects or prefix redirects for any changed URL
     patterns.
   - Enable WordPress feed compatibility (part of `import`) if subscribers follow
     `/feed/`.
   - Monitor **Analytics › 404 Not Found** after cutover (or run MCP prompt
     `triage-404s`) to catch missed URLs and add `301`/`308` redirects.
5. Verify crawler readiness (`robots.txt`, `sitemap.xml`, `llms.txt`, canonical
   URLs, `hreflang`) and turn off `import` once migration is complete.
