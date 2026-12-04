# Reading Room · React headless reader

Reading Room has two ways to read the anonymous Pressprout API. The Node
server sends complete HTML pages. The browser reader runs as a JavaScript
app. Both are standalone clients. The [React theme](../../themes/reading-room-react)
runs inside Pressprout and has its own setup.

## Run the server-rendered reader

Use Node.js 24 or later and a running Pressprout site with
`--public-content-api` enabled. From this directory, build both readers and
start the Node server. Replace the example CMS origin with your site's public
origin, including the port if needed. Leave out paths and credentials.

```sh
npm ci
npm run build
PRESSPROUT_PUBLIC_ORIGIN=http://127.0.0.1:8080 npm start
```

Open [the reader](http://127.0.0.1:3000/). The server listens on
`127.0.0.1` only. Set `PRESSPROUT_READER_PORT` to change its port. The
build generates `server/render.mjs` alongside the browser bundle. Keep
the Node dependencies and `public/reader.css` available at runtime.

Node requests the anonymous [public API](../../../docs/public-content-api.md)
directly, so the CMS needs no browser CORS entry for this mode. The server
ignores `public/config.js` and forwards no cookies, authorization headers or
admin credentials. Each link opens a new HTML page. The reader works with
JavaScript disabled and does not hydrate the page.

### Try a list, article or collection

The following examples use illustrative site data. Substitute a configured
language, content type and published path from your CMS.

| Reader URL | Result |
| --- | --- |
| `/?locale=en` | The first 12 stories in English. The default language is `en`. |
| `/?locale=en&type=core%2Fpost&q=quieter` | A keyword search limited to one type. Omit `q` to browse that type. |
| `/?path=%2Fen%2Fattention` | The public article at `/en/attention`, its available translations and any collections. |
| `/?locale=en&software_release=v1.0.0&topic_id=get-started.first-article` | One topic with a retained legacy documentation binding. |

Use **More stories** to continue a list or search. The link carries the
opaque `after` cursor and the current selectors. Start a new list when
changing a selector. An article takes its language from the resolved
publication. Supply the escaped CMS path as the `path` query value and keep
list and search selectors off article links.

The legacy `software_release` selector requires an exact release. Omit
`topic_id` to list all matching topics. Ordinary content-package imports
do not create these bindings. Keyword search cannot be combined with a
release or topic. See [legacy documentation imports](../../../docs/release-documentation.md#legacy-documentation-import-compatibility).

For an article with `collections_url`, the first page shows the available
card lists. Each continuation link carries the article path and an encoded
`collection` URL with its name, filters and next cursor. Follow the link
as supplied. A continuation shows the selected collection. Reopen the
article to restart. The example has no archive filter controls. Cards
show titles and excerpts. Use the original site for filter choices,
featured media, custom fields and unsupported blocks.

### Revalidation and withdrawal

The server keeps no CMS response cache. Every HTML GET or HEAD, including
a conditional request, reads the current CMS resources again. If all data
responses allow revalidation with `no-cache`, the reader hashes the rendered
HTML for its own `ETag`. A matching `If-None-Match` can then return 304.
A private or `no-store` data response makes the HTML `no-store` without a
validator. A withdrawn article returns 404, even with an older tag. A stale
cursor can return 400. Start again from the list or article.

The reader caps each CMS JSON response and the resulting HTML at 16 MiB
and shares a 15-second deadline across upstream reads. Pages remain
`noindex`. Article pages link to the canonical CMS publication for complete
presentation and indexing.

The [native server scenario](test/native-server.mjs) uses synthetic
publications from a local CMS and Chromium with JavaScript disabled.

![Server-rendered English story list with a search form, twelve cards and a More stories link](screenshots/server-desktop.png)

![Server-rendered Arabic edition on a narrow screen with right-to-left navigation and a link to the original article](screenshots/server-arabic-mobile.png)

## Run the browser reader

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

### Browser behavior and limits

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

The browser mode requires JavaScript and a reachable, CORS-configured CMS.
Its static shell is marked `noindex`. API errors and withdrawals can replace
a previously visible page with the reader’s error state.

The opt-in native test `TestHeadlessReaderNative` runs against a dedicated
disposable database and a real CMS handler, separate frontend origin and
Chromium; it is normally skipped unless the private fixture configures it. It
covers real public data, anonymous CORS, language changes, responsive RTL, and
withdrawal.

### Browser example screens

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
