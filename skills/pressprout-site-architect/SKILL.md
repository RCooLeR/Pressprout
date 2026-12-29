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
for the complete 20-module catalog, 20 capabilities across 8 built-in roles, and 4 tested real-world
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
  - **Page Tree** (always on) places translation groups, so every language of
    a page shares one position (at most 8 levels and 2,000 placed groups). Any
    type can be placed, though the Desk offers pages; a group joins the tree
    only when an editor places it, and unplaced pages are listed beside it.
  - **Site Sections** (`sections` built-in module) let any subtree inherit its
    own layout family (theme `section_layouts`), navigation menu, design token
    set (theme `token_sets`), and allowed content types (each type belongs to at
    most one section) — ideal for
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
   pages, filtering (`term_id=<uuid>` on the Public Content API
   `/_pressprout/api/v1/content`, with IDs from
   `/_pressprout/api/v1/terms?locale=<tag>&kind=category|tag`; term-filtered
   responses are `no-store`), or navigation grouping.
4. **Read field types from the live schema** instead of guessing: `typeSchema`
   or `export_schema` over MCP, or `pressprout://types/{id}/schema`.
5. **Match theme `layouts` and `navigation_locations`**: every article layout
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

1. Enable the `import` built-in module (**Settings › Modules**); the
   `pressprout import` CLI exists only while it is on. Desk uploads are staged
   in `--import-dir`.
2. Inventory WordPress post types, taxonomies, ACF field groups, media, and URL
   structures first; create matching Pressprout Content Types and custom fields.
3. Import via **Tools › Import** or the CLI in staging first. Every command is
   under `pressprout import wordpress`, in this order: `acf-locations` and
   `acf-schema --emit report|definition|mapping` for ACF (apply the definition
   with `pressprout migrate --type-file`), `inventory` (writes nothing),
   `term-map --create-missing --emit mapping`, `apply --wxr <file> --mapping
   <file> --uploads-dir <dir> --private-files-dir <dir> --site-id <id>
   --actor-id <id>` (drafts), then `menu`, `redirects --provider <p> --csv
   <file> --source-origin <url>` and `discussion --source-key <key>`. Inspect
   mapped blocks, custom fields, and media renditions.
   A single HTML article converts to native blocks with `POST
   /api/v1/content/html-conversion` or, offline, `pressprout content
   convert-html --input <request.json>`; both save nothing and list every
   element they leave out.
4. Preserve SEO equity:
   - Keep identical URL paths where possible.
   - Add exact article redirects or prefix redirects for any changed URL
     patterns.
   - If subscribers follow `/feed/`, bind feed identities with `pressprout
     import wordpress feeds --wxr <file> --rss <rss> --atom <atom> --apply
     --site-id <id> --host-id <id> --type-id <id> --source-key <key>` (preview
     it offline first), then run `serve` with `--wordpress-feed-source <key>`
     (plus `--wordpress-feed-base /blog/` if WordPress lived in a subpath).
   - Monitor **Analytics › 404 Not Found** after cutover (or run MCP prompt
     `triage-404s`) to catch missed URLs and add `301`/`308` redirects.
5. Verify crawler readiness (`robots.txt`, `sitemap.xml`, `llms.txt`, canonical
   URLs, `hreflang`). Turn off `import` only when the old URLs no longer
   matter: it also removes the import CLI and the `/comments/feed/` redirect
   alias.

## 5. Moving Content Between Installations

- **Content packages** (`pressprout content package export | preview | apply`,
  `POST /api/v1/content-packages/...`, or **Tools › Export / Import**) create or
  update **drafts**, at most 32 entries each. They never publish, claim an
  address, or change menus.
- `preview` names each changed field and every conflict; `apply` takes the
  reviewed plan. With a `base` (the text the source started from), fields an
  editor changed on the destination conflict instead of being overwritten.
- An entry exported from an article with a theme layout depends on `layout:<key>`
  and blocks the preview. Content prepared outside a site (format version 3,
  `source.kind: "repository"`) need not name one: an update keeps the
  destination's layout, and a **new** article arrives without a layout, for an
  editor to choose.
- Field IDs and the schema digest must be the destination's. Export one article
  of the type there and build on that entry. Its digest is the one of the schema
  it was **saved** under: after a type change, save the article again or hash the
  current fields (SHA-256 of the compact `definition.fields` array of
  `GET /api/v1/types/{id}`, in the order returned).
- Version 3 entries need an `assignments` object in `document` and in `base`;
  `{}` leaves images and terms alone. Without it the whole request is `422`.
- The merge compares values with their row IDs: reuse the exported `value_id`s
  for text that has not changed, or it counts as changed.
- These routes need a Desk session; an integration key gets `401`.
- Give each content type its permalink template (**Settings › Permalinks**)
  before publishing imported drafts: the Publish box, bulk edit and quick edit
  suggest the first address from it.
- After a large load outside `restore finish`, run `ANALYZE` (PostgreSQL) or
  `ANALYZE TABLE` (MySQL, MariaDB). Without statistics the first uncached pages
  can pass the five-second lookup deadline and answer 503.
