# Reading Room · React theme

An editorial theme for long-form articles and curated collections. Go templates
render the published article, native language choices, menus, custom fields,
archives and search. React adds a small reading-tools panel: text size, appearance
and an article outline. Reading and navigation work without JavaScript.

## Structure

```text
src/ReadingTools.tsx    controlled, accessible React component
src/main.tsx            versioned mount contract and bounded public heading list
build.mjs               one bundled asset with dependency licenses and size limit
theme/theme.json        identity, capabilities, entrypoints, tokens and assets
theme/templates/       article, archive, search and missing-page entrypoints
theme/partials/        shared document head, recursive navigation and footer
theme/locales/         EN, UK and Arabic interface messages
theme/assets/          stylesheet and generated reading-tools.js
test/browser.mjs       browser checks against actual CMS-rendered fixtures
```

Only `theme/` is the installable package. Build tools and dependencies stay outside
it. The generated JS is committed with its source; its full dependency licenses
are included in the asset. The build fails above 256 KiB, before compression.
No CDN, remote font, tracking call, persistent browser preference or public API
configuration is needed. A site's own content and integrations retain their own
behavior.

## Build and preview

From this directory, using the repository's Node toolchain:

```sh
npm ci
npm run build
```

Then, from the core repository, using an already configured **local** CMS:

```sh
pressprout theme inspect --source examples/themes/reading-room-react/theme --themes-dir ./installed-themes
pressprout serve --theme-source examples/themes/reading-room-react/theme --themes-dir ./installed-themes --watch-theme
```

Pass the installation's usual database/site options. Rebuild after changing
TypeScript, then refresh the browser. CSS and template edits need only a refresh;
the server keeps the last valid candidate if an edit fails validation. The preview
does not change the site's installed theme selection.

For an ordinary deployment, install `theme/` with `theme install`, obtain the
site's current generation from `theme status`, then activate
`pressprout.reading-room-react` version `1.0.0` with `theme activate`. Give changed
release bytes a new version before installing. Keep the previous exact package
for `theme rollback`; activation and rollback do not change content or the binary.
See [theme compatibility](../../../docs/theme-compatibility.md) and
[prepared preview](../../../docs/prepared-theme-preview.md).

## Public presentation contracts

The language chooser consumes `.Content.Translations` on every server render.
Missing URLs become text, current choices use `aria-current`, and links use their
actual target language. Never construct a parallel map in React. Arabic uses
native `rtl`, CSS logical properties and localized controls; CJK text uses system
fonts. EN, UK and Arabic interface catalogs are provided; other supported content
languages use the theme's English interface fallback until a catalog is added.

An optional public scalar field named `dek` supplies the article introduction.
Create it in the article type only if needed and select its intended public
visibility. `renderField` follows the CMS's prepared public projection; no raw
field or revision JSON is serialized. Core `renderBlocks` preserves rich text,
images and supported native presentation. Search uses the core GET form,
including opt-in multilingual and relevance controls when the host supplies them.
Discussion links open the host's discussion view; this package does not replace
that view or the admin.

The `data-reading-tools="1"` element is a deliberately empty React mount with
escaped, bounded localized labels. It is not a serialized revision. The island
reads at most 80 public article headings and uses their IDs as local links. It
does not hydrate or replace the server-rendered article. This follows React's
[incremental mounting contract](https://react.dev/reference/react-dom/client/createRoot).
No arbitrary HTML is interpreted by the component. One asset bundles one React
runtime; add other islands to this entry rather than injecting a second runtime.

## Verification

The core test installs and compiles this package, renders EN/UK/AR/CJK fixtures,
checks escaped content and native language links changing without a rebuild, and
serves every declared fingerprinted asset. Run from the core repository:

```sh
go test ./internal/themes -run TestReadingRoomReactExample -count=1
```

For browser checks, set `PRESSPROUT_READING_ROOM_FIXTURES` to an absolute temporary
directory for that Go test; it exports rendered pages and assets there. Keep the
same variable set when running `npm run test:browser` here. The tests use an
installed Chrome in headless mode and a loopback fixture server. They cover
no-JavaScript reading, keyboard access, language links, text-size/dark controls,
mobile RTL, CJK, long labels and search/archive/404 states. No live site, mail or
database is contacted by these presentation checks.

The synthetic fixtures exercise template inputs, not a live Desk publication
workflow. Before a site's release, publish linked EN/UK drafts, confirm the
chooser updates without a rebuild, check its real field schema/media/navigation,
and repeat keyboard and Arabic mobile checks with that site's content.
