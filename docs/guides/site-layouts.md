# Site Layouts & Architecture Blueprints

Pressprout gives you first-class structural primitives — **multilingual URL prefixes**, **static homepage + separate blog routing**, **hierarchical Page Tree & inheritable Site Sections**, **reusable sections & block patterns**, **theme layouts + Visual Theme Designer**, and **headless/hybrid APIs** — so you can model anything from a documentation portal to a multilingual newsroom without fighting your CMS.

---

## 1. Multilingual URL Layout

Configure reader languages under **Settings › Reading** using any BCP 47 tag (`en`, `uk`, `de`, `pt-BR`, `ja`, etc.) and pick one **default language**:

- **Default language** is served directly at `/` (e.g. `/`, `/about`, `/docs/quickstart`).
- **Every secondary language** is served beneath `/<tag>/` (e.g. `/uk`, `/uk/pro-nas`, `/de/ueber-uns`).
- **No surprise browser-guessing at `/`**: `/` always serves the configured default language deterministically, keeping canonical URLs, SEO `hreflang` alternates, and CDN caching predictable.
- **Strict locale path fencing**: Publications, schedules, campaigns, redirects, and imports refuse paths outside their language prefix. Moving an article automatically creates a `308` redirect from the old canonical URL.
- **Independent localized metadata**: Each language has its own **Site title**, **Tagline** (**Settings › General**), **Homepage**, **Posts page**, **Navigation menus**, and localized RSS/Atom feeds (`/_pressprout/<tag>/feed.rss` and `/_pressprout/<tag>/feed.atom`).
- **Optional fallbacks**: Pass `--content-fallback-locale en` or `--search-fallback-locale en` on `serve` to offer graceful links when a translation is not yet published.

```text
https://example.org/                      ← Default locale (en) homepage
https://example.org/features              ← en Page
https://example.org/journal               ← en Posts Page (pinned posts first)
https://example.org/docs/quickstart       ← en Documentation item
https://example.org/uk                    ← Ukrainian (uk) homepage
https://example.org/uk/mozhlyvosti        ← uk translation linked via translation_group_id
https://example.org/_pressprout/en/feed.rss
https://example.org/_pressprout/uk/feed.atom
```

---

## 2. Homepage & Blog Layouts

Under **Settings › Reading**, each language independently chooses its homepage mode:

| Mode | Behavior | Best For |
| --- | --- | --- |
| **Latest articles** | Lists latest published items directly at `/` (or `/<tag>`), respecting **Posts per page** (1–100, default 20) with pinned Posts first. | Blogs, release notes, newsrooms |
| **Published article or page** | Redirects `/` cleanly to your chosen published Page (or serves directly at `/` if published at `/`), preserving UTM query parameters. | Product sites, docs portals, corporate sites |
| **Static Homepage + Separate Posts Page** | Assign one Page (e.g. `/home`) as **Homepage** and another Page (e.g. `/blog` or `/journal`) as **Posts page**. The blog page lists public Posts with pinned Posts first while keeping its own title and permalink. | SaaS marketing + engineering blog |

---

## 3. Hierarchical Page Tree & Site Sections

Open **Pages › Page Tree** (`/admin/pages/tree`). Under **Pages outside the tree**, choose the **Content type** and use **Add under** to pick a parent or **Top level**. Click **Add to tree** for one item, or select several and apply the same bulk action. Each item goes at the end of the chosen branch. Drag items to reorder them. All languages share the placement and keep their published URLs.

![Page Tree in Pressprout Desk](../assets/screenshots/desk-page-tree.png)

When the **`sections`** built-in module is enabled (**Pages › Site Sections**), any node in the Page Tree can become a **Site Section** root. Child pages automatically inherit:
- **Section layout template** (e.g. 3-column docs shell vs full-width marketing landing page)
- **Section navigation menu** (context-aware left sidebar or sub-nav)
- **Visual design token set** (brand color/typography overrides per product area or microsite)
- **Allowed content types** (`site_section_types`)

This lets one Pressprout site cleanly host `/`, `/docs/*`, `/handbook/*`, and `/campaigns/*` with completely distinct navigation and visual shells — zero theme duplication!

---

## 4. Navigation Menus, Reusable Sections & Block Patterns

- **Menus (`Appearance › Menus`)**: Build nested navigation trees pointing to live articles, taxonomy terms, or external URLs, and bind them to theme-declared **Menu locations** (e.g. `primary`, `footer`, `docs_sidebar`). Moving a published article's URL automatically updates menu links targeting that article!

![Menus editor in Pressprout Desk](../assets/screenshots/desk-menus.png)

- **Reusable Sections (`Content › Reusable sections`)**: Author a shared callout, CTA banner, legal disclaimer, or newsletter signup once, approve it for public use, and embed it across dozens of pages. Updating and republishing the section refreshes every page that includes it.
- **Block Patterns (`Content › Block patterns`)**: Save pre-structured multi-block layouts (hero + feature grid, comparison table, step-by-step tutorial) that editors can insert into any draft and customize independently.

---

## 5. Theme Layouts & Visual Design

Every theme declares named **layouts** in `theme.json` (for example `default`, `landing`, `docs`, `wide`, `minimal`). Editors pick a layout per article or inherit it from a Site Section.

Non-developers can customize typography, spacing, colors, radius, and light/dark palettes safely inside **Appearance › Themes › Visual Design** — Pressprout compiles validated design tokens into a generated child theme release with full preview and 1-click rollback.

![Public 3-column documentation layout on pressprout.org](../assets/screenshots/public-docs-layout.png)

---

## 6. Four Recommended Real-World Site Blueprints

### Blueprint A: Product + Documentation Portal (like `pressprout.org`)
- **Content Types**: `Page` (marketing pages: Home, Features, Compare, Use Cases), `Documentation` (custom type with `topic_id`, `section_key`, `display_order`, `summary`), `Post` (release notes / blog).
- **URL Layout**: `/` static Home Page, `/features`, `/docs` landing Page, `/docs/<slug>` guides, `/blog` Posts Page, `/llms.txt` enabled (`headless-api` module) for AI crawlers.
- **Navigation**: `primary` menu holds top nav + nested `Documentation` sidebar groups; theme renders 3-column docs layout (search + sidebar left, prose center, sticky `On This Page` TOC right).
- **Enabled Modules**: `analytics`, `consent`, `headless-api`, `agents`, `aegrail-gate`, `collaboration`, `forms`.

### Blueprint B: Multilingual Newsroom or Magazine
- **Locales**: e.g. `en` at `/`, `uk` at `/uk/`, `pl` at `/pl/` — each with its own Site Title, Tagline, Writing Guide, and Google News sitemap (`--news-publication-name`).
- **Content Types**: `Post` (with pinned lead stories), custom `Author` or `Dossier` type, plus Categories & Tags taxonomies.
- **Workflows**: Editorial Reviews required before publishing, scheduled publication windows (start + auto-withdraw), Editorial Campaigns for coordinated launches, Live Collaboration Presence, and Content Quality sweeps checking stale translations & missing alt text.
- **Enabled Modules**: `collaboration`, `quality`, `discussion`, `analytics`, `consent`, `ai-assistant`, `semantic-search`, `aegrail-gate`.

### Blueprint C: Corporate / B2B Resource Hub
- **Structure**: Page Tree + **Site Sections** dividing `/products/*`, `/solutions/*`, `/resources/*`, and `/legal/*`, each with its own section menu and layout.
- **Features**: Custom `Resource` content type with filterable custom fields (`industry`, `format`, `published_year`), **Protected Downloads** (gated whitepapers with terms acceptance & download quotas), **Visual Form Builder** (contact & demo forms with email/webhook actions), and **Site Options** for global footer/header contact details.
- **Enabled Modules**: `sections`, `forms`, `downloads`, `analytics`, `consent`, `sso`, `aegrail-gate`.

### Blueprint D: Headless or Hybrid App (React / Vue / Svelte / Next.js)
- **Public Read API**: Enable `headless-api` and configure `--public-content-api-origin https://app.example.org` for CORS. Consume published items, filterable custom fields, navigation menus, and search from `/_pressprout/api/v1/*`.
- **Hybrid option**: Keep Pressprout's fast Go `html/template` renderer for SEO-critical pages and mount lightweight interactive islands (see `examples/themes/` for HTMX, Svelte, Vue, React, and Bootstrap themes, plus `examples/frontends/` for full decoupled React & Vue SPAs).
- **AI + Automation**: Enable `api-keys` for CI/CD scripts and `agents` for Remote MCP editorial workflows, plus **Outbound Webhooks** to trigger static/edge revalidation on `content.published` / `content.unpublished`.
