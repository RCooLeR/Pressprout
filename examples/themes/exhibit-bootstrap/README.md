# Exhibit · Bootstrap and jQuery theme

A visual journal for portfolios, field notes and image-led stories. Large type,
warm paper, a restrained accent and a numbered collection grid give the theme its
own identity. Go templates render the complete article, menus, language choices,
public fields, collections and search. Bootstrap supplies layout and an optional
image dialog; jQuery progressively adds its buttons to native image figures.

## Package structure

```text
src/gallery.js          bounded enhancement and image-viewer lifecycle
src/exhibit.css         theme styles over Bootstrap's layout primitives
build.mjs               locked dependency build, notices and asset budgets
theme/theme.json        identity, capabilities, entries, assets and accent token
theme/templates/       article, collection, search and missing-page entries
theme/partials/        shared head, navigation, footer and image dialog
theme/locales/         English, Ukrainian and Arabic interface catalogs
theme/assets/          generated JS, Bootstrap LTR/RTL CSS and theme CSS
test/browser.mjs       checks using actual installed-theme render output
```

Only `theme/` is installable. Source, npm dependencies and browser checks remain
outside it. The checked-in generated assets are reproducible from the exact npm
lockfile. The single JS asset includes one jQuery runtime and Bootstrap's Modal
component, with their full MIT licenses. No global jQuery, CDN or remote font is
needed. The build rejects external JS imports, a JS asset above 128 KiB, either
Bootstrap stylesheet above 300 KiB or custom CSS above 24 KiB, before compression.
Only the appropriate LTR or RTL Bootstrap stylesheet is requested by each page.

## Build, preview and install

From this directory with the core repository's supported Node toolchain:

```sh
npm ci
npm run build
```

Rebuild after editing `src/`. Templates and catalogs are authored directly in
`theme/`. From the core repository, inspect or preview against an already
configured local installation:

```sh
pressprout theme inspect --source examples/themes/exhibit-bootstrap/theme --themes-dir ./installed-themes
pressprout serve --theme-source examples/themes/exhibit-bootstrap/theme --themes-dir ./installed-themes --watch-theme
```

Supply the installation's usual database, site and origin options. Refresh after
an edit or rebuild. A rejected candidate leaves the last valid preview intact.
Prepared-source development mode does not change the installed selection and
disables managed theme switching and private draft previews.

For production, install the prepared directory with `theme install`. Read the
site's current generation using `theme status`, then activate package
`pressprout.exhibit-bootstrap`, version `1.0.0`, with that expected generation.
Changed release bytes require a new version. Keep the previous exact package for
`theme rollback`. See [compatibility](../../../docs/theme-compatibility.md) and
[prepared preview](../../../docs/prepared-theme-preview.md) for complete commands.

## Native presentation and image access

The article chooser reads `.Content.Translations` on every render. It uses each
actual target language and URL, marks the current edition and leaves unavailable
editions as text. There is no frontend URL map. Nested navigation uses the native
`renderNavigation` helper. `renderBlocks` preserves the host's prepared native
body. An optional public scalar `dek` field supplies an article introduction via
`renderField`; create that field only when the site's article schema needs it.

The search page submits the core GET form, including optional multilingual and
relevance controls, and displays the host's fallback and partial-result messages.
It does not substitute a browser search implementation. Discussion links retain
the host's discussion view. Other core views retain their normal rendering.

English, Ukrainian and Arabic interface catalogs are included; other supported
content languages use English interface fallback. Arabic selects Bootstrap's RTL
build on the server and uses logical spacing. CJK body text uses system sans-serif
fonts. OS dark appearance is respected without persistent client preferences.

The versioned `data-exhibit-gallery="1"` element carries bounded, escaped labels.
jQuery adds a button to at most 80 native `.exhibit-body figure` elements that
contain an image with alt text or a caption. Decorative images without either
receive no extra focus target. The native article and images work without JS.

Opening the dialog reuses the image's exact current HTTP(S) delivery URL, including
any authorization parameters. It never derives a private original, increases
resolution, removes a grant or fetches an arbitrary transformation. Displaying the
same rendition in a dialog does not add pixels; the media service remains
responsible for eligibility and image quality. A denied or expired URL produces a
localized failure message. Alt text and captions remain text, never HTML.

Bootstrap provides focus containment, dialog semantics, Escape and backdrop
behavior. Closing returns focus to the triggering button and clears the dialog's
image and caption. This theme uses the
[documented modal API](https://getbootstrap.com/docs/5.3/components/modal/) with
native lifecycle listeners, while jQuery owns the button handlers. Review the
[Bootstrap accessibility guidance](https://getbootstrap.com/docs/5.3/getting-started/accessibility/)
when changing colors or components. This example uses
[supported jQuery](https://jquery.com/support/); it does not assume that legacy
jQuery plugins remain compatible with its pinned major version.

The enhancement stores no preferences, cookies or analytics and makes no API
calls. Site-owned content and enabled integrations retain their own behavior.
It is a trusted theme script, not a sandbox for user-authored JavaScript.

## Verification

From the core repository:

```sh
go test ./internal/themes -run '^TestExhibitBootstrapExample$' -count=1
```

This installs the real prepared package, validates native image blocks, renders
EN/UK/AR/JA pages and collection/search/404 fixtures, checks undeliverable images
stay absent and native language destinations change without a theme rebuild, and
serves all declared assets through the CMS's actual asset handler.

Set `PRESSPROUT_EXHIBIT_FIXTURES` to an absolute temporary directory when running
that test to export HTML/assets. Keep it set when running `npm run test:browser`
from this directory. The browser checks use an installed Chrome and a loopback
fixture server. They exercise no-JS reading, native image grants, decorative
images, hostile captions, failure messages, keyboard/focus restoration, mobile
Arabic, dark appearance, CJK, long labels and discovery pages. Optional
`PRESSPROUT_EXHIBIT_SCREENSHOT` specifies an absolute PNG path for desktop and
Arabic captures. Synthetic SVG artwork exists only in the browser fixture server.

These tests do not publish live drafts or exercise real storage permissions.
Before deploying a site, publish linked EN/UK editions and verify their chooser
updates without a rebuild, exercise actual media withdrawal and the site's
private-preview policy, and repeat keyboard/Arabic mobile checks with its content.
