# Field Atlas — Vue theme example

Field Atlas is an independently built discovery theme for Pressprout. A field-index layout pairs evergreen ink, pale paper and chartreuse wayfinding with numbered collection cards. Native articles, navigation, language editions, search and pagination work without JavaScript. Vue adds a small toolbar for exploring the entries already on a collection page.

## Package and build

The prepared installable package is `theme/`. It includes entry templates, shared partials, EN/UK/AR message catalogs and declared built assets. Authoring source and npm tooling stay outside that directory. The package identity is `pressprout.field-atlas-vue@1.1.0`; edits intended for installation need a new release version. It requires theme API `^1.0.0` plus the additive contracts declared in `theme/theme.json`, including `navigation.render` and `images.responsive`.

The checked-in prepared assets are ready for inspection and installation. To rebuild from this example directory:

```sh
npm ci
npm run build
```

Dependencies are exact versions recorded in npm's lockfile. The build type-checks strict TypeScript, bundles the production Vue runtime once as an IIFE and compiles CSS. No runtime compiler, CDN, external font, source map or node_modules enters the prepared package. The JS asset includes the MIT license notices for Vue and its bundled runtime packages. The build enforces one self-contained JS file under 128 KiB and one CSS file under 24 KiB; current sizes are 68,072 and 9,456 bytes respectively. The generated token stylesheet is supplied by Pressprout.

Edit `src/collection-tools.ts`, `src/main.ts` and `src/atlas.css`, then rebuild. Do not edit generated assets directly. Locale messages and Go templates are authored in `theme/`. Only this directory is passed to `theme inspect` or `theme install`.

## Try it with an existing installation

From this example directory, use an operator-selected installed-theme repository:

```sh
pressprout theme capabilities
pressprout theme inspect --source ./theme --themes-dir /path/to/installed-themes
pressprout theme install --source ./theme --themes-dir /path/to/installed-themes
pressprout theme status --site-id SITE_UUID
pressprout theme activate --site-id SITE_UUID --id pressprout.field-atlas-vue --version 1.1.0 --expected-generation CURRENT_GENERATION --themes-dir /path/to/installed-themes
```

The final two commands use the site's normal database configuration. Take only `CURRENT_GENERATION` from status; the target version comes from the installed package. Installation alone does not activate the theme. Activation rejects a stale generation.

For an in-memory preview with the prepared-package development workflow:

```sh
pressprout serve --theme-source /absolute/path/to/field-atlas-vue/theme --themes-dir /path/to/installed-themes --watch-theme
```

Supply the installation's ordinary database, site and origin configuration too. Rebuild assets after changing TypeScript/CSS and refresh the browser. The host checks prepared source on requests, retains the previous valid renderer/assets on rejection and never overwrites an installed release. This development mode disables managed theme switching and private draft previews. Use reviewed immutable installation and activation for production.

## Native content and the optional Vue island

The article template uses `renderBlocks` and `.Content.Translations`, including each choice's URL, target locale, current marker and unavailable-edition note. It keeps no language URL map. The main navigation uses `renderNavigation`; the host's nested groups and active links stay native. Search is the core GET form, preserving optional multilingual/relevance controls, actual result locales, fallback messages and keyword links when the host supplies them. No public content API opt-in is needed.

EN, UK and AR interface catalogs are included. Other supported reader languages use English interface fallback; CJK article text uses system sans-serif fonts. The document's native `rtl` result and CSS logical properties govern Arabic layout. Editorial site labels, descriptions, navigation names, search labels, dates and language labels come from the host, rather than a frontend translation table.

On collection pages, Vue mounts into the empty `data-atlas-controls` element only. A documented local DOM contract supplies already escaped public presentation:

- `data-atlas-list` contains up to 200 direct `data-atlas-entry` list items.
- Each item's `h2 a` supplies its public title and same-origin HTTP(S) destination; `data-atlas-excerpt` supplies optional plain excerpt text and `time[datetime]` supplies the publication date.
- Escaped `data-*` attributes on the empty mount provide localized control labels. The count message uses the theme's native positional-placeholder translation contract.

Only committed `ArchiveItem` fields Title, URL, Excerpt and PublishedAt are used. No revision, body, field-value JSON, taxonomy guess or unpublished selector is serialized. Oversized lists, unexpected direct children, invalid destinations, missing labels and empty collections stay native without a partial toolbar. Modern evergreen browsers supporting `URL.canParse` are the enhancement target; native content remains available if the script cannot run.

Filtering compares title and excerpt text after Unicode NFKC normalization and locale-aware case conversion. It applies only to the current rendered page. Title ordering uses `Intl.Collator` for the content locale; date ordering puts undated entries last. Ties keep the original server order. Reset restores the original node order, filter and sort. No focus is moved automatically; a polite live status announces the visible count.

Vue does not render, hydrate or replace the article cards. It moves the original native list nodes and sets their `hidden` state. It does not compile editable DOM, interpret HTML, fetch another page, access an API, store preferences or claim to search the whole collection. Pagination remains outside the island, visible and unchanged even with zero matches. The native search link is the route to broader discovery. Opening a new page starts with that page's original order.

This follows Vue's [incremental integration guidance](https://vuejs.org/guide/extras/ways-of-using-vue), [application mounting contract](https://vuejs.org/api/application.html) and [accessibility guidance](https://vuejs.org/guide/best-practices/accessibility.html). There is no router or second Vue runtime.

## Verify the installed package

From the core repository:

```sh
go test ./internal/themes -run '^TestFieldAtlasVueExample$' -count=1
```

The test installs the actual package, loads its immutable release, renders EN/UK/AR/JA article and collection fixtures, checks current language URLs changing without a frontend rebuild, exercises native search and 404 presentation, and serves every fingerprinted declared asset through the real asset handler.

Set `PRESSPROUT_FIELD_ATLAS_FIXTURES` to an absolute temporary directory when running that Go test to export its rendered HTML and assets. With the same variable set, run `npm run test:browser` in this example directory. It uses an installed Chrome in headless mode and a loopback fixture server. Optional `PRESSPROUT_FIELD_ATLAS_SCREENSHOT` is an absolute PNG output path for desktop and Arabic mobile captures.

Browser tests cover no-JavaScript reading and discovery, keyboard skip links, locale-aware filtering, stable ties/missing dates, node identity and reset, focus retention, zero-match pagination, Arabic mobile RTL, Ukrainian and CJK text, English catalog fallback, long labels, native search options/fallbacks, empty collections and explicit unsafe/oversized DOM stress cases. They check that content stays escaped and no off-origin requests, cookies or localStorage are introduced. These presentation checks use no database or live site.

Synthetic fixture checks are not a site's publication acceptance test. Before release, publish linked EN/UK/AR editions with the actual navigation/media/content, confirm language destinations update without rebuilding, then repeat no-JavaScript, keyboard, narrow-screen and Arabic checks against that installation. This example supplies three interface catalogs, not native-speaker approval for every supported content language.
