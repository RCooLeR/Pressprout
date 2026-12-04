# Reading Room · React headless reader

A small client-rendered example for an existing Pressprout site. It reads the
anonymous public API directly from the browser. This is a CMS-specific example,
not a general-purpose client kit or a theme package. It does not change or
replace the server-rendered `examples/themes/reading-room-react` theme.

## Run locally

1. From this directory run `npm ci` and `npm run build`. The build checks
   TypeScript and creates one production `public/reader.js` under 256 KiB with
   the React, React DOM and Scheduler license notices included. `npm test` runs
   focused client checks. Dependencies remain outside `public/`; no CDN is
   needed.
2. Enable `--public-content-api` on a local Pressprout server. Allow the exact
   frontend origin with `--public-content-api-origin http://127.0.0.1:3000` (or
   its equivalent environment configuration). Use the installation's normal
   database and site options; see
   [public content API](../../../docs/public-content-api.md).
3. Set `window.PRESSPROUT_PUBLIC_ORIGIN` in `public/config.js` to the exact CMS
   public origin, including its port and without a path or trailing slash. Serve
   this directory, for example
   `python -m http.server 3000 --bind 127.0.0.1 --directory public`, then open
   `http://127.0.0.1:3000/`.

The origin in `config.js` is public configuration. Requests use
`credentials: "omit"`, and no admin key, session token, proxy secret, or cookie
is needed. Configure HTTPS for non-loopback browser origins. This example treats
the configured CMS and its JSON as the content source; it does not proxy
requests or add authentication. URL handling restricts links and images to
HTTP(S), and the UI does not render raw HTML.

## Behavior and limits

The reader fetches configured locales, exact-locale site presentation and
`primary` navigation, then pages the public content list. Keyword search uses the public search endpoint, with an optional exact public type; query and type are retained in the URL and across story navigation. Switching languages retains the query and retains the type only when it is available in the selected locale. It resolves article
paths using the current public API and uses only native `translations` supplied
by the article when switching editions. It does not synthesize translation
paths. Content locales are all selectable; interface text is supplied for
English, Ukrainian and Arabic, with English fallback. Arabic and other
right-to-left locale families set document direction. Requests are aborted when
routes change and stale results are discarded. Loading, empty and error states
support keyboard and mobile use.

The client renders supported public text runs, headings, paragraphs, quotations,
lists and approved inline images using React elements. Unsupported block kinds,
module aggregates, public fields and posts-page collections require the
canonical site; the reader marks incomplete content and links to that site. The
navigation API itself deliberately omits term archives and manually entered
internal links. Original pages remain authoritative and may contain
presentations this reader does not reproduce.

This is a browser-rendered example: JavaScript and a reachable, CORS-configured
CMS are required. It does not offer server-side rendering or claim crawler, SEO,
theme, field, or full CMS presentation parity. The static shell is marked
`noindex`; use the CMS canonical page for search indexing and complete
presentation. API errors and withdrawals can replace a previously visible page
with the reader's error state.

The opt-in native test `TestHeadlessReaderNative` runs against a dedicated
disposable database and a real CMS handler, separate frontend origin and
Chromium; it is normally skipped unless the private fixture configures it. It
covers real public data, anonymous CORS, language changes, responsive RTL, and
withdrawal.

## Example screens

These full-page Chromium captures show the built reader connected to the
[local CMS fixture](../../../internal/app/headless_reader_integration_test.go).
It publishes synthetic stories and translations. The [browser
scenario](test/native-browser.mjs) clears a search, opens a story and switches
to its Arabic edition.

**Desktop list at 1360 pixels wide.** The story type limits keyword searches.
Use **More stories** below the grid to follow the next cursor.

![Reading Room with search, a story type selector, a three-column story grid and More stories](screenshots/desktop.png)

**Mobile article at 390 pixels wide.** The language switch changes the
direction, controls and title. This fixture deliberately reuses the English
body in every edition.

![Right-to-left Arabic article with a language switcher, an English sample list and a link to the original site](screenshots/arabic-mobile.png)
