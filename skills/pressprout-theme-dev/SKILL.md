---
name: pressprout-theme-dev
description: >-
  Develop, customize, preview, validate, and install Pressprout runtime
  html/template themes and child themes. Use when authoring theme.json,
  Go HTML templates, partials, design token scales, site section layouts,
  theme locales, or developing with --watch-theme. Don't use for editing
  Pressprout core Go code or React Desk internals.
---

# Pressprout Theme Development

Pressprout themes are runtime-loaded Go `html/template` packages validated
strictly at load and install time (unknown `theme.json` fields are rejected,
templates compile with `missingkey=error`, and every entry template is
smoke-executed before activation).

Read [references/manifest-and-templates.md](./references/manifest-and-templates.md)
for the exact `theme.json` schema, `presentation` struct fields, and `FuncMap`
helpers verified against `internal/themes/manifest.go` and `internal/rendering/`.

## 1. Scaffold or Start a Child Theme

```sh
pressprout theme scaffold --id acme.editorial --output ./themes/acme-editorial
```

`--output` must be a new directory under an existing parent. The scaffold
always writes version `1.0.0`; edit `theme.json` to change it.

Directory structure:
```text
themes/acme-editorial/
├── theme.json              # Strict manifest (RejectUnknownMembers)
├── templates/              # Entry templates (single.html, layout-*.html, archive.html, 404.html, ...)
├── partials/               # Shared partials referenced via {{template "partials/..." .}}
├── locales/                # Optional theme UI catalogs (en.json, uk.json, ...)
└── assets/                 # Fingerprinted static assets declared in theme.json "assets"
```

**Child themes**: declare `"parent": {"id": "pressprout.starter", "version": "1.3.0"}`
(an object, NOT separate `parent` / `parent_version` strings!). A child inherits
parent templates, partials, tokens, navigation labels, section layouts, and
token sets, overriding only the files or entries it declares. Note: `name`,
`description`, and `author` are never inherited; declaring `"design"` replaces
the parent's design scale completely.

## 2. Critical `theme.json` Rules

- **Strict schema**: `theme.json` rejects unknown keys and duplicate keys.
- **Required fields**: `id` (`^[a-z][a-z0-9-]{0,31}(\.[a-z][a-z0-9-]{0,31}){0,2}$`),
  `version` (`major.minor.patch`), `theme_api` (`"^1.0.0"`).
- **Layouts**: `"layouts"` is a map of `layoutKey -> human label` (NOT an array
  of objects!), and EVERY declared key MUST have a matching
  `templates/layout-<key>.html` file.
- **Navigation**: declare which templates render which menu via
  `"navigation": {"single.html": "primary"}` and label locations for the Desk
  with `"navigation_locations": {"primary": "Main menu"}`. Every template named
  there must exist in `templates/`, be a valid entry name, and not be
  `404.html`.
- **Assets**: every asset referenced by `{{asset "<key>"}}` MUST be declared in
  `"assets": {"site-css": "assets/site.css"}` (except the built-in `"tokens"`
  stylesheet when tokens are declared).
- **Screenshot**: if set, `"screenshot"` must reference a raster asset key
  (`.png`, `.jpg`, `.jpeg`, `.webp`, `.avif`, `.gif` — never `.svg`) declared in
  the same manifest's `"assets"`.

## 3. Template Context & Rendering Rules

- Templates compile with **`Option("missingkey=error")`** and are smoke-tested
  against synthetic sample data at load/install time. Always guard optional
  fields (`{{if .Head}}`, `{{with .Navigation}}`, `{{if .Content.FeaturedImageURL}}`).
- **Article data lives on `.Content`** (NOT `.Article`):
  - `.Content.Title`, `.Content.TypeKey`, `.Content.Excerpt`,
    `.Content.PublishedAt`, `.Content.Blocks`, `.Content.Fields`,
    `.Content.Categories`, `.Content.Tags`, `.Content.FeaturedImageURL`,
    `.Content.Translations`.
- **Top-level slots**:
  - `{{.Head}}` — SEO meta, canonical, `hreflang`, JSON-LD. (With
    `--watch-theme`, the live-reload script is injected by middleware, not by
    `.Head`.)
  - `{{.Consent}}` and `{{.Measurement}}` — consent banner & gated analytics.
  - `{{.TokensURL}}` (or `{{asset "tokens"}}`) — active token stylesheet
    (section token set if inside a Site Section, else theme tokens).
  - `{{.Modules.<id>}}` — map of all 20 built-in module flags (`true`/`false`),
    safe under `missingkey=error`.
- **Built-in helpers**: `renderBlocks`, `renderNavigation`, `renderBreadcrumbs`,
  `renderField`, `flexibleRow`, `asset`, `rtl`, and `t` (when locale catalogs
  exist). `renderNavigation` takes two arguments:
  `{{with .Navigation}}{{renderNavigation . $.NavigationLabel}}{{end}}`.
- **Staff Admin Bar & Debug Bar**: injected automatically by Pressprout for
  authorized logged-in staff on HTML responses — do not manually hardcode them.

- **Attribute names decide the escaping** (Go `html/template`): a `data-*`
  attribute whose name contains `src`, `uri` or `url` is treated as an address,
  so a text label in `data-label-url` comes out percent-encoded. Name it
  `data-label-address`.

## 4. Design Scale & Site Sections

- **Visual Theme Designer (`tokens`)**: declare typed tokens (`color`, `length`,
  `font`, `choice`, `gradient`; at most 64) in `theme.json`. Pressprout generates the `tokens` CSS
  and lets editors customize safely in **Appearance › Themes › Visual Design**.
- **Block & Row Design (`design`)**: opt in via `"design"` in `theme.json`
  (`breakpoint`, `palette`, `font_sizes`, `font_weights`, `spacing`, `widths`,
  `blocks.supports`). Every `font_sizes` and `spacing` value must name a
  declared `length` token; font size steps are `xs`..`3xl`, spacing steps
  `none`..`xl`. Pressprout emits `pp-*` classes in the token stylesheet and
  resolves editor choices onto each block's `.Design`. Declare at least
  `"design": {"blocks": {"supports": ["anchor"]}}`: without it a heading's own
  anchor is dropped for its block ID, and links such as `/article#part-2` open
  the top of the page.
- **Site Sections (`section_layouts` & `token_sets`)**: declare layout families
  (`{"<key>": {"label": ..., "token_set": ...}}`) and alternate token sets
  (`{"<key>": {"label": ..., "values": {...}}}`; at most 32 of each per release
  chain) so subtrees in **Pages › Site Sections** inherit distinct templates
  (exactly `section-<layout>-single.html` and
  `section-<layout>-single-<typeKey>.html`) and styling without duplicating
  themes.

## 5. Live-Reload Dev, Preflight & Install Workflow

1. **Develop live** with automatic template/asset reload (an injected script
   listens to SSE at `/_pressprout/dev/reload`). Use `--theme-source` for a
   prepared package with assets, tokens, locales or a parent; the bare
   `--theme-dir` loader cannot resolve `{{asset}}`. The two flags are mutually
   exclusive, and `--watch-theme` needs one of them:
   ```sh
   pressprout serve \
     --admin-origin public \
     --preview-origin public \
     --theme-source ./themes/acme-editorial \
     --themes-dir ./installed-themes \
     --watch-theme \
     --env local
   ```
2. **Validate manifest, templates, and requirements**:
   ```sh
   pressprout theme inspect --source ./themes/acme-editorial --themes-dir ./installed-themes
   ```
3. **Install an immutable release** into `--themes-dir`:
   ```sh
   pressprout theme install --source ./themes/acme-editorial --themes-dir /var/lib/pressprout/themes
   ```
4. **Preview and activate** via **Appearance › Themes** or CLI:
   ```sh
   pressprout theme status --site-id <site-uuid>
   pressprout theme activate --site-id <site-uuid> --expected-generation <n> \
     --id acme.editorial --version 1.0.0 --themes-dir /var/lib/pressprout/themes
   ```
   `--expected-generation` comes from `theme status`. Previous versions stay
   installed in `--themes-dir`; `theme rollback` (same site and generation
   flags) restores the previous release. Related commands: `theme list`,
   `theme validate --id --version`, `theme upgrade`, `theme capabilities`.

## 6. Interactive Frontend Islands

Prefer pure Go `html/template` + CSS for content, navigation, and SEO. When a
theme needs interactive islands (HTMX, React, Vue, Svelte, Bootstrap), bundle
the built static JS/CSS into `assets/`, declare them in `theme.json` `"assets"`,
and include them via `{{asset "<key>"}}` (see `examples/themes/` in the
Pressprout repository for complete reference setups).
