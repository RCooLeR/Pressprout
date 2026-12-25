# Themes and modules

[Architecture overview](README.md)

Pressprout serves public themes with Go `html/template`. A site operator can install a theme while the Go binary is running. Executable Go extensions enter through a trusted application build. The administration interface uses React and TypeScript.

The theme consumer contract remains at API `1.0.0`; the compiled extension consumer contract is API `1.3.0` for a single self-hosted installation. The [compatibility policy](#consumer-api-compatibility) defines which changes a 1.x host can make. The shipped [starter child theme](../themes/starter-child) and [Resource Tools module](../internal/modules/resourcetools) exercise these contracts.

The public HTTP server supports installed immutable releases and an optional fixed local development theme. The installer records a content digest that includes the exact parent release. Activating or rolling back a release advances a per-site SQL generation. For each template candidate, the resolver checks the child followed by its parents. Each entry compiles in its own Go `html/template` set. [Install and activate a theme](guides/custom-themes.md#6-preflight-install--rollback)

The server opens templates through rooted directory handles. A local templates directory can contain up to 128 entries, each recognized file can be up to 256 KiB, and rendered HTML can be up to 16 MiB. The presentation model includes `.Locale`, `.CanonicalURL`, the composed `.Head` and `.Content` with title, type key, revision and prepared blocks. It supports legacy paragraphs and headings and native versioned rich text. Installed themes can reference declared assets using `{{asset "name"}}`, share templates from `partials/` and translate interface text with `t`. Installed themes can declare typed [design tokens](#design-tokens) that sites customize in the desk. [Local theme example](local-theme-development.md#reload-a-local-theme-during-development)

## Runtime theme packages

Use a versioned manifest, ordinary template files, translation catalogs and static assets. Package installation validates paths, size limits, checksums, compatibility and declared dependencies before making a package available. Reject absolute paths, traversal, escaping symlinks and archive collisions. Read an installed release through a directory-rooted handle such as Go's `os.Root`, so a template or asset lookup cannot resolve outside it. An installed release is immutable. A change creates a new release and generation. [Go `os.Root`](https://pkg.go.dev/os#Root)

```text
themes/
  studio.fieldnotes/1.2.0/
    theme.json
    templates/index.html
    templates/single.html
    templates/single-resource.html
    templates/archive.html
    templates/archive-resource.html
    templates/404.html
    partials/navigation.html
    partials/resource-card.html
    locales/en.json
    locales/uk.json
    assets/site.css
  studio.fieldnotes-child/1.0.0/
    theme.json
    templates/single-resource.html
    assets/overrides.css
```

```json
{
  "id": "studio.fieldnotes-child",
  "version": "1.0.0",
  "theme_api": "^1.0.0",
  "parent": { "id": "studio.fieldnotes", "version": "1.2.0" },
  "entrypoints": ["single-resource"],
  "assets": { "overrides": "assets/overrides.css" }
}
```

Install the parent release before its child. The installer resolves the exact parent, rejects cycles and accepts up to four releases in the inheritance chain, including the selected child. Reference declared CSS with `{{asset "overrides"}}`. Share page structure through `partials/` and use `renderBlocks` for the host's prepared blocks.

### Description, screenshot and menu location labels

Optional manifest fields describe a release under Appearance → Themes in the desk. They never change rendering.

```json
{
  "name": "Field Notes",
  "author": "Studio North",
  "description": "Calm pages for field journals.\nTwo columns on wide screens.",
  "screenshot": "screenshot",
  "assets": { "screenshot": "assets/screenshot.png", "site": "assets/site.css" },
  "navigation_locations": { "primary": "Main menu", "trail-menu": "Trail links" }
}
```

`name` and `author` are one line of plain text of up to 120 characters. `description` is plain text of up to 1,000 characters, with line breaks between paragraphs. `screenshot` names a PNG, JPEG, WebP, AVIF or GIF asset declared in the same manifest; a 4:3 image such as 1200 × 900 fills the desk's card. The desk reads it from its own origin through the API, so its content security policy needs no other image source. A child does not inherit these four fields: without its own, the desk shows the theme ID and a placeholder. `navigation_locations` gives up to 64 menu locations a label of up to 120 characters for the Menus screen. A child inherits its parent's labels and can replace each one. The fields belong to theme API 1.0: an older 1.0 host rejects a manifest that uses them, so leave them out of packages that must install there.

An asset named `favicon` is the site's icon: besides the `<link rel="icon">` a template writes, the host answers a browser's request for `/favicon.ico` with a redirect to it, so that request no longer fills the 404 report. Without one, `/favicon.ico` stays missing.

### Design tokens

A theme can declare design tokens: typed values its stylesheets read as CSS custom properties. Appearance → Customize in the desk shows them as form fields, and a site's values become a generated child release, so activation, rollback, previews and the digest chain work as for any release.

```json
{
  "tokens": {
    "accent": {"type": "color", "label": "Accent", "value": "#556744"},
    "measure": {"type": "length", "label": "Reading width", "value": "42rem"},
    "body-font": {"type": "font", "label": "Body font", "value": "\"Source Serif\", Georgia, serif"},
    "title-align": {"type": "choice", "label": "Title alignment", "value": "start", "options": ["start", "center"]}
  }
}
```

A key is lowercase words joined by single hyphens, up to 64 characters, and a release chain declares at most 64 tokens. Each token has a `label` (plain text, up to 120 characters) and a `value` in the canonical form of its type:

| Type | Value |
| --- | --- |
| `color` | `#rrggbb` in lowercase |
| `length` | `0`, or a number with up to four digits and three decimals followed by `px`, `rem`, `em`, `ch`, `ex`, `vw`, `vh` or `%` |
| `font` | Font families separated by `, `: generic families such as `serif`, unquoted names of ASCII words, or double-quoted names of letters, digits, spaces and hyphens |
| `choice` | One of `options`: two to sixteen distinct lowercase identifiers, usable as CSS keywords such as `start` or `center` |
| `gradient` | `linear-gradient(<0–360>deg, <stop>, <stop>…)` or `radial-gradient(circle\|ellipse, <stop>, <stop>…)` with two to eight stops separated by `, `. A stop is `#rrggbb`, `transparent` or `var(--theme-<colour token>)`, optionally followed by a space and a whole percentage: `linear-gradient(135deg, var(--theme-forest), #9be3b5 80%)` |

The host writes the merged tokens of a release that declares or overrides tokens into `assets/tokens.css` under the reserved asset name `tokens`, one `--theme-<key>: <value>;` declaration per token on `:root`, in key order. Link it before the theme's own stylesheet with `{{asset "tokens"}}` and read the values with `var(--theme-accent)`. The installer generates the file, the release digest covers it, and a package that already contains it, such as an exported release, must hold exactly the generated bytes. Authors cannot declare an asset named `tokens` or ship a different `assets/tokens.css`, and `checksums` leave the file out.

A child inherits its parent's tokens and may replace the `label` or `value` of each one; it keeps the parent's `type` and `options`. A child can also declare new tokens. A child that declares or overrides tokens owns a complete `tokens` stylesheet, so the parent's templates link the child's values; a child without its own tokens links its parent's stylesheet. The bundled Starter 1.3.0 declares colors for light and dark schemes, the reading width and a wide width, two font stacks, the title alignment, five text sizes and four spacing steps.

**Customize.** Saving in Appearance → Customize installs a release with the ID `pressprout-custom.s<16 hex>.s<16 hex>` derived from the site, whose `parent` is the customized installed release and whose package holds only `theme.json`, with the values that differ from the parent, and the generated `assets/tokens.css`. The version comes from the package digest, which includes the parent's digest, so the same values give the same release. Other sites cannot see or select it. A visual design or another customization cannot be customized; a saved customization reopens over its parent. `POST /api/v1/themes/customizations` takes `{"base": {id, version, digest}, "values": {key: value}}`.

Tokens belong to theme API 1.0 like the other optional manifest fields: an older 1.0 host rejects a manifest that declares them.

### Design scale

A theme can let editors style each block, each flexible content module and each row of a repeater: background colour and gradient, a background image from the media library with an overlay, text colour, size and weight, padding and margin, width, alignment and an anchor, with separate spacing, text sizes and text alignment for phones. Named presets apply a set of these in one click. It declares a design scale under `design` in `theme.json`. Every value an editor can choose is a key of the scale, never a CSS value, so the palette and the steps stay the theme's.

```json
{
  "assets": {"banner-preview": "assets/previews/banner.webp"},
  "tokens": {
    "forest": {"type": "color", "label": "Forest", "value": "#1f4d38"},
    "mint": {"type": "color", "label": "Mint", "value": "#9be3b5"},
    "ink": {"type": "color", "label": "Ink", "value": "#14201a"},
    "sunrise": {"type": "gradient", "label": "Sunrise", "value": "linear-gradient(135deg, var(--theme-forest), #9be3b5 80%)"},
    "space-m": {"type": "length", "label": "Medium gap", "value": "1.5rem"},
    "space-l": {"type": "length", "label": "Large gap", "value": "3rem"},
    "font-xl": {"type": "length", "label": "Large text", "value": "2rem"},
    "wide": {"type": "length", "label": "Wide sections", "value": "72rem"}
  },
  "design": {
    "breakpoint": "62rem",
    "palette": ["forest", "mint", "ink"],
    "gradients": ["sunrise"],
    "font_sizes": {"xl": "font-xl"},
    "font_weights": [400, 700],
    "spacing": {"m": "space-m", "l": "space-l"},
    "widths": {"wide": "wide", "full": ""},
    "presets": {
      "dark-band": {"label": "Dark band", "description": "Light text on ink, generous padding.",
                    "design": {"background": {"color": "ink"}, "elements": {"title": {"color": "mint"}},
                               "padding": {"top": "l", "bottom": "l"}, "mobile": {"padding": {"top": "m", "bottom": "m"}}}}
    },
    "blocks": {"supports": ["background", "text", "padding", "margin", "align", "anchor"]},
    "layouts": {
      "banner": {"supports": ["background", "image", "elements", "padding", "width", "align", "anchor"],
                 "elements": [{"key": "title", "label": "Title"}, {"key": "text", "label": "Text"}],
                 "presets": ["dark-band"],
                 "description": "A wide band with a title, a line of text and an optional background image.",
                 "preview": "banner-preview"},
      "faq": {"supports": [], "description": "Questions that open to their answers."},
      "*": {"supports": ["padding", "anchor"]}
    },
    "repeaters": {
      "page_sections": {"supports": ["background", "image", "elements", "padding", "margin", "anchor"],
                        "elements": [{"key": "heading", "label": "Heading"}], "presets": ["dark-band"]}
    }
  }
}
```

| Member | Contract |
| --- | --- |
| `breakpoint` | Optional length in `px`, `rem` or `em`. Below it the phone values apply. Without it editors set one value for every screen. |
| `palette` | Colour tokens editors may choose, in display order, at most 48. The desk shows them as swatches with the token labels. The same colours serve as overlays over a background image. |
| `gradients` | Gradient tokens editors may lay over the background colour, in display order, at most 24. |
| `font_sizes` | Steps `xs`, `s`, `m`, `l`, `xl`, `2xl`, `3xl`, each mapped to a length token. |
| `font_weights` | Distinct hundreds from 100 to 900. |
| `spacing` | Steps `s`, `m`, `l`, `xl`, each mapped to a length token, for padding and margin. `none` (zero) comes with any scale. |
| `widths` | `content` and `wide` map to length tokens used as a maximum width; `full` has no token. |
| `presets` | Named settings, at most 32, each with a `label`, an optional one-line `description` and `design`: settings in the body's [design shape](publishing.md#block-and-row-design) without `preset`, `anchor` or an image, using only what the scale offers. A target offers the presets it lists. The editor's own settings apply on top, value by value, and a release that changes a preset changes every section that uses it. |
| `blocks`, `layouts`, `repeaters` | What each target supports: `background` (colour and gradient), `image` (layouts and repeaters only: a background image with its fit, focus point and overlay), `text` (the target's own text), `elements` (layouts and repeaters only: the listed elements, each with a colour, size and weight), `padding` (four sides), `margin` (top and bottom, so horizontal centering stays the theme's), `width`, `align` (text, and vertical for layouts and repeaters) and `anchor`; `presets`, the keys of the presets it offers, at most 16. A layout key is a flexible layout's key and a repeater key a repeater field's key, at any depth; `*` covers the layouts, or the repeaters, not listed. A scale names blocks, layouts, repeaters or a mix. |
| `description`, `preview` | Layouts only. The desk's module picker shows the one-line `description` and the image asset `preview` names (an image the manifest declares, at most 256 KiB) instead of the drawing and description the field sets. A layout with either may support nothing. |

Colours, gradients, sizes, spacing steps and widths must name tokens of the right type in the release chain. A child inherits its parent's scale, with its layout previews; a child that declares `design` replaces it as a whole and names previews among its own assets. Because the values are tokens, **Customize** and [token sets](#site-sections) change them like any other value.

The editor's settings are stored in the article body as described in [Block and row design](publishing.md#block-and-row-design). The renderer passes on only what the active theme offers and the target supports; with a theme that declares no scale, templates receive nothing and pages stay exactly as before. Templates read the settings as class names:

| Surface | Contract |
| --- | --- |
| `renderBlocks .Content.Blocks` | Adds the block's classes to its outer element: the paragraph, heading, list, figure, rich-text `div` or `blockquote`, link paragraph, flexible row `div` or aggregate section. An anchor replaces the element's `id`. A block without settings keeps its markup unchanged. |
| `.Design` on a block | `.Design.Class` and `.Design.Anchor` for templates that render blocks themselves. |
| `.Design` on a flexible row | Each flexible row in `.Content.Fields` and each flexible layout partial has `.Design`: `.Design.Class` for the row's outer element, `.Design.Anchor` for its `id`, `.Design.Element "title"` for the classes of an element the scale lists, and `.Design.Background` for its background image layers. |
| `.Design` on a repeater row | Each row of a public repeater the scale lists (or covers with `*`) has `.Design` with the same members, also inside another row: `{{range .Value}}<section{{with .Design.Anchor}} id="{{.}}"{{end}} class="card {{.Design.Class}}">{{.Design.Background}}…{{end}}`. Rows of groups and other containers have none. The desk offers the Design tab on rows drawn as blocks, and a Design button at the end of rows a repeater draws as table lines. |
| `.Design.Background` | The background image and its overlay as markup to put first inside the element that has `.Design.Class`, or nothing: a decorative `<img class="pp-bg-image …" src srcset sizes="100vw" width height alt="" loading="lazy">` and an overlay `<span class="pp-bg-overlay …" aria-hidden="true">`. The element's `pp-has-bg` class makes it their positioning context and keeps them behind its content. An `<img>` rather than a CSS background keeps responsive candidates and works under a strict `style-src`. |
| `.Design.Image` | For a theme that draws its own markup: the background image's `.URL`, `.Width`, `.Height` and `.SrcSet`, or nil. |

```gotemplate
<section{{with .Design.Anchor}} id="{{.}}"{{end}} class="banner {{.Design.Class}}">
  {{.Design.Background}}
  <h2 class="{{.Design.Element "title"}}">{{renderField (index .Fields "banner_heading")}}</h2>
</section>
```

A background image shows only when the revision may deliver it, under the same rules as an image block: the version must have an approved inline rendition, the revision claims it when it is saved, and the page serves it at the article's inline image address. A section without a deliverable image renders no layers and no `pp-has-bg`.

The class names are `pp-bg-<colour>`, `pp-gradient-<gradient>`, `pp-color-<colour>`, `pp-size-<step>`, `pp-weight-<n>`, `pp-pt|pr|pb|pl-<step>` (padding), `pp-mt|mb-<step>` (margin), `pp-width-<width>`, `pp-text-start|center|end` and `pp-items-start|center|end|stretch`; phone values add `pp-m-` before the name (`pp-m-pt-l`, `pp-m-size-m`, `pp-m-text-center`). A background image adds `pp-has-bg` to the element and `pp-bg-image`, `pp-fit-contain`, `pp-pos-<top-left|top|top-right|left|right|bottom-left|bottom|bottom-right>`, `pp-bg-overlay`, `pp-overlay-<colour>` and `pp-opacity-<10–90>` to its layers. A preset adds `pp-preset-<key>`, which has no rules of its own, so a theme can style a preset beyond the scale. The host writes the rules into the generated token stylesheet after the `:root` declarations, the phone rules inside `@media not all and (min-width: <breakpoint>)`, and the image rules only for a scale with a target that supports `image`, so a theme that links `.TokensURL` (or `{{asset "tokens"}}`) needs no CSS of its own:

```css
.pp-bg-forest { background-color: var(--theme-forest) !important; }
.pp-gradient-sunrise { background-image: var(--theme-sunrise) !important; }
.pp-pt-l { padding-top: var(--theme-space-l) !important; }
.pp-width-wide { max-width: var(--theme-wide) !important; margin-inline: auto !important; }
.pp-has-bg { position: relative !important; isolation: isolate !important; }
.pp-bg-image { position: absolute !important; inset: 0 !important; width: 100% !important; height: 100% !important; … object-fit: cover !important; z-index: -2 !important; }
.pp-opacity-60 { opacity: 0.6 !important; }
@media not all and (min-width: 62rem) {
.pp-m-pt-m { padding-top: var(--theme-space-m) !important; }
}
```

The rules are `!important` because they carry an editor's choice for one element over the theme's general styles, such as `.prose > * + *`. Adjacent vertical margins still collapse as CSS defines. Vertical alignment applies to flex and grid containers, and a full-width module needs a theme container that lets it reach the edges. A release that declares a scale owns a complete token stylesheet, as one that declares tokens does, and each token set stylesheet carries the same rules. `GET /api/v1/layouts` returns the scale as `design` (palette and gradients with labels and values, the offered steps, widths and weights, `responsive`, the presets, and the supports and presets of blocks, layouts and repeaters, with each layout's description and the address of its preview image) and omits it for a theme without one. `GET /api/v1/layouts/{key}/preview` serves a preview from the desk origin with a version in its address.

The bundled Starter 1.3.0 declares a scale for blocks only (`background`, `text`, `padding`, `margin`, `align`, `anchor`) with a `40rem` breakpoint: its five colour roles (background, text, secondary text, accent, links) as the palette, text sizes `s` to `2xl`, weights 400 and 700, spacing `s` to `xl`, and the widths `content` (the reading width) and `wide`. Blocks take no width in its single column; a child theme whose own scale adds layouts can use the `wide` token. Its stylesheet points each palette token at its dark-mode token under `prefers-color-scheme: dark`, so a designed block follows the reader's colour scheme. Starter 1.2.0 declares no scale.

### Site sections

A site section gives a subtree of the page tree its own layout family, token set and navigation, so a microsite such as "Highly Cited Researchers" keeps one look across all its pages without per-site code. Editors build the tree and sections in the desk (Pages › Page tree and Pages › Site sections); the theme declares what they can choose:

```json
{
  "section_layouts": {
    "campaign": { "label": "Campaign microsite", "token_set": "campaign" }
  },
  "token_sets": {
    "campaign": { "label": "Campaign", "values": { "accent": "#00bb55" } }
  }
}
```

- A key is lowercase words joined by single hyphens, up to 48 characters, and a label is plain text up to 120 characters. A release chain declares at most 32 section layouts and 32 token sets. A child inherits both maps and can replace an entry by key.
- A token set overrides tokens the release chain declares, each value in its type's canonical form. A section layout's `token_set` must name a declared set; its pages use it unless their section chooses another.
- The host writes one complete stylesheet per set, the release's merged tokens with the set's values on top, under the reserved asset name `tokens-{set}`. Customize values still apply to the tokens a set leaves alone. Authors cannot declare assets named `tokens-*`.
- A layout family's templates are `section-{layout}-single-{type}.html` and `section-{layout}-single.html`. They take part in the lookup after a named layout and the content-ID override, so a page keeps its own assigned layout.
- Each value is inherited separately: the nearest site section on the page's way up the tree that sets it, then for an article outside the tree the section that claims its type, then the theme default (no section layout, the release's tokens, the section's pages as navigation). A layout or token set the active theme does not declare renders as unset.
- Templates read `.SiteSection`, `.PageTree` and `.TokensURL` ([presentation data](#presentation-data-and-helpers)). Helpers are compiled once per release, so `{{asset "tokens"}}` keeps naming the release's own stylesheet.

Site sections are the `sections` [built-in module](#built-in-modules), off by default; the page tree is always on. While the module is off, `.SiteSection` is nil, pages use the ordinary lookup and token stylesheet, and stored sections stay. `{{if .Modules.sections}}` tells a template whether it is on, on every page family.

Section layouts and token sets belong to theme API 1.0 like tokens: an older 1.0 host rejects a manifest that declares them.

### Consumer API compatibility

The host currently implements theme API `1.0.0` and compiled extension API `1.0.0`. A theme declares its requirement in `theme_api`. A trusted Go module declares its requirement in `extension_api`. These versions are independent of the Pressprout binary and the theme or module release version.

| Manifest field | Accepted version syntax |
| --- | --- |
| Theme or module `version`, theme `parent.version` | One exact stable package version such as `1.2.0`. The theme installer pins the resolved parent release and its digest. |
| Theme `theme_api`, module `extension_api`, module `dependencies` values | One exact stable version or one caret range such as `^1.0.0`. Dependency ranges compare against the named module's package version. |

Every version has three decimal components of up to nine digits each. A component may be zero. Leading zeroes, prerelease labels, build metadata, a `v` prefix, and compound ranges are unsupported. An exact requirement such as `1.0.0` selects only that version. A caret specifies a minimum and keeps the first nonzero component fixed. For example, `^1.0.0` accepts `1.0.1` and `1.3.0` and excludes `2.0.0`. `^0.2.3` accepts `0.2.9` and excludes `0.3.0`, while `^0.0.3` selects `0.0.3` alone. On the current host, both `1.0.0` and `^1.0.0` work, while `1.0.1`, `^1.0.1` and `^2.0.0` fail validation.

Within a supported API major, keep documented manifest fields, template data and helpers, and Go registration and handler contracts compatible with existing consumers. Add optional fields and opt-in behavior without changing defaults. A breaking change to a documented host contract requires a new API major and an upgrade path. A change to a stored block, event payload, or module schema uses its own explicit version and migration where needed. Keep existing package IDs, extension names, and owned data stable across package releases. Private implementation details, planned helpers, and packages under `internal/` are outside this contract.

### Deterministic selection and inheritance

On the main archive and the configured posts Page, an item in `.Archive.Items` exposes `.Sticky` when the listing promotes that Post. Inside the item loop, `{{if .Sticky}}<span>{{$.Archive.StickyLabel}}</span>{{end}}` displays a localized label. The bundled template also adds the `sticky` class to the list item. An ordinary item renders without a label. [Pin a Post](publishing.md#sticky-posts)

Public article templates can opt into the host-owned consent-gated GA4 control by declaring the `measurement.ga4-consent` capability and placing `{{.Measurement}}` inside the article's `<head>`. The host supplies only its own first-party runtime; the slot is empty in previews and protected article rendering. The host's sample-template diagnostic does not prove that every conditional or content-specific template emits the slot. Search, archives, forms and other public pages are outside this initial article-only capability. Previously released themes need an explicitly versioned update to add it.

The renderer generates the following filenames from the validated route and stops at the first eligible entry. An article can select a named layout on its saved revision. An archive uses its route's type or taxonomy. The built-in layout for each page family is the final fallback.

| Public page | Theme entries, most specific first |
| --- | --- |
| Published article | `layout-{assigned-key}.html` for a declared layout, `content-{content-uuid}.html`, then for an article in a [site section](#site-sections) whose layout family the theme declares `section-{layout}-single-{type}.html` and `section-{layout}-single.html`, then `single-{type}.html`, `single.html`, `index.html` |
| All published articles for a locale | `archive.html`, `index.html` |
| Published articles of one type | `archive-{type}.html`, `archive.html`, `index.html` |
| Posts on the Page selected in Reading settings | `archive-post.html`, `archive.html`, `index.html`. The Page supplies the published title and canonical URL. The posts appear in `.Archive.Items`. |
| Localized category or tag | `taxonomy-{kind}-{slug}.html`, `taxonomy-{kind}.html`, `archive.html`, `index.html` |
| Public article search for a locale | `search.html` |
| Discussion thread or individual public comment | `discussion.html` |
| Recent public comments | `archive.html`, `index.html` |
| Missing public article, type or term | `404.html`, `index.html` |

Article, archive and search templates can display the optional `.SiteTitle` and `.Tagline` as plain text. Each value comes from the current host and the exact page locale. Unset values are empty strings, and private article previews retain the values captured when the link was issued. The general localized archive uses the site title as its heading when configured and includes the tagline in its standard description. Article, type archive, term archive and assigned Page titles retain their own text. The standard public article and archive heads include the configured title as `og:site_name` and in the `WebSite` structured data.

Archive templates receive `.Archive.Title`, `.Archive.Items`, `.Archive.Next` and `.Archive.EmptyLabel`. Each listed item has a public title, canonical URL, stable ID and publication time. Use `{{with .Excerpt}}<p>{{.}}</p>{{end}}` inside the archive or search item loop to display the published author's excerpt. In single article and preview templates the same field is `.Content.Excerpt`. An unset excerpt yields an empty string. HTML templates escape its text. A type archive also supplies `.Archive.Namespace` and `.Archive.TypeKey`, so different namespaces can share a filename. A term-specific filename accepts a portable lowercase ASCII slug of up to 64 characters. Other slugs, including Ukrainian text, use the taxonomy-kind entry. Pagination links preserve the locale, type or term, and each continuation has its own canonical URL. [Google Search guidance on paginated URLs](https://developers.google.com/search/docs/specialty/ecommerce/pagination-and-incremental-page-loading#use-urls-correctly)

Typed archive items also expose `.FeaturedImageURL`, `.FeaturedImageWidth`, `.FeaturedImageHeight`, `.FeaturedImageAlt`, `.FeaturedImageCaption` and `.Fields`. The image must have a public rendition; its alt text and caption are the media library texts in the item's language. Fields use the same theme representation as a single article and respect the retained and active schemas. The configured Posts Page also supplies cover images.

A theme can bind a published CMS Page layout to a type archive. Editors set the Page path and translations as usual. The archive template receives the title, canonical URL, language links and prepared Page body in `.Archive.Intro`. An authored page can show its introduction when it has no items.

```json
{
  "archive_pages": {
    "catalogue": { "namespace": "gallery", "type": "picture", "index_filter": "medium" }
  },
  "collections": {
    "latest-watercolours": {
      "entry": "layout-home.html",
      "namespace": "gallery",
      "type": "picture",
      "filters": { "medium": "watercolour" },
      "limit": 4
    }
  }
}
```

A type archive accepts one choice per public, filterable enumerated field, for example `?medium=watercolour&period=contemporary`. Choices combine with AND. A theme form submits to `.Archive.BaseURL`. Read its selections from `.Archive.ChoiceFilters` and use `.Archive.Next` for pagination. A single selection on the Page binding’s `index_filter` gets its own canonical URL. Other filtered views use `noindex, follow` and the unfiltered canonical.

On a public article template, `{{range index .Collections "latest-watercolours"}}` iterates over the same cards. Each declaration names an article entry, type, limit (1–100), and optional fixed choices. Up to eight collections may share an entry. An optional `match_field` selects the current article’s public text choice from the target type, for example the same medium. The currently displayed article is excluded. These collections read current publications in the visitor’s language on each request.

General article archives expose `.Archive.CommentFeeds`. Iterate over each link's `.URL` and `.Label` to display subscriptions for the current language and for all languages on the host. The standard `.Head` also advertises these subscriptions to feed readers. Type and taxonomy archives omit the links because their item filters apply to articles in those collections.

On the mixed-language recent comments page, `.Archive.RecentComments` is true. Each item supplies the author's name and article title as its label, a comment permalink, a publication date and a plain-text `.Excerpt` of up to 160 Unicode code points. Render the excerpt as ordinary template text. The same generic archive template can render this page and a localized article archive.

Archive templates can place `{{.Head}}` inside `<head>` for the escaped title, canonical URL, available feed links and taxonomy language alternates. Use it once if the template previously supplied those tags by hand. On a multilingual term's first page, `.Archive.Translations` contains the current edition and its peers in locale order. Each has `.Locale`, `.Label` and an absolute, same-origin `.URL`. A theme can use the list for a language switcher and `.Archive.TranslationsLabel` for its accessible name. Pressprout emits reciprocal language sets of up to 100 editions. A continuation cursor belongs to one language's publication order, so continuation pages only declare their own canonical URL. [Localized version guidelines](https://developers.google.com/search/docs/specialty/international/localized-versions)

Archive and taxonomy templates can link to the localized search form with `.Archive.SearchURL` and `.Archive.SearchLabel`. To override the built-in form, supply `templates/search.html`. Submit a GET form to `.Search.Action` with the field named `q`. The model includes `Query`, `QueryLabel`, `SubmitLabel`, `Submitted`, `ErrorLabel`, `EmptyLabel`, `Items`, `Next` and links back to the archive. Each item exposes the public title and canonical URL. The loader checks empty, invalid, unmatched and populated states when loading the theme.

When `.Search.HybridAvailable` is true, a custom search form can offer a checkbox named `mode` with value `hybrid`. Use `HybridLabel` and bind its checked state to `Hybrid`. Preserve a supplied `Limit` in a hidden form field. A ranked page supplies `HybridSummary` or a localized `HybridFallback` status and a `KeywordURL` with `KeywordLabel` for ordinary pagination. [Built-in search template](../internal/rendering/default-search.html)

When the operator configures an alternate search language, an empty first page can supply `.Search.AlternateURL`. Render a link with `.Search.AlternateLabel` as its accessible text and `.Search.AlternateLocale` as `hreflang`. The URL points to the selected edition on the same host and retains the reader's query.

A missing-page template can use `.NotFound.Title` and `.Locale` to offer a localized route back to the archive. It receives no request path or article data. The response carries HTTP 404 and `noindex`. The theme loader checks whether an older article index can render the data for each additional page family and uses the corresponding built-in template when needed. The operator's Diagnostics view identifies the release and template that rendered a sampled page.

For each specificity candidate, search child first and then its parents before considering the next, less-specific candidate. Thus a parent `single-resource.html` beats a child `single.html`. A child `single-resource.html` beats the parent file of the same name. Locale-specific variants, if supported, precede the neutral variant within the same specificity and inheritance tier. Locale fallback is explicit and appears in diagnostics.

Declare named article layouts in `theme.json` with `"layouts": {"brief": "Brief"}` and supply `templates/layout-brief.html`. A key starts with a lowercase ASCII letter and contains up to 64 characters using lowercase letters, digits and single hyphens between segments. Labels are plain text of up to 120 characters. A child inherits the parent's declarations and can replace a label, a template, or both. Each declaration must resolve to a compiled template. Trusted local themes read the same map from their optional `theme.json`.

The layout assignment belongs to the saved revision. Public rendering uses the published revision and the active theme, while managed preview uses its pinned revision and release. A preview without a managed release uses the built-in theme. When the renderer has no declaration for an assigned key, it proceeds to the content-ID override and the remaining candidates. Give a content-ID override a canonical lowercase UUID filename. It follows the article across slug changes and uses the exact item ID for that locale. [Editorial revision rules](publishing.md#identity-revisions-and-composable-state)

The preview template receives the pinned draft's field values in `.Content.Fields`. A field and each of its container ancestors must permit theme access in both the revision's schema and the current schema. Removing theme access takes effect the next time a preview link is opened. Private references stay outside the template model. Because each published revision renders against its retained schema version, renaming a field or Flexible Content layout key does not rewrite existing published pages: templates and readers must support both the historical and renamed keys (or re-save and republish affected pages under the new schema) to avoid silently skipping older fields or blocks.

#### Flexible Content row partials

A theme can supply `partials/layout-feature_card.html` for a Flexible Content layout whose field key is `feature_card`. Match the key exactly. A child theme can override its parent's partial. When a publisher previews one row, the partial receives `.Layout` (the field key), `.Label`, `.Locale` and `.Fields` for that occurrence. A layout without a matching partial uses the built-in field view. Article metadata and sibling rows are outside the partial's standalone context.

Use the same partial in a public article template to keep its markup in sync with the preview. For a Flexible Content field named `sections`:

```gotemplate
{{$locale := .Locale}}
{{with index .Content.Fields "sections"}}
  {{range .Value}}{{with .Flexible}}
    {{if eq .Key "feature_card"}}
      {{template "partials/layout-feature_card.html" (flexibleRow $locale .)}}
    {{end}}
  {{end}}{{end}}
{{end}}
```

Inside the partial, use `{{with index .Fields "heading"}}<h2>{{renderField .}}</h2>{{end}}` for an optional text heading. Theme helpers such as `asset` and `t` use the release and locale of the preview. [Template contract](../internal/themes/partials_test.go)

#### Related article fields

An ordered article reference with **Public in themes** enabled supplies a list of links in editorial order. Each link exposes the published title and canonical URL of an article on the same site, public host and locale. An unavailable target drops out of the list. When every target is unavailable, the field is omitted. An explicitly cleared optional field has state `null`. Single article selectors, file references and untyped UUID fields stay private.

```gotemplate
{{with index .Content.Fields "related"}}
  {{with .Value}}
    <ul>{{range .}}<li><a href="{{.URL}}">{{.Title}}</a></li>{{end}}</ul>
  {{end}}
{{end}}
```

The public renderer resolves unique targets in batches of 200 inside the revision's read transaction. A revision containing a selection marked public uses the locale's content generation in its cache key. Publishing, withdrawing or moving a target updates the next response. Previews resolve the same public links on the configured public origin.

#### Ordered image galleries

An image gallery exposes an ordered list in `.Value`. Each entry supplies `.URL`, `.Width` and `.Height` for a prepared JPEG, or a sanitized SVG whose URL ends in `.svg`. The example uses decorative images. For images that convey information, provide meaningful alternative text from an accompanying editorial field.

```gotemplate
{{with index .Content.Fields "photos"}}
  {{range .Value}}
    <img src="{{.URL}}" width="{{.Width}}" height="{{.Height}}" alt="" loading="lazy">
  {{end}}
{{end}}
```

Within a repeater row, look up the gallery in the row's `.Fields`. Readers see approved selections in the published revision. Private preview URLs belong to the linked revision and use its grant. Both paths require theme access on the gallery and every ancestor in the retained and active schemas. Unprepared versions drop out of the list. Serving images requires the configured private files directory on each instance. Themes can use the supplied URL directly and leave version selection and access checks to Pressprout. [Operator instructions](themes-and-modules.md#ordered-image-galleries)

#### Partials and template compilation

To include `partials/resource-card.html`, call `{{template "partials/resource-card.html" .}}` from a template. A child can replace the file bearing that name. An entry can also call a separately named inherited partial. Validation rejects missing dependencies and cycles. A compiled module supplies its versioned block renderer through the [extension registry](#versions-registration-and-dependencies).

The renderer compiles each entry in its own template set with the partials that entry calls. A definition local to one page cannot overwrite a definition on another page. Installation checks representative executions before the release becomes available. Each request uses a single compiled generation. [Inherited partial contracts](../internal/themes/partials_test.go) · [`html/template` reference](https://pkg.go.dev/html/template)

### Presentation data and helpers

Templates receive a versioned presentation model containing only values and reviewed rendering helpers. For a resource page it includes the configured site display name, locale `uk`, canonical route, content identity, published revision, typed public fields, prepared navigation, pagination and already authorized related content. The identity `(content_id, revision)` selects a complete immutable snapshot. Draft values never merge into a published snapshot.

| Surface | Contract |
|---|---|
| `Content.Title`, `Content.Fields` | Typed, schema-validated public values from the selected revision. Absent and null remain distinguishable where meaningful. |
| `.Content.Excerpt` | The article's authored excerpt as plain text, the same summary archives, feeds and the public API show. Empty when the editor wrote none. |
| `.Content.Tags`, `.Content.Categories` | The article's tags and categories in its language, sorted by label, or empty when it has none. Each has `.Label`, `.Slug` and `.URL`, the path of the term's public archive, so a theme can link the native archives: `{{range .Content.Tags}}<a href="{{.URL}}" rel="tag">{{.Label}}</a>{{end}}`. Password-protected articles show the same terms, and a private preview shows the previewed revision's terms and links them on the public origin. Renaming a term or changing its slug renders cached article pages in that language again. |
| `.Content.PublishedAt` | The first publication time of the article's edition in UTC. A private preview of an edition that was never published has the zero time, so test it with `{{if not .Content.PublishedAt.IsZero}}`. Format it for readers with `{{.Dates.Date .Content.PublishedAt}}` and keep the machine-readable attribute in UTC: `<time datetime="{{.Content.PublishedAt.Format "2006-01-02T15:04:05Z07:00"}}">`. |
| `.Content.FeaturedImageURL`, `.Content.FeaturedImageWidth`, `.Content.FeaturedImageHeight` | An approved cover (a JPEG, or a sanitized SVG whose URL ends in `.svg`) and its intrinsic dimensions. Test the URL before rendering an image. On a public page it belongs to the current publication. On a private preview it belongs to the exact preview grant. |
| `.Content.FeaturedImageAlt`, `.Content.FeaturedImageCaption` | The cover's alt text and caption as plain text: the defaults set for the image in the media library, in the article's language. Each is empty when the image has none in that language; no other language stands in. A figure can print the caption with `{{with .Content.FeaturedImageCaption}}<figcaption>{{.}}</figcaption>{{end}}` and the alt text with `alt="{{.Content.FeaturedImageAlt}}"`. Password-protected articles and private previews carry the same texts. Editing them in the media library renders cached article pages again. |
| `.Content.Blocks` image entries | Each approved occurrence has `.Type` equal to `image`, an `.Image.URL`, `.Image.Width` and `.Image.Height`, and plain-text `.Alt` and `.Caption`. A figure can render its caption with `{{if .Caption}}<figcaption>{{.Caption}}</figcaption>{{end}}`. The grant selects the URL for a public page or private preview. Unapproved image blocks are omitted from the template input. |
| `asset` | Resolve a file declared in the theme package. For links and media already prepared by the host, read the URL on the value, such as `.URL` or `.Image.URL`. |
| `t` | Namespaced translation key, arguments and plural information with deterministic locale fallback. |
| `renderBlocks .Content.Blocks` | Render prepared blocks in editorial order with the same HTML as the built-in theme. Nested lists use semantic `ul`, `ol` and `li` elements. A rich-text block with `.Blockquote` set wraps its paragraphs in a `blockquote`. A link spanning multiple emphasis runs remains a single focus target. Themes rendering runs manually can read `.Href`, `.Target` and the prepared `.Rel`, which includes `noopener` for new-tab links. Render `.Superscript` and `.Subscript` runs with `sup` and `sub` respectively. The helper preserves occurrence IDs and uses approved image and link URLs. It performs no queries. |
| `renderBreadcrumbs .Breadcrumbs .Locale` | Render article ancestors as links in a localized navigation landmark and mark the current article with `aria-current="page"`. Each prepared step has a `.Name` and `.URL`. The helper renders nothing in private previews. |
| `.Content.ModuleFields` | Named integers from enabled modules for the selected content type and revision. Read an optional value with `{{with index .Content.ModuleFields "library.reading-time"}}`. The same field name works in published articles and pinned previews. |
| `.Navigation` | The selected menu in the request locale. Items expose `.Label`, `.Group`, `.URL`, `.Children`, `.Title`, `.NewTab`, `.Rel` and `.Class`. Use `.LinkRel` for the rendered relationship tokens, including `noopener` when a link opens in a new tab. `.Class` holds the editor's CSS class names separated by single spaces, each matching `-?[A-Za-z_][A-Za-z0-9_-]*`, or is empty; the built-in navigation puts it on the item's `li`, as WordPress does: `<li{{with .Class}} class="{{.}}"{{end}}>`. |
| `.SiteSection` | The [site section](#site-sections) of the article, or nil outside one. `.Key`; `.Title` and `.URL` of its root page in the page's language; `.Layout` and `.TokenSet`, the layout family and token set this theme applies (empty when none); `.Menu`, its navigation as items like `.Navigation` (a saved menu, or its published pages); `.Pages`, its published pages below the root as nested links. Test it with `{{with .SiteSection}}`. |
| `.PageTree` | The article's place in the page tree, or nil when it is not placed. `.Ancestors` from the top, `.Siblings` with the article itself and `.Children`, each published in the page's language. A link has `.Title`, `.URL`, `.Current` for the article shown, `.Active` for it and its ancestors, and `.Children`. |
| `.Modules` | Every [built-in module](#built-in-modules) by ID, each `true` or `false`, such as `{{if .Modules.forms}}` or `{{if .Modules.sections}}`. Every page family has it: articles, archives, search, discussion pages, the 404 page, password pages and previews. |
| `.TokensURL` | The token stylesheet for this page: its site section's token set, else the release's `tokens` stylesheet; empty for a theme without tokens. Link it in a shared head partial instead of `{{asset "tokens"}}` so section pages get their look. |
| `.Dates` | Public dates in the site's time zone and with the date and time formats of General settings. `{{$.Dates.Date .PublishedAt}}`, `{{$.Dates.Time .PublishedAt}}` and `{{$.Dates.DateTime .PublishedAt}}` format an instant; `{{$.Dates.Format .PublishedAt "j F Y"}}` uses an explicit format; `{{($.Dates.Local .PublishedAt).Format "2006-01-02"}}` gives a Go layout the local time; `{{$.Dates.Zone .PublishedAt}}` names the zone and `.Dates.WeekStart` is the first day of the week (0 Sunday). Formats use WordPress letters (`d j m n Y y F M D l S N` for dates, `H G h g i s a A T P O` for times, a backslash keeps the next letter as text). Month and weekday names follow the page locale from the host's text catalogs (`internal/i18n/locales/<tag>.json`, namespaces `dates`, `dates.genitive` and `dates.short`; English, Ukrainian and Polish ship today), with the genitive month after a day where a catalog supplies it. A language without names uses English. Inside a `range` reach the helper through `$`. Keep machine-readable attributes in UTC, as the built-in templates do. |

Use `{{renderField (index .Content.Fields "story")}}` in an HTML body to present an optional scalar field. It escapes ordinary text, displays exact decimals and prices, and formats instants in UTC. If the retained and current schemas both declare a public HTML-source text field, it reconstructs paragraphs, emphasis, strike, code, superscript, subscript, links with an HTTPS or relative destination, hard breaks, headings, block quotes, and ordered or unordered lists. An ordered list accepts a numeric start. An unknown element, extra attribute, comment or dynamic shortcode suppresses the whole rich field. The helper also returns an empty result for a missing, null or structured field. Use the typed values above for collections. Accessing `.Value` directly continues to give the theme the original value with contextual template escaping.

#### Videos

A public field with `reference_editor` `video` gives the browser's own player when the operator allowed the selected MP4 to play. `renderField` prints it:

```gotemplate
{{with index .Content.Fields "film"}}<figure>{{renderField .}}</figure>{{end}}
```

```html
<video controls playsinline preload="metadata" width="1620" height="1080" poster="…" src="…"><track kind="subtitles" src="…" srclang="uk" label="Українська"></video>
```

The player never starts by itself and loads only the file's headers and the poster until the reader presses play. `width` and `height` are the video's displayed size, which reserves the space before it loads; limit it in the stylesheet, as for images: `video { max-width: 100%; height: auto; }`. In a flexible layout's partial use `.Fields` the same way.

For other markup read `.Value`: `.URL`, `.Width`, `.Height`, `.Duration` (a Go duration, such as `14m9s`), `.PosterURL` (empty without a poster) and `.Subtitles`, each with `.URL`, `.Locale` and `.Label`, the page's language first. The field is absent while playback is not allowed, in previews and on password-protected pages, so wrap it in `with`. The addresses belong to the article that plays the video and cannot be used on another page. [Public video](storage.md#public-video)

To include breadcrumbs and their matching JSON-LD, place the helper once where readers can see it on every published article using that template. It can live in the article entry or a partial called by that entry. The host detects the helper when it compiles the theme. A template that builds its own links by iterating over `.Breadcrumbs` controls its own breadcrumb markup.

On Ukrainian editions, the default Post and Page type labels appear as **Допис** and **Сторінка** in the trail, the linked type archive and the breadcrumb JSON-LD. A publisher's renamed type and custom type labels retain the site's wording. [Public label contract](../internal/httpserver/typed_archive_test.go)

The proposed `url` and `mediaURL` helpers and editor-inserted query blocks are planned additions. Themes can already declare bounded collections for article templates.

Declare the menu key for each custom entry in `theme.json`, for example `"navigation": {"single-resource.html": "trail-menu", "archive.html": "primary"}`. A child can override a declaration or set its value to an empty string to disable it. The built-in article and archive templates use the `primary` key. An undeclared custom template receives an empty menu. Each declared key is a menu location: operators choose per locale which saved menu it shows under Appearance → Menus → Manage locations, and a location without a choice shows the menu saved under the same key. Name the locations for operators with [`navigation_locations`](#description-screenshot-and-menu-location-labels). Templates can use `{{with .Navigation}}` to omit the navigation landmark when there are no visible links. Public menu resolution supports up to 100 entries across four levels. [Managed theme example](../testdata/theme-navigation)

Render a group label as text and recurse into its children. Render an article or custom URL as an anchor. An unavailable article hides its subtree. A group drops out when it has no visible children, so the template receives only groups with something to navigate to. [Default theme navigation](../internal/rendering/default-navigation.html)

A theme can provide this complete `templates/single-resource.html` entry. The same entry serves public resources and a private preview that selects this theme generation. In preview, a resource-summary link opens its target on the public origin.

```gotemplate
<!doctype html>
<html lang="{{.Locale}}">
  <head><meta charset="utf-8">{{.Head}}</head>
  <body>
    {{renderBreadcrumbs .Breadcrumbs .Locale}}
    <article>
      <h1>{{.Content.Title}}</h1>
      {{renderBlocks .Content.Blocks}}
    </article>
  </body>
</html>
```

Keep helpers small and deterministic. Do not expose arbitrary SQL, unrestricted network calls, filesystem access or unbounded content queries. Declarative query blocks specify type, filters, ordering, maximum results and relationships. Application services authorize and batch them before rendering. Rendering a repeater must not cause one query per row. Helper errors carry template name and source location without exposing secrets or private field values.

The engine escapes ordinary values contextually. Do not offer a general `safeHTML` escape hatch to content editors. Imported HTML goes through a reviewed sanitizer, and URL attributes follow an explicit scheme policy. Installing a theme grants its author control over the literal HTML and scripts delivered to visitors. Go assumes this author is trusted. [template security model](https://pkg.go.dev/html/template#hdr-Security_Model) and [bluemonday sanitizer](https://github.com/microcosm-cc/bluemonday).

#### Article language choices

Single-article templates and their partials can read `.Content.Translations`. Each choice provides its language tag (`.Locale`), native name (`.Label`), destination (`.URL`), destination language (`.TargetLocale`) and current-page flag (`.Current`). The theme owns the markup. For example, a theme can put these links in its header.

```html
{{if gt (len .Content.Translations) 1}}
<nav aria-label="{{.Content.TranslationsLabel}}">
  {{range .Content.Translations}}
    {{if .URL}}<a href="{{.URL}}" hreflang="{{.TargetLocale}}"{{if .Current}} aria-current="page"{{end}}><bdi lang="{{.Locale}}">{{.Label}}</bdi></a>
    {{else}}<bdi lang="{{.Locale}}">{{.Label}}</bdi>{{end}}
    {{with .Note}}({{.}}){{end}}
  {{end}}
</nav>
{{end}}
```

Published editions link directly to their canonical URLs. An optional content fallback adds the reader languages configured for the host. For a missing translation, `.Note` describes the fallback in the article's language, or explains that the translation is unavailable. An unavailable choice has an empty URL. Older themes that explicitly link to `.Content.LanguagePickerURL` can continue using the standalone chooser. When a page has no other language to offer, as on a one-language site, both `.Content.Translations` and `.Content.LanguagePickerURL` are empty.

### Theme messages

Keep interface messages in `locales/<tag>.json`, using canonical BCP 47 tags such as `en`, `uk` and `uk-UA`. A theme manifest can set `default_locale`. A child inherits its parent's default unless it supplies one. Without either setting, the default is `en`. For each key the helper checks the requested locale and its BCP 47 parents, then the default locale and its parents, then `und` if supplied. Within the same locale a child replaces an individual message and inherits the remaining parent messages.

Call `{{t .Locale "library.welcome" .Content.Title}}` with a literal namespaced key. A message string can use positional placeholders `{0}` through `{7}`. A plural message is an object containing `other` and any applicable cardinal forms `zero`, `one`, `two`, `few` and `many`. In `{{t .Locale "library.revisions" .Content.Revision}}`, the nonnegative integer first argument selects the form for the resolved locale and can also appear as `{0}`. Keep the same argument count and plural shape for a key across locales. Installation checks that calls have a default fallback and the expected argument count. Values remain plain text and go through the template's contextual escaping.

Theme messages use the package file limit of 4 MiB per locale file. A theme may use up to 256 locale tags, subject to the package directory limit. All effective locales share a 16 MiB budget. Each distinct key in a locale costs 256 bytes for bookkeeping plus the UTF-8 bytes of its key and JSON value. Overriding an inherited key replaces its cost. Adding a new key charges the same budget. The loader rejects the complete change when it would exceed that budget. This allows more than 512 short messages in a locale. Text and each plural form still allow up to 4,096 UTF-8 bytes, with up to 32 KiB of rendered output per call.

Install the three packages into the theme repository used by `serve`.

```sh
go run ./cmd/pressprout theme install --source themes/starter
go run ./cmd/pressprout theme install --source themes/locale-demo
go run ./cmd/pressprout theme install --source themes/locale-demo-child
```

Activate `pressprout.locale-demo-child` version `1.0.0` using the site's current theme generation and open English and Ukrainian articles. The child replaces the Ukrainian welcome, includes a `uk-UA` variant, inherits the parent's plural forms and uses the English credits when no Ukrainian credits exist. Both locale demo packages are separate immutable releases.

### Assets, styles and editor workflow

The `asset` helper returns a same-origin `/theme-assets/` URL containing the owning package ID, version, digest and declared asset name. A child inherits the parent's asset and can declare its own file under the same logical name. The HTTP handler serves the declared MIME type, a content-hash ETag and one year of immutable caching. Retain earlier releases while pages can still reference their assets. Uploaded media and grant-protected files follow separate delivery rules.

Ship styles as declared CSS assets in the theme package. Values a site may change, such as colors, widths and fonts, belong in [design tokens](#design-tokens): Customize then edits them without changing the package. The 1.0 manifest accepts the asset declarations shown above.

An operator installs packages through the local CLI. An unscoped administrator or a site-wide custom role with the `themes` capability can read the catalog and the selection, save customizations and visual designs, preview them, and activate and roll back installed releases in the desk. An account that reads drafts (content, SEO or publishing) can browse installed releases for previews within its grant; a theme manager needs one of those capabilities as well to create preview links with real articles.

1. Generate a standalone author package with `pressprout theme scaffold --id studio.journal --output ./journal-theme`. Edit the HTML and CSS under that directory. The package starts at version `1.0.0` and installs with its own ID. For a child override, declare the exact parent release, put the same candidate filename under the child's `templates/` directory and list the entrypoint in the child manifest without the extension. For a shared partial, call its logical filename, for example `{{template "partials/credits.html" .}}`. [Create your own theme](guides/custom-themes.md#2-scaffold-a-new-theme)
2. Install the parent and then the candidate with `pressprout theme install --source <directory>`. Installation checks entries, partials, message calls and asset paths. For a fixed local theme, point `pressprout serve --theme-dir` at the package directory and restart after template edits.
3. Save the article draft. Under **Publication**, check **Preview an installed theme**, choose a release and select **Create preview link**. You can also enter the ID and version manually. Check the release and revision next to **Open preview**. The link pins both on the separate preview origin.
4. Open **Themes**, review the installed release and confirm **Activate this release**. From the CLI, inspect `theme status` and pass its generation to `theme activate --expected-generation`. Open equivalent public articles in the supported languages and check the winning template in **Diagnostics**.
5. Choose **Review rollback** to see the release you can restore. The equivalent CLI command is `theme rollback --site-id SITE_ID --expected-generation N`. To return to the built-in templates from any installed release, choose **Review restore to default**, then **Restore the default theme**. The CLI equivalent is `theme restore-default --site-id SITE_ID --expected-generation N`. Use the generation from `theme status`. Restoring the default records a history entry and leaves the replaced release available for rollback. Keep the installed releases for pinned previews and diagnostics. [Install, activate and roll back a theme](guides/custom-themes.md#6-preflight-install--rollback)

Send `POST /api/v1/content/<content-id>/previews` with the saved draft revision and installed release ID and version. The request uses the desk session and its configured `Origin` header.

```json
{"revision": 2, "theme": {"id": "pressprout.locale-demo-child", "version": "1.0.0"}}
```

Preview uses the public renderer with a scoped, expiring grant. The response is private and non-cacheable, and draft assets remain protected. Review the draft at representative viewport sizes and with assistive technology before asking an operator to activate the release. [Preview API](../internal/httpapi/openapi.json)

### Caching, failure and provenance

Theme generation and style generation are part of every rendered-HTML cache key. Activating or rolling back a theme changes the key of every page at once, and the previous entries stop matching. Compiled template sets are cached per theme generation and entry layout. A helper, query block or module contribution declares the dependency scope it reads. Include any other real output dimension in the key, or exclude that response from caching. Preview, personalized, private and debug responses bypass the anonymous cache.

Activation leaves the HTML cache cold. Miss collapsing and the render cap bound that load. Because the key includes the theme generation, an operator can also render the most requested routes with the candidate generation before switching. The full key, the gate that precedes every hit and the HTTP policy are specified in [Caching](platform-services.md#caching).

Activation validation failure leaves the current generation active. Render into a bounded buffer before sending success headers so execution failures can return a complete error response. Never fall back from a private or missing revision to another visible revision as an error-recovery shortcut. A known-good theme rollback is an operator action and must not silently change publication state.

With request diagnostics enabled (`--trace-every` greater than zero), sign in as a site operator. Open a published public article in the desk and choose **Trace live page** under **Publication**. The action renders that article through the configured public host even when its page is already cached or the sampling interval is high. Expand the trace in the desk or open its JSON link. Read `template_source` for the exact winning release and file, `template_lookup.candidates` for names tried through the winner, `template_lookup.packages` for the child-to-parent package order, and `template_lookup.dependencies` for shared templates used by the entry. A content-ID candidate with no matching template appears as `content-{id}.html`.

Read `template_lookup.locale` and `template_lookup.catalogs` for the page locale and available fallback order. For example, `["uk", "en"]` means a missing Ukrainian message can use the English catalog. To identify which catalog supplied one key, compare the rendered text with the key in the ordered catalogs. The trace lists catalog order and omits individual message values. A cache hit reports the template and dependencies that produced the reused HTML. [Request diagnostics](guides/troubleshooting.md#b-tools--diagnostics-admintoolsdiagnostics)

In **Diagnostics**, expand a sampled article, archive or themed 404. The trace records the candidate list through the selected filename, the configured release chain and the logical sources of shared templates reachable from the selected entry. The list includes shared templates called inside conditional branches. On a cache hit the desk identifies the serving template and the reuse of rendered HTML. [Inspect request diagnostics](guides/troubleshooting.md#b-tools--diagnostics-admintoolsdiagnostics)

### Public discussion

An article template receives `.Content.DiscussionURL` when its published edition has an open discussion or approved comments. Wrap the link in `{{with .Content.DiscussionURL}}` so it appears only when the destination is available. Draft previews omit the link.

A theme can supply `templates/discussion.html`. The active child theme inherits this entry from its parent and can fall back to the built-in localized page. Each item carries its public ID, author display name, original plain-text body, kind and UTC creation time. A reply includes `.ParentID` and `.ParentAuthor` when its parent is approved. Use ordinary HTML template interpolation for authors, comment bodies and editable form values so the renderer escapes them.

Render the top-level form when `.Discussion.Form` is present. Each approved item can have a `.ReplyForm` with its own request ID and parent ID. Use the same fields for `.Discussion.RetryForm` so a failed POST can preserve the submitted values and reuse its request ID. Render `.Discussion.Submitted` as a generic pending message, `.Discussion.Problem` as user-facing feedback, and `.Discussion.Restart` as a link back to a fresh form or a new reply target. The server issues the action and IDs.

The same template renders a whole discussion and a single approved comment. On a single-comment page, `.Discussion.ThreadURL` links back to all comments. Each item's `.URL` is its stable permalink. The standard `.Head` advertises `.Discussion.FeedURL` to RSS readers. Themes can also display a subscription link.

```html
<main>
  <a href="{{.Discussion.ArticleURL}}">{{.Discussion.Title}}</a>
  <h1>Discussion</h1>
  {{with .Discussion.ThreadURL}}<a href="{{.}}">All comments</a>{{end}}
  {{with .Discussion.FeedURL}}<a href="{{.}}">Discussion RSS feed</a>{{end}}
  {{if .Discussion.Submitted}}<p role="status">Your comment is awaiting moderation.</p>{{end}}
  {{with .Discussion.Problem}}<p role="alert">{{.}}</p>{{end}}
  {{with .Discussion.Restart}}<a href="{{.}}">Return to discussion</a>{{end}}
  {{if not .Discussion.Open}}<p>Discussion is closed.</p>{{end}}
  {{with .Discussion.RetryForm}}{{template "comment-form" .}}{{end}}
  <ol>{{range .Discussion.Items}}
    <li id="comment-{{.ID}}">
      <strong>{{.AuthorName}}</strong>
      {{with .URL}}<a href="{{.}}">Comment permalink</a>{{end}}
      {{with .ParentAuthor}}<p>Reply to {{.}}</p>{{end}}
      <p>{{.Body}}</p>
      {{with .ReplyForm}}
      <details><summary>Reply</summary>{{template "comment-form" .}}</details>
      {{end}}
    </li>
  {{end}}</ol>
  {{with .Discussion.Next}}<a rel="next" href="{{.}}">Older comments</a>{{end}}
  {{with .Discussion.Form}}{{template "comment-form" .}}{{end}}
</main>

{{define "comment-form"}}
<form method="post" action="{{.Action}}">
  <input type="hidden" name="request_id" value="{{.RequestID}}">
  <input type="hidden" name="parent_id" value="{{.ParentID}}">
  <label>Display name <input name="author_name" value="{{.AuthorName}}" maxlength="{{.AuthorNameLimit}}" required></label>
  <label>Comment <textarea name="body" maxlength="{{.BodyLimit}}" required>{{.Body}}</textarea></label>
  <button type="submit">Submit for moderation</button>
</form>
{{end}}
```

Each discussion request checks the current publication on that host and reads approved entries with a keyset cursor. The response uses `no-store` so a later moderation decision takes effect on the next read. Search robots receive `noindex, nofollow` on the standalone discussion URL. The article keeps its own SEO settings. Keep form data in the POST body and use the supplied same-origin action without a query string. The redirect's `submitted=1` is a generic display flag and carries no submission data. [Public reader](../internal/storage/public_discussion.go) · [Built-in localized template](../internal/rendering/default-discussion.html)

## Built-in modules

A built-in module is a feature area of the Pressprout executable that a site turns on or off. The registry is `internal/builtinmodules`. It lists the modules, their titles, whether each is on for a new site, the modules each depends on and the serve settings each needs. The [user guide](reference/modules-and-capabilities.md) lists them and shows the commands.

A built-in module ID is one word, such as `forms` or `headless-api`. A compiled module ID always has a dot, such as `library.resource-tools` ([extension packages](#extension-packages-and-ownership)). Both kinds keep their state in `module_states`, and the dot keeps their IDs apart ([storage](storage.md#built-in-module-state)). A row missing for a built-in module added later means that module's default. A running instance reads the state at most once a second, so a change by the command line or another instance reaches it within a second. A change on the instance itself applies at once.

While a built-in module is off:

- Every desk API operation of the module answers 404 `urn:pressprout:problem:module_disabled` before authentication, because the module is "not there". `x-pressprout-operation.module` in the [OpenAPI document](../internal/httpapi/openapi.json) names the module of each operation ([catalog](api-operation-catalog.md)).
- Its public routes answer the same problem: announcements, consent and measurement, the headless API and `/llms.txt`, forms, downloads and discussion. Form definitions and discussions in the headless API need the `forms` or `discussion` module as well as `headless-api`. The WordPress comment feed addresses stop redirecting while `import` or `discussion` is off. `/mcp`, `/oauth/*` and the agents' OAuth well-known documents follow `agents`.
- Its machine operations leave remote MCP tool lists, and an integration key's calls answer 404 `module_disabled` while `api-keys` is off. Storage refuses them for every credential.
- Its commands refuse, its background jobs wait or skip, a running `quality sweep --every` pauses and keeps its place, and its desk screens, menu entries and role capabilities are hidden. A role keeps the capability bits it already holds.
- Its data stays, and backups include `module_states` like every table. Turning `agents` off also ends every live agent connection.

A module that depends on another needs it on: turning `agents` on needs `api-keys`. The desk answers 409 `module-required` when a change would break a dependency or an active theme's requirement.

### Announcements

The [Announcements module](guides/platform-features.md#announcements) adds a same-origin loader to successful public articles, pages, archives, search results and discussions. Previews, password-protected content, feeds and headless API responses use separate rendering paths. The loader goes immediately before `</body>`. Include that closing tag in your theme's full pages. Fragments without it stay unchanged. A custom content security policy must allow same-origin script, style and fetch requests.

Only the loader and page language enter the HTML cache. On each page load the browser requests `GET /_pressprout/announcements/current` with the language and decoded pathname, omitting credentials, query parameters from the page and the referrer. The server checks the rules in priority order and returns one public message or HTTP 204 with `Cache-Control: private, no-store`. Start times are inclusive and end times exclusive. Targeting controls placement. Anyone can request a path and language, so keep sensitive data out of published messages.

The loader renders plain text in a shadow root. It stores a content digest in session storage only after dismissal. The native dialog supports Escape and yields to the site's consent prompt. Disabling the module removes the loader and gates all four public routes.

[Announcement analytics](consent.md#announcement-events) also needs the host's consent slot. With permission, the browser posts actions to `/_pressprout/announcements/event` and uses the existing Google adapters where eligible. Keep the consent slot in the document head so the controller initializes before the announcement loader.

### Modules in templates

Every page family receives `.Modules`, so a template can hide markup for a module that is off, for example `{{if .Modules.forms}}`. The set is part of the render gate, so a module change renders cached pages anew. Themes draw their own form and comment markup. A theme should test `.Modules.forms` and `.Modules.discussion`, or require the module, so it shows no form while the module is off.

### Requiring a module in theme.json

A theme release lists `module:<id>` in `requires` when it cannot work without a built-in module:

```json
{ "requires": ["content.translations", "module:forms"] }
```

An unknown module ID fails manifest validation. Only an explicit `module:<id>` requires a module; capabilities such as `consent.preferences-v1` and `measurement.ga4-consent` mean that the host supports the slot, not that consent is on. [Theme requirements](theme-compatibility.md)

- Activating a release is refused while a module it requires is off.
- Turning a module off is refused while the active theme (or a parent in its chain) requires it, with 409 `module-required`. Activate another theme first.

Both checks are serialized on the `core.content` row lock, so a theme activation and a module change cannot cross.

## Extension packages and ownership

The host recognizes two extension classes in v1.

- Declarative packages register schema definitions, field groups, layouts, translation catalogs and validated configuration. They cannot execute arbitrary server code. Embedded executable browser assets change their trust classification.
- Trusted Go modules register through an explicit function in a custom build. They share the application's process and privileges. Capability declarations make service use reviewable, but cannot sandbox malicious native code.

The host owns content identity, publication transactions, physical identifier allocation, routing, permissions, HTML head composition and credential references. Modules own their registered names, migration history and declared data. They must use host services for content, media, downloads and mail rather than bypassing their invariants. Module-owned tables use a host-allocated prefix and retain a registered owner. A module migration has to run on every certified engine and reach its tables through that prefix, so one raw SQL file is not enough. Each module's history lives in its own migrations table. Settle the format with the first module: one script per engine family, or a schema description the host turns into DDL. Core's SEO, forms and mail features should use the same public registration surfaces to reveal gaps before promising external stability.

### Versions, registration and dependencies

The compiled registry binds one release per registered module ID. It validates each required dependency against that release before returning the registry. Dependencies come before dependents. Numeric order and then namespaced ID determine the order within each dependency tier. Registration fails for missing dependencies, incompatible ranges, cycles, duplicate IDs and invalid hook bindings. [Manifest syntax and API policy](#consumer-api-compatibility)

Names such as `library.reading-time` belong to the registered `library` namespace. Reserve `core` and enforce each package owner's namespace. Labels can change without changing durable identity. Ownership transfer and published-name changes require an explicit migration, not a new display label. Admin bundles, permissions, routes, translation keys, jobs and event consumers all have namespaced identities.

A trusted Go module imports `github.com/RCooLeR/Pressprout/pkg/extension`. The site executable imports `github.com/RCooLeR/Pressprout/pkg/host` and passes each registration function to `host.Run`. The author-facing package provides the manifest and hook specs, `Builder` and `Handlers` for registration, and the `Action`, `Consumer` and `BlockRenderer` handler types with their prepared inputs and outputs. Use keyed struct literals so optional fields can be added without requiring edits to a module. The compiled host calls the module's explicit registration function before building its registry. A module embeds `module.json` and its migrations and binds one Go handler per declared ID. A renderer can support several versions of its block. The registry passes the selected version in `BlockInput.Version` and rejects a second package claiming the same block ID. [Go extension package](../pkg/extension) · [Resource Tools manifest](../internal/modules/resourcetools/module.json) · [Resource Tools registration](../internal/modules/resourcetools/register.go)

```go
//go:embed module.json migrations
var files embed.FS

func Register(r *extension.Builder) error {
    return r.ModuleWithHandlers(files, extension.Handlers{
        Actions:   map[string]extension.Action{ReadingTime: readingTime},
        Consumers: map[string]extension.Consumer{Projection: projectPublished},
        Renderers: map[string]extension.BlockRenderer{Summary: renderSummary},
    })
}
```

Registration collects declarations and validates the graph. It must not create side effects merely because a package was imported. Host-issued scoped services carry actor/site context for user actions and an explicit system identity for jobs. A module's declared permission does not grant an editor that permission.

### Build a custom executable

A site can keep its Go modules and executable in its own repository. For a local build, put a checkout of Pressprout next to a new directory called `library-site`. Run these commands from `library-site` to point Go at that checkout.

```sh
go mod init example.org/library-site
go mod edit -require=github.com/RCooLeR/Pressprout@v0.0.0 -replace=github.com/RCooLeR/Pressprout=../Pressprout
```

Create `module.json` in `library-site`. This example registers an action, run by accounts with the site-wide `settings` capability, that counts the Unicode code points in a published article's prepared text.

```json
{
  "id": "library.text-stats",
  "version": "1.0.0",
  "extension_api": "^1.0.0",
  "kind": "trusted-go",
  "dependencies": {"core.content": "^1.0.0"},
  "capabilities": ["content.read-published", "audit.record"],
  "actions": [{"id": "library.text-stats.characters", "permission": "site.operate"}]
}
```

Put the following in `main.go` beside the manifest. A larger module can export the same registration function from its own Go package.

```go
package main

import (
    "context"
    "embed"
    "encoding/json"
    "fmt"
    "os"
    "os/signal"
    "syscall"
    "unicode/utf8"

    "github.com/RCooLeR/Pressprout/pkg/extension"
    "github.com/RCooLeR/Pressprout/pkg/host"
)

//go:embed module.json
var files embed.FS

func characters(ctx context.Context, article extension.Article) (json.RawMessage, error) {
    if err := ctx.Err(); err != nil {
        return nil, err
    }
    return json.Marshal(map[string]int{"characters": utf8.RuneCountInString(article.Text)})
}

func register(builder *extension.Builder) error {
    return builder.Module(files, map[string]extension.Action{"library.text-stats.characters": characters})
}

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
    defer stop()
    if err := host.Run(ctx, os.Args, os.Stdout, register); err != nil {
        fmt.Fprintln(os.Stderr, err)
        os.Exit(1)
    }
}
```

```sh
go mod tidy
go build -o pressprout .
./pressprout module check
./pressprout module list
```

The list includes `core.content`, `library.resource-tools` and `library.text-stats`. With the installation's database configured, run `./pressprout migrate`, then `./pressprout module enable --module library.text-stats`. Serve the site and run workers with this binary. Keep it alongside the installation backup so the restore command can reproduce its compiled module inventory. [Install and operate compiled modules](themes-and-modules.md#build-a-custom-executable)

Open a publicly visible article in the desk as a site-wide administrator. Under **Publication → Module actions**, select `library.text-stats.characters`. The result includes the Unicode code point count, published revision and audit ID. A module can supply an optional plain-text `label` on its action declaration, such as `"label": "Count characters"`. The desk displays that label with the registered action ID. A manifest change affects the package fingerprint, so increment the module's version when adding a label to a previously installed release.

An operator client on the desk origin can discover actions with `GET /api/v1/content/{id}/module-actions?revision=N`. The list includes actions that match the published content type and the enabled module release in this executable. To run the example, send `POST /api/v1/modules/actions/library.text-stats.characters` with the published article's `content_id` and integer `revision` in a JSON object. The response identifies the audited invocation and returns the count in `data.characters`. [Module action HTTP contract](../internal/httpapi/openapi.json)

### Hooks and durable events

Synchronous validation and transformation hooks run in a deterministic order with cancellation, input/output limits and a documented error contract. Validation may return field errors. Infrastructure failures abort the action. Transformations must be deterministic and repeatable across transaction retries. Do not perform mail, webhooks or other irreversible effects in a pre-commit hook. The host owns transaction boundaries and validates transformed output again.

`content.published` is an after-commit event. Store its outbox record in the same transaction as the publication pointer, canonical route and public listing. Consumers can only observe it after commit. The following example identifies the precise public transition.

```json
{
  "event_id": "0199ab31-42c0-7000-8000-000000000001",
  "name": "content.published",
  "version": 1,
  "site_id": "0199ab31-42c0-7000-8000-000000000002",
  "content_id": "0199ab31-42c0-7000-8000-000000000003",
  "revision": 7,
  "publication_generation": 12,
  "type": "resource",
  "locale": "uk",
  "visibility": "public",
  "occurred_at": "2026-03-14T09:30:00.000000Z"
}
```

Identifiers in the payload are illustrative application-generated UUIDs. `publication_generation` is the monotonic per-item counter stored on `content_items`. Increment it in every committed public-state transition, including publish, republish, rollback publication and unpublish. A revision identifies content bytes, while this counter orders public-state changes even when an older revision becomes public again. An unpublish event carries the new generation and an explicit unpublished state rather than inventing a new article revision. A visibility change arrives as `content.published` with the same revision, a higher generation and the new `visibility`.

Delivery is at least once. A consumer deduplicates by site, its stable namespaced consumer ID and event ID, and loads the named `(content_id, revision)` rather than whichever revision is newest. Keep consumer identity stable across compatible package upgrades so retries retain their completion history. Version an incompatible consumer contract explicitly and define its replay plan. Jobs carry the original event and correlation ID. Lease expiration, retry with backoff, bounded attempts, a visible failed queue and authorized replay are host responsibilities.

Consumers have no global delivery-order guarantee. A projection consumer updates its per-content public pointer only when the event's publication generation exceeds its recorded generation, using an atomic compare-and-update. Record unpublish generations as tombstones so a delayed publish cannot restore removed public output. Equal generations are duplicate/no-op transitions. Independent consumers do not imply execution order. A workflow that needs ordered dependent steps must declare that workflow explicitly. Preserve sufficient event and revision data for the supported replay window.

For an external effect, storing local completion cannot make a remote request exactly once. Use provider idempotency keys where supported. Otherwise record ambiguous delivery and apply the service's reconciliation policy. A failed subscriber cannot roll back a committed publication. See the [transactional outbox pattern](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html).

### Field and block contracts

A field registration defines a durable ID, value schema/version, serialization, validation, defaults, localization policy, access rules, admin widget, public formatter, import/export mapping and migrations. Conditional editor visibility is separate from read/write authorization. Repeater rows and blocks retain stable IDs when reordered. Queryable fields declare their supported filter and sort semantics. The host decides portable physical indexes.

A block stores namespaced type, schema version, stable instance ID, validated attributes and ordered children. Declare allowed nesting, limits, editor component, public renderer and migrations. Rich text is structured content inside a block. A renderer receives prepared authorized data and cannot run arbitrary queries from templates. Unknown or disabled blocks preserve their original payload and appear as editable diagnostic placeholders in admin. Public rendering uses a declared safe fallback or omits the unavailable block with an internal diagnostic. Preserve the original payload for authorized export. Required layout failures may instead fail activation or publishing under explicit schema policy.

For `core.heading`, version 1 stores `attrs.level` and plain `attrs.text`. Version 2 stores the level and `attrs.document`, a native rich-text document with one paragraph. Both expose the heading level and visible text to templates. Use `{{renderBlocks .Content.Blocks}}` to retain the heading's ID, level, linked runs, emphasis and scientific notation. A custom template that prints only `.Text` opts into plain text. [Heading contract](../internal/content/blocks_test.go) · [Editor controls](guides/editorial-and-publishing.md#2-writing--structuring-content)

When loading old revisions, retain a compatible renderer/schema decoder or migrate a copy through a tested conversion. Never silently rewrite historical snapshots on read. Unsupported imports remain identifiable and exportable. The [WordPress static/dynamic block distinction](https://developer.wordpress.org/block-editor/getting-started/fundamentals/static-dynamic-rendering/) explains why importing saved markup alone cannot reproduce every executable block.

### Admin UI trust

Prefer schema-defined widgets, settings panels and actions served by the host. A trusted module can ship a versioned JavaScript bundle with declared entrypoints and host API compatibility. JavaScript on the admin origin has the current user's browser privileges, including an administrator's. Trust is required for every same-origin bundle. Reserve same-origin bundles for operator-trusted packages, or place less-trusted panels on a separate origin with a narrow, validated message protocol and scoped server API. Server authorization applies regardless of whether the action comes from a panel, REST, CLI or a worker. CSP helps constrain browser behavior but does not provide module isolation inside a shared origin.

### Lifecycle and recovery

| Stage | Required behavior |
|---|---|
| Install | Verify integrity and provenance, unpack safely, and retain the immutable release. Activation enables handlers separately. A valid signature identifies the signer. |
| Validate | Resolve the complete dependency plan, capabilities, routes and schema compatibility and present actionable conflicts. |
| Migrate | Run ordered, journaled migrations under a host lock. Design resumable steps for database engines whose DDL implicitly commits. Record partial progress and keep dependent features unavailable. |
| Enable | Atomically publish a compatible registry after migrations pass and start workers against that registry. Drain older handlers where necessary. |
| Disable | Stop new handlers/jobs and drain active work and retain data and block payloads. Refuse or explicitly plan disabling enabled dependents. |
| Upgrade/rollback | Keep the last working release. Prefer expand/backfill/switch migrations. A code rollback requires a compatible resulting schema. Otherwise require forward repair or a coordinated backup restore. |
| Uninstall/purge | Offer export before removing registration. Retain data by default. Destructive data removal is a separate explicit operator decision with dependency checks. |

Handle panics at host boundaries for diagnostics and controlled failure. Native modules share the host process and can terminate it or exhaust its resources. Cancel and bound ordinary extension calls, expose health and migration state, and attribute failures to module/version. A failed startup or activation must retain the prior compatible registry rather than expose half the new one.

### Compiled module migrations

Register a trusted Go module with an embedded `module.json` and a `migrations` directory. A module that declares migrations needs the `module.storage` capability. The manifest's `migrations` list gives consecutive step IDs beginning with `001-`. Ship both `migrations/<id>/postgres.sql` and `migrations/<id>/mysql.sql` for each listed step. MySQL and MariaDB use the latter. The host expands `{{prefix}}` into a stable identifier allocated from the durable module ID. Package versions can change without changing the module's table names.

The current runner supports creating an owned table, adding a nullable column to an existing owned table and importing a consumer's existing host-managed projection rows. Each step uses one statement per family. The registry checks their logical shape before migration. Use a new numbered step for each schema change. The per-module journal pins the bytes of both family scripts. Changing an applied step or supplying an incompatible table at the expected name fails verification.

The operator's `migrate` command applies core schema changes, takes the module migration lock, checks installed package versions and migration histories, then applies the remaining steps. Each DDL step has a durable pending record. On retry, the runner compares the existing catalog to the expected table shape before deciding whether the step still needs to run. The compatibility copy and its completion record commit together. Package registration happens after all migrations succeed. Existing activations survive an upgrade, and a replacement release advances its activation generation.

The installation records the module ID, package version, manifest-and-migrations digest and direct dependencies together. Before applying module DDL, the operator's binary must include every enabled package and satisfy its enabled dependency chain. Disable a package before removing it from a custom build. To introduce a dependency that needs its first activation, disable the dependent package, migrate the new build, enable the dependency and then enable the dependent. `module enable` checks the installed dependency chain and the target's migrated schema. `module disable` retains package rows, projection values and delivery history. Actions and workers check the owner and installation generation at the point of use and again before committing results. If a release changes while pure handler code is computing, the host discards the result. The worker can return its live lease to the queue for a compatible worker. Normal lease expiry still applies when a worker process exits.

A consumer that omits `projection_storage` uses the host's `module_projections` table. Its activation and delivery checks still use the registering module's identity. To keep projections in the module's own table, set `"projection_storage": "owned"` on the consumer and ship a creation step for `{{prefix}}projections`. Registration checks the columns and primary key for both engine families. Resource Tools 1.1.0 uses this option and imports its existing rows from `module_projections`. A given key retains its algorithm version, publication generation and withdrawal marker. A retry preserves a value already present in the owned table. [Sample manifest](../internal/modules/resourcetools/module.json) · [Sample migrations](../internal/modules/resourcetools/migrations)

### Retiring a compiled module

Use the matching installed binary before removing the package. These commands cover **all sites**. They include the module’s declared tables and host projections for current and former consumers. Registration retains consumer ownership across upgrades. For older projections without recorded ownership, a unique installed module prefix identifies the owner. If several installed prefixes match, review the original manifests before proceeding. Shared content, jobs, delivery history, package identity, schema and migration journals remain in place.

1. Run `module inventory --module ID` to count rows by table. Disable the module with `module disable --module ID`, then take and verify a full installation backup.
2. Direct `module export --module ID` to a private file. The JSON Lines stream contains base64-encoded field values, including private data, and ends with row counts. Base64 provides no confidentiality. Check the exit status and final counts. The export supports inspection and selective processing. Recovery requires the full backup.
3. To permanently remove those rows, run `module purge --module ID --confirm ID` with the same exact ID twice. Installed dependents, including disabled ones, or unknown dependencies can block deletion. Check the inventory again before omitting the package.
4. An empty module still reserves its dependencies for reactivation. To release these claims after purging, run `module retire --module ID --confirm ID`. Retire dependents before their dependencies. Enabling a retired module checks its dependencies again and restores its claims. Purged data requires recovery from backup.

Workers return jobs to the queue when their compiled release no longer matches at dispatch. If activation changes during a run, the job is exhausted with `module_activation_changed` and excluded from bulk retries. Reconcile external effects before retrying it individually.

## Example resource tools module

Resource Tools 1.3.0 includes a reading-time action, its projection consumer, the editable `library.reading-time` field and the `library.resource-summary` block. The module is compiled into Pressprout. Its release embeds the manifest and migrations. The publishing desk supplies the editor. [Module source](../internal/modules/resourcetools) · [Release manifest](../internal/modules/resourcetools/module.json)

Each resource summary has a stable block ID and one target. The optional plain-text label overrides the target's current published title. For example, this envelope can appear between two paragraphs in a version 1 block document.

```json
{
  "id": "019ac000-0000-7000-8000-000000000040",
  "type": "library.resource-summary",
  "version": 1,
  "attrs": {
    "content_id": "019ac000-0000-7000-8000-000000000041",
    "label": "Read the field guide"
  }
}
```

Declare this renderer in `blocks` with `{"id":"library.resource-summary","version":1,"target_type":"resource"}`. A typed target requires the `content.read-published` capability. The host resolves each unique target against the source article's site, public host and locale. The callback receives the instance ID, version, locale, attributes and the eligible target's ID and title. Returning `BlockOutput{Text: label, Link: true}` asks the host to supply its current canonical URL. The prepared entry in `.Content.Blocks` exposes `.ID`, `.Type`, `.Text` and `.URL`. Use `html/template`'s ordinary text and URL contexts in a custom theme. Leaf attributes are limited to 16 KiB and output text to 4 KiB. [Renderer API](../pkg/extension/block.go)

An unavailable package, unmatched version, unrecognized envelope, rejected attributes or ineligible target omits that occurrence. The desk preserves its revision payload, order and ID. Private previews resolve eligible links on the public origin. The trace exposes a count of omitted blocks. For an article with registered dynamic blocks the local cache records that the revision needs a fresh eligibility check. Each serving instance observes changes to the module or target on its next request.

On `content.published`, consumer `library.resource-tools.project` selects `resource` articles, treats a visibility other than public as a withdrawal and computes a word count from the named revision. Its estimate uses 200 words per minute, rounded up to a minimum of one minute. The projection retains its algorithm version and publication generation. A Ukrainian article uses its own text. The action can also compute the estimate on demand for an authorized operator. [Compiled action and consumer](../internal/modules/resourcetools/register.go)

A consumer can declare one `theme_field` in its manifest, for example `{"id":"library.reading-time","property":"minutes","label":"Reading time (minutes)"}`. The public field ID belongs to the module's namespace. The host reads the named top-level integer from the consumer's JSON object. Supported values are 1 through 1,000,000. The property may be absent or invalid, in which case the field is omitted. Up to 64 fields may be registered for one content type. [Consumer declaration](../pkg/extension/consumer.go)

The publishing desk discovers editable fields for the article's type. Entering a value overrides the estimate on the saved revision. An unchanged input preserves the existing value, including when a package has been disabled. Clearing the input restores automatic calculation. A private preview shows the chosen revision's override immediately. An estimate appears only when the projection matches that revision and its current public generation. Older grants with an explicit override keep their value while the package is active. The operator can inspect or rebuild the automatic projection through the module CLI.

For an API client, `GET /api/v1/types/{id}/module-fields` returns an `items` array of field IDs and editor labels for the authorized site and type. Include `"module_overrides":{"library.reading-time":12}` in the usual draft body to set a value, or send `null` for that key to clear it. A draft update still uses its current `If-Match` version. Omitting a key leaves its saved value intact. [Editorial API](../internal/httpapi/openapi.json)

The built-in theme formats minutes in English and Ukrainian. A custom theme receives the integer and supplies its own localized label. In a custom article template, use the following call with a matching plural message in the theme's locale catalogs.

```gotemplate
{{with index .Content.ModuleFields "library.reading-time"}}
  <p>{{t $.Locale "library.reading-time" .}}</p>
{{end}}
```

For example, `locales/en.json` can contain `{"library.reading-time":{"one":"{0} minute to read","other":"{0} minutes to read"}}`. When a worker changes a projection, the same transaction advances the article's cache dependency. A normal cache hit checks the active packages and the dependency without fetching the projection or the body. The request diagnostics show **Module projection generation** after this counter advances. Disabling the module removes its field on the next request, including for previously issued previews.

The same consumer subscribes to unpublish transitions and records their generation without exposing a projection. If publication generation 12 selects revision 7 and unpublish generation 13 arrives first, delayed generation 12 cannot restore the public pointer. If generation 14 republishes revision 7, the worker may reuse its existing revision-7 projection. Restoring a historical snapshot into a new draft gives it a new revision number and requires a new projection when published. Every public read still checks current effective publication and read authorization, including before a cache hit, while asynchronous projections catch up.

If the referenced resource is unpublished or inaccessible, the summary renderer omits its protected details. Disabling the module preserves stored fields and block attributes and disables the consumer. After re-enabling the package, the operator can rebuild projections for current public revisions. The 1.3.0 release retains projection algorithm version 1 and can reuse matching results from 1.1.0 and 1.2.0. A future algorithm release needs a way to backfill its new projection version before switching readers. Purging projections is recoverable from content. Purging editor field values is a separate destructive operation.

## Executable modules after v1

Do not make downloadable native Go plugins the extension model. Go's [`plugin` documentation](https://pkg.go.dev/plugin) describes platform/build constraints and the inability to close loaded plugins. The custom-build approach is simpler and explicit about trust.

Evaluate WASM only after one real extension, such as a field validator, establishes the required host calls. A [wazero](https://wazero.io/docs/) prototype should use an explicit ABI, scoped storage, no ambient filesystem/network access, input/output and memory limits, cancellation/deadlines, fuel or equivalent execution budgeting where available, and quotas on every host call. Runtime limits alone do not authorize a host operation. Check actor, site and capability at every host call. See [wazero runtime controls](https://pkg.go.dev/github.com/tetratelabs/wazero#RuntimeConfig). Version ABI and persistent state separately and define termination/retry behavior before installation is advertised as safe.

An operator-managed RPC process or signed webhook can suit integrations that need an independent crash boundary or vendor SDK. It adds authentication, process permissions, deadlines, compatibility and delivery semantics to the operator's deployment. [HashiCorp go-plugin](https://github.com/hashicorp/go-plugin) is a relevant subprocess/RPC reference. None of these later choices changes the v1 requirement that extensions respect publication, revision, authorization and ownership contracts.

### Responsive approved images

Native image values provide `.Variants` and `.SrcSet`; featured images provide `.Content.FeaturedImageVariants` and `.Content.FeaturedImageSrcSet`. Use `images.responsive` in `requires` when a theme depends on these methods, and choose `sizes` for the theme layout. An SVG image has only its approved candidate, so its `srcset` names one width; never build an image URL by replacing `.jpg`. [Named JPEG presets and authority](responsive-images.md) · [SVG renditions](storage.md#svg-renditions).

### Approved public aggregate views

Extension API 1.2.0 can bind a native module block to one same-module owned aggregate and a pure, bounded public-data presenter. Native article routing, languages and visibility remain authoritative. Views expose exact approved revisions and money without private drafts or raw module JSON. [Public aggregate declarations, reader behavior and freshness](public-aggregate-views.md).
