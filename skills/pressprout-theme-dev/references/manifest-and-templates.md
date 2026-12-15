# Pressprout Theme Manifest & Template Reference

Verified against `internal/themes/manifest.go`, `internal/rendering/render.go`,
`internal/rendering/theme.go`, and `internal/rendering/layout.go`.

---

## 1. Exact `theme.json` Schema (`theme_api: "^1.0.0"`)

`theme.json` is decoded with `RejectUnknownMembers(true)` — only these top-level
keys are valid:

```json
{
  "id": "acme.editorial",
  "version": "1.0.0",
  "theme_api": "^1.0.0",
  "name": "Acme Editorial",
  "description": "Plain text description up to 1000 chars.",
  "author": "Acme Studio",
  "screenshot": "preview-img",
  "default_locale": "en",
  "requires": ["module:analytics", "module:consent"],
  "parent": { "id": "pressprout.starter", "version": "1.3.0" },
  "entrypoints": ["single", "archive"],
  "layouts": {
    "landing": "Full-width landing page",
    "docs": "Documentation 3-column"
  },
  "navigation": {
    "single.html": "primary",
    "layout-docs.html": "primary"
  },
  "navigation_locations": {
    "primary": "Main menu",
    "footer": "Footer menu"
  },
  "assets": {
    "site-css": "assets/site.css",
    "preview-img": "assets/preview.png"
  },
  "tokens": {
    "surface": { "type": "color", "label": "Background", "value": "#fbfaf4" },
    "text": { "type": "color", "label": "Text", "value": "#283027" },
    "accent": { "type": "color", "label": "Accent", "value": "#556744" },
    "measure": { "type": "length", "label": "Reading width", "value": "42rem" },
    "body-font": { "type": "font", "label": "Body font", "value": "Georgia, serif" },
    "title-align": { "type": "choice", "label": "Title alignment", "value": "start", "options": ["start", "center"] }
  },
  "design": {
    "breakpoint": "40rem",
    "palette": ["surface", "text", "accent"],
    "font_sizes": { "s": "font-s", "m": "font-m", "l": "font-l" },
    "font_weights": [400, 700],
    "spacing": { "s": "space-s", "m": "space-m", "l": "space-l" },
    "widths": { "content": "measure" },
    "blocks": { "supports": ["background", "text", "padding", "margin", "align", "anchor"] }
  },
  "section_layouts": {},
  "token_sets": {},
  "collections": {},
  "archive_pages": {},
  "checksums": {}
}
```

### Rules & Limits
- Max single template size: `256 KiB`; max entry templates: `128`.
- `name` / `author`: single-line plain text, max 120 runes, no control chars.
- `description`: plain text (newlines allowed), max 1000 runes.
- `navigation_locations`: max 64 entries.
- Every key `k` in `"layouts"` requires `templates/layout-<k>.html`.

---

## 2. Supported Template Entry Filenames (`templates/`)

| Filename Pattern | Purpose |
| --- | --- |
| `content-<uuid>.html` | Override for one specific article UUID |
| `layout-<layoutKey>.html` | Layout declared in `theme.json` `"layouts"` |
| `single-<typeKey>.html` | Content-type specific single template |
| `single.html` | Default single article/page template |
| `index.html` | Legacy fallback template |
| `archive-<typeKey>.html` | Content-type archive |
| `taxonomy-<taxonomy>.html` | Taxonomy term archive |
| `archive.html` | Default archive / posts page |
| `search.html` | Public search results page |
| `discussion.html` | Standalone discussion view |
| `404.html` | Custom Not Found page |
| `section-<sectionLayout>*.html` | Site Section layout family templates |

---

## 3. Template Presentation Data (`.` Root Context)

| Field | Type / Purpose |
| --- | --- |
| `.Locale` | Current BCP 47 locale tag (`"en"`, `"uk"`, ...) |
| `.SiteTitle`, `.Tagline` | Localized site title & tagline from General settings |
| `.CanonicalURL` | Canonical URL for this request |
| `.Head` | `template.HTML` — SEO meta, canonical, `hreflang`, JSON-LD, dev SSE |
| `.Consent` | `template.HTML` — Built-in consent banner slot |
| `.Measurement` | `template.HTML` — Consent-gated analytics/GA4/GTM tags |
| `.TokensURL` | Resolved stylesheet URL for active theme or Site Section token set |
| `.Navigation` | `[]NavigationLink` bound to this entry via `theme.json` `"navigation"` |
| `.Breadcrumbs` | `[]seo.Breadcrumb` |
| `.Dates` | Localized `SiteDates` formatter (e.g. `.Dates.Date .Content.PublishedAt`) |
| `.PageTree` | `*PageTreeView` (nil if article is not in the Page Tree) |
| `.SiteSection` | `*siteSection` (nil outside Site Sections) |
| `.Modules` | `map[string]bool` for every built-in module (e.g. `.Modules.discussion`) |
| `.Collections` | `map[string][]ArchiveItem` declared in `theme.json` `"collections"` |
| `.Content` | Single-item struct: `Title`, `TypeKey`, `Excerpt`, `PublishedAt`, `Revision`, `Blocks`, `Fields`, `ModuleFields`, `Categories`, `Tags`, `FeaturedImageURL`, `FeaturedImageWidth`, `FeaturedImageHeight`, `FeaturedImageAlt`, `FeaturedImageCaption`, `DiscussionURL`, `LanguagePickerURL`, `TranslationsLabel`, `Translations` |
| `.Archive`, `.Search`, `.Discussion`, `.NotFound` | Present on their respective entry templates |

---

## 4. Template `FuncMap` Helpers

| Helper | Usage |
| --- | --- |
| `asset "<key>"` | Resolves declared asset URL or `"tokens"` stylesheet (errors on undeclared keys) |
| `renderBlocks .Content.Blocks` | Renders sanitized native & module blocks |
| `renderNavigation .Navigation` | Renders default accessible navigation markup |
| `renderBreadcrumbs .Breadcrumbs .Locale` | Renders localized breadcrumb trail |
| `renderField ...` | Renders a custom field value safely; a public video field becomes a `<video>` player, so add `video { max-width: 100%; height: auto; }` |
| `flexibleRow ...` | Renders a flexible content row |
| `rtl .Locale` | Returns `true` for RTL locales |
| `t "<key>" ...` | Translates a key from `locales/<tag>.json` (validated at compile time) |

---

## 5. Minimal Valid `templates/single.html`

```html
<!doctype html>
<html lang="{{.Locale}}"{{if rtl .Locale}} dir="rtl"{{end}}>
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  {{if .Head}}
    {{.Head}}
  {{else}}
    <title>{{.Content.Title}}</title>
    {{if .CanonicalURL}}<link rel="canonical" href="{{.CanonicalURL}}">{{end}}
  {{end}}
  <link rel="stylesheet" href="{{asset "tokens"}}">
  <link rel="stylesheet" href="{{asset "site-css"}}">
</head>
<body>
  {{with .Navigation}}
    {{renderNavigation .}}
  {{end}}
  <main>
    {{renderBreadcrumbs .Breadcrumbs .Locale}}
    <article>
      <h1>{{.Content.Title}}</h1>
      {{if not .Content.PublishedAt.IsZero}}
        <time datetime="{{.Content.PublishedAt.Format "2006-01-02T15:04:05Z07:00"}}">
          {{.Dates.Date .Content.PublishedAt}}
        </time>
      {{end}}
      {{renderBlocks .Content.Blocks}}
    </article>
  </main>
  {{.Consent}}
  {{.Measurement}}
</body>
</html>
```
