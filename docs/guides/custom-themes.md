# Custom Themes Guide

Pressprout themes are runtime-loaded **Go `html/template`** packages — designers can build, preview, live-reload, install, and roll back themes without recompiling the Go binary. Non-developers can also customize colors, typography, spacing, and dark mode safely inside **Appearance › Themes › Visual Design**.

![Appearance Themes screen in Pressprout Desk](../assets/screenshots/desk-themes.png)

---

## 1. Two Ways to Customize Appearance

| Approach | Who Uses It | How It Works |
| --- | --- | --- |
| **Visual Theme Designer** | Site managers (`themes` capability) | Edit validated design tokens (palette, fonts, radii, layout widths, dark mode) in the Desk. Pressprout compiles a generated child theme release with live preview and 1-click rollback. |
| **Custom Theme Package** | Frontend / theme developers | Author `theme.json`, Go `html/template` files, CSS/JS assets, and optional locale catalogs. Develop live with `--watch-theme`, validate with preflight checks, and install into `--themes-dir`. |

---

## 2. Scaffold a New Theme

Generate a clean, valid starter theme directory in seconds:

```sh
pressprout theme scaffold --id acme.editorial --output ./themes/acme-editorial
```

Typical theme directory layout:

```text
themes/acme-editorial/
├── theme.json              # Manifest: id, version, theme_api ("^1.0.0"), parent, layouts, menu_locations, requires
├── templates/
│   ├── layout.html         # Base document shell (head, nav, main slot, footer, consent & admin/debug bar hooks)
│   ├── home.html           # Latest-articles homepage
│   ├── archive.html        # Posts page, content-type archives & taxonomy archives
│   ├── single.html         # Default single article/page template
│   ├── single-docs.html    # Optional content-type or layout-specific override
│   ├── search.html         # Keyword & hybrid semantic search results
│   └── 404.html            # Custom Not Found page
├── partials/
│   ├── header.html
│   ├── footer.html
│   └── article-card.html
├── locales/
│   └── en.json             # Theme UI string translations (ICU / x/text plural-aware)
└── assets/
    ├── site.css            # Served under fingerprinted asset generation URLs
    └── site.js
```

---

## 3. `theme.json` Manifest Example

```json
{
  "id": "acme.editorial",
  "version": "1.0.0",
  "theme_api": "^1.0.0",
  "title": "Acme Editorial",
  "default_locale": "en",
  "layouts": [
    { "key": "default", "label": "Standard article" },
    { "key": "docs", "label": "Documentation 3-column" },
    { "key": "landing", "label": "Full-width landing page" }
  ],
  "menu_locations": [
    { "key": "primary", "label": "Primary navigation" },
    { "key": "footer", "label": "Footer navigation" }
  ],
  "requires": [
    "module:analytics",
    "module:consent"
  ]
}
```

### Child Themes
Set `"parent": "acme.editorial"` and `"parent_version": "^1.0.0"` in a child theme's `theme.json` to override only selected templates, partials, locales, or stylesheets while inheriting everything else cleanly from the parent.

---

## 4. Template Hierarchy & Presentation Data

Pressprout selects the most specific template available for a request (child overrides parent):
- Single item: `single-<layout>.html` → `single-<type-key>.html` → `single.html`
- Archives: `archive-<type-key>.html` / `taxonomy-<taxonomy>.html` → `archive.html`
- Home: `home.html` → `archive.html`

On a category or tag archive, use `{{ .Archive.TermDescription }}` for the localized text written for readers. Use `.Archive.Description` for the archive description used in metadata. A term can have different text for each.

### Key Template Context Helpers

```html
<!doctype html>
<html lang="{{ .Locale }}">
<head>
  <meta charset="utf-8">
  <title>{{ .SEO.Title }}</title>
  {{ .HeadHTML }}
  <link rel="stylesheet" href="{{ .AssetURL "site.css" }}">
</head>
<body>
  <header>
    <a href="{{ .HomeURL }}">{{ .Site.Title }}</a>
    {{ with index .Menus "primary" }}
      <nav aria-label="Primary">
        {{ range .Items }}
          <a href="{{ .URL }}">{{ .Label }}</a>
        {{ end }}
      </nav>
    {{ end }}
  </header>

  <main>
    <article>
      <h1>{{ .Article.Title }}</h1>
      <time datetime="{{ .Dates.ISO .Article.PublishedAt }}">
        {{ .Dates.Format .Article.PublishedAt }}
      </time>

      {{ if .Article.Pinned }}
        <span class="badge">Pinned</span>
      {{ end }}

      {{/* Rendered, sanitized native blocks + approved reusable sections */}}
      {{ .Article.BodyHTML }}

      {{/* Access custom fields by key */}}
      {{ with .Article.Field "summary" }}
        <p class="summary">{{ . }}</p>
      {{ end }}
    </article>

    {{/* Gate optional UI cleanly on enabled built-in modules */}}
    {{ if .Modules.discussion }}
      {{ template "partials/comments.html" . }}
    {{ end }}
  </main>

  {{ .FooterHTML }}
</body>
</html>
```

- **`.HeadHTML` & `.FooterHTML`**: Automatically inject canonical links, `hreflang` alternates, SEO meta/JSON-LD, consent-gated measurement tags, live-reload SSE script (when `--watch-theme` is active), and the staff **Admin Bar** & **Debug Bar** (for authorized logged-in users only).
- **`.Dates.Format`**: Formats timestamps using the site's **General settings** timezone and WordPress-style date format (`j F Y`, `F j, Y`, etc.) localized via CLDR.
- **`.AssetURL`**: Resolves content-hashed theme assets so browsers cache aggressively and updates bust immediately.
- **Responsive Images**: Approved media renditions automatically output clean `<picture>` / `srcset` / `sizes` attributes with explicit `width`/`height` to eliminate layout shift (see [responsive-images.md](../responsive-images.md)).

---

## 5. Live-Reload Theme Development (`--watch-theme`)

Develop against a real local database without reinstalling your theme on every edit:

```sh
pressprout serve \
  --admin-origin public \
  --preview-origin public \
  --theme-dir ./themes/acme-editorial \
  --watch-theme \
  --env local
```

Pressprout watches your templates, partials, and assets, recompiles on change, and pushes a lightweight Server-Sent Events reload signal (`/_pressprout/dev/reload`) to open browser tabs. You can also preview a prepared archive before installing using `--theme-source ./acme-editorial-1.0.0.tar.gz --watch-theme`.

---

## 6. Preflight, Install & Rollback

Before activating a theme on production, verify compatibility against the target site's enabled modules, content types, and Theme API (`1.0.0`):

```sh
# 1. Inspect and check compatibility
pressprout theme inspect --source ./themes/acme-editorial --themes-dir /var/lib/pressprout/themes

# 2. Install into --themes-dir (validates manifest, templates, and integrity checksum)
pressprout theme install --source ./themes/acme-editorial --themes-dir /var/lib/pressprout/themes

# 3. Preview safely via Desk (script-free preview) and activate from Appearance › Themes or CLI
#    (--expected-generation is the generation theme status prints)
pressprout theme status --site-id "$SITE_ID"
pressprout theme activate --site-id "$SITE_ID" --expected-generation 3 \
  --id acme.editorial --version 1.0.0 --themes-dir /var/lib/pressprout/themes
```

Previous installed releases remain in `--themes-dir` so you can roll back instantaneously from **Appearance › Themes** if needed.

---

## 7. Framework-Styled Theme Examples

The repository ships **five complete working themes** under [`examples/themes/`](../../examples/themes/README.md) showing how to pair Pressprout's native Go templates with modern frontend tooling:
- **Bootstrap** (`examples/themes/exhibit-bootstrap`)
- **HTMX** (`examples/themes/signal-desk-htmx`)
- **React islands** (`examples/themes/reading-room-react`)
- **Vue islands** (`examples/themes/field-atlas-vue`)
- **Svelte islands** (`examples/themes/bench-notes-svelte`)
