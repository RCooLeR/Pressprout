# Signal Desk — HTMX theme example

Signal Desk is an editorial dispatch desk: bold ink headings, paper backgrounds, coral signals and a compact ruled index. Native articles, public media, nested navigation, language choices, search and pagination work without JavaScript. An optional HTMX enhancement previews search results or the next collection page in place.

## Build and prepared package

The package identity is `pressprout.signal-desk-htmx@1.1.0`. Install only `theme/`; npm tooling, TypeScript, CSS source and browser tests stay outside it. The manifest requires theme API `^1.0.0`, `content.translations`, `design.tokens`, `navigation.locations`, `navigation.render` and `images.responsive`.

From this example directory:

```sh
npm ci
npm run build
```

Exact locked dependencies are htmx.org 2.0.11, TypeScript 7.0.2, esbuild 0.28.2 and Playwright 1.65.1. Node 26 is used for verification. The build type-checks the source and bundles one production IIFE, retaining HTMX's 0BSD notice. No runtime compiler, source map, CDN, external font, tracking script or node_modules enters the prepared package. Budgets are 96 KiB JavaScript and 24 KiB CSS; the build enforces both. Host-generated theme-token CSS is separate.

Edit `src/main.ts` or `src/signal.css` and rebuild. Templates and EN/UK/AR catalogs are authored in `theme/`; `theme/assets/preview.js` and `theme/assets/signal.css` are generated. Immutable installation requires a new package version when its bytes change.

## Native views and public DOM contract

Articles use native blocks, approved featured-image presentation, breadcrumbs and discussion links. `.Content.Translations` supplies current canonical destinations, target locale, current state and unavailable-edition notes. Navigation uses `renderNavigation`, including nested groups. Collections use only the committed Title, URL, Excerpt and PublishedAt fields. Search preserves the native GET form, host-available all-language/relevance controls, actual result language labels, keyword fallback information and native pagination.

The enhancement reads only the theme's native public DOM. A `data-signal-preview` main element identifies search or archive mode. The single `#signal-results` section declares its kind and locale; `#results-heading` is its accessible heading. Only native `data-signal-next` links within that section and the `data-signal-search` GET form initiate previews. Localized status labels come from escaped attributes on `#preview-controls`. No revision JSON, private field, raw body envelope, new CMS route or public-content API opt-in is required.

EN, UK and AR interface catalogs are supplied; other supported reader locales use the English interface fallback. CJK content uses system fonts. Native `rtl`, bidirectional language labels and CSS logical properties govern Arabic layout. Editorial text and navigation labels remain the host's public content.

## Progressive preview behavior

With JavaScript disabled, the controls stay hidden and forms/links perform normal document navigation. With JavaScript enabled, a search submission or unmodified primary click on a next-page link makes a real [HTMX AJAX request](https://htmx.org/api/#ajax) for the existing server-rendered HTML. Only its validated result section is swapped through [HTMX's swap API](https://htmx.org/api/#swap). Article links, language choices, navigation links, modified clicks and keyword/fallback links keep their native destinations.

Previews deliberately leave the document URL, title, canonical link, page heading, language and direction unchanged. The visible “Open this results page” link navigates to the attempted result address as a complete document, including after an error. Use it before sharing or bookmarking a preview. There is no HTMX URL history, boosted navigation or HTML history cache. Native Back/Forward returns to documents; a restored browser back-forward-cache document is refreshed. HTMX itself retains only its current public document path in session storage; this theme creates no cookies or preference storage.

Search keeps focus where the reader submitted it and announces completion politely. Pagination moves focus to the new results heading because the clicked link is replaced. The cancel button aborts the request and returns focus to the search input or results heading. Editing the form cancels an in-flight request. New requests abort earlier ones; an epoch guard also prevents an earlier completion from replacing newer results.

A network error, timeout, non-200 status, unexpected redirect, response-side HX header, wrong content type, missing/duplicate section, mismatched locale/kind or unexpected result markup keeps the previous results. The live message offers retry or the native full-page link. Request timeout is 15 seconds; accepted HTML is bounded to two million UTF-16 code units. The result contract permits only the theme's list/text/link/time elements and named attributes, rejecting scripts, images, forms, inline handlers and response-side HTMX directives inside that section.

Initial preview targets must use the same origin and exact native collection/search pathname, with only unique `q`, `scope`, `mode`, `limit` and `after` parameters. URL and value lengths are bounded. Known admin, API, editorial, diagnostic and private-preview paths are excluded. Other targets retain native navigation. XHR may follow a server redirect, but a changed final response URL is rejected before swapping; the page CSP restricts connections to the current origin. This is a public reading example, not a private-content preview client or arbitrary URL relay.

[HTMX configuration](https://htmx.org/docs/#config) disables evaluation, response script execution, automatic attribute processing, inherited behavior and history caching. A custom response handler bypasses HTMX's response-header navigation actions, and the theme independently rejects HX response headers. The template places the fixed configuration before native head metadata, and the bundle reinforces it. No editable DOM is compiled as a template.

## Inspect, install or preview

From this example directory, with an operator-selected repository:

```sh
pressprout theme capabilities
pressprout theme inspect --source ./theme --themes-dir /path/to/installed-themes
pressprout theme install --source ./theme --themes-dir /path/to/installed-themes
pressprout theme status --site-id SITE_UUID
pressprout theme activate --site-id SITE_UUID --id pressprout.signal-desk-htmx --version 1.1.0 --expected-generation CURRENT_GENERATION --themes-dir /path/to/installed-themes
```

Status and activation use the site's ordinary database configuration. Obtain the current generation from status; the target version comes from the installed package. Installation alone does not select the theme, and stale activation generations are rejected.

For prepared-package development, serve the existing installation with `--theme-source /absolute/path/to/signal-desk-htmx/theme --watch-theme` and its ordinary database/site/origin/themes-directory configuration. Rebuild source and refresh the browser. Rejected packages keep the previous valid renderer/assets; development does not overwrite installed bytes. Managed switching and private draft previews are disabled in that development process. Production uses immutable installation and activation.

## Verify

From the core repository:

```sh
go test ./internal/themes -run '^TestSignalDeskHTMXExample$' -count=1
```

The test installs the actual prepared package, loads its immutable renderer, renders EN/UK/AR/JA articles/search/archives and 404, changes native language destinations, checks escaping and serves all fingerprinted assets. Set `PRESSPROUT_SIGNAL_DESK_FIXTURES` to an absolute temporary directory to export those rendered pages and assets.

With that variable set, run `npm run test:browser` here. Installed Chrome runs headless against a loopback server using those native fixtures. Optional `PRESSPROUT_SIGNAL_DESK_SCREENSHOT` names an absolute PNG destination for desktop and Arabic mobile captures. Checks cover no-JavaScript forms/pagination/reading, keyboard skip navigation, featured media, actual HTMX GET/swap, preserved search options and focus, pagination focus, unchanged document metadata, native open/Back, cancellation, late responses, HTTP/network/redirect/HX-header failures, wrong locale/kind, malformed/script/directive fragments, exact-path boundaries, Arabic mobile RTL, Ukrainian/CJK fallback, dark mode and 404.

These synthetic native-renderer fixtures verify the example's presentation and request contract; they do not test a live site's publication permissions or search relevance. Before releasing a site's theme, repeat native GET, no-JavaScript, keyboard, failed-request and Arabic mobile checks with its actual public origin and content. The three interface catalogs do not constitute native-speaker approval for every supported content language.
