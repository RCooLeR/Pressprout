# Field Notes · Vue headless reader

A standalone browser-rendered Vue example for an existing Pressprout site. It consumes the anonymous public API, independently of the server-rendered Field Atlas theme.

## Code structure

`src/main.ts` mounts the app. `App.ts` composes the page and search form;
`useReader.ts` owns requests, cancellation and reader state. `views.ts` presents
the list and article, `blocks.ts` renders safe structured content, and
`navigation.ts` renders the public menu. The API, URL state and interface
messages live in `api.ts`, `routing.ts` and `locale.ts` respectively.

Everything needed to install and build this example lives in this directory.
The small private API contract is intentionally local to the example. It is
not a published shared client library.

## Run locally

1. Run `npm ci`, `npm run build`, and `npm test` in this directory. The build type-checks the app and produces a self-contained `public/reader.js`, including Vue license notices. Node.js and npm are required; no CDN is used.
2. Enable `--public-content-api` on Pressprout and allow the exact frontend origin, for example `--public-content-api-origin http://127.0.0.1:3000`. See [public content API](../../../docs/public-content-api.md) for server configuration.
3. Set `window.PRESSPROUT_PUBLIC_ORIGIN` in `public/config.js` to the exact public CMS origin, including port and without a path. Serve `public`, for example `python -m http.server 3000 --bind 127.0.0.1 --directory public`, and visit `http://127.0.0.1:3000/`.

The origin is public configuration. Requests omit credentials; no admin key or cookie is needed. Use HTTPS for non-loopback browser origins. Links and images accept only HTTP(S); no raw HTML is rendered.

## Behavior and limits

The reader loads configured locales, site information and primary navigation, then pages public content. Search supports an exact public type and cursor continuation. The URL retains search and story state for browser history. Language switches follow native translation URLs supplied by the API; when a translation is absent the reader returns to that language's list. Search text survives language changes, while the type survives only if available in the destination locale. English, Ukrainian and Arabic interface labels are supplied, with English fallback; content is not automatically translated. RTL locales set document direction. Obsolete requests are aborted and stale responses discarded.

Supported public blocks are rendered as Vue nodes: text runs, headings, paragraphs, quotations, lists and inline images. Unsupported blocks, public fields, featured images and posts-page collections are identified as incomplete and link to the canonical site. Navigation omits items not exposed by the public API. The original site remains authoritative for complete presentation.

This example requires JavaScript and a reachable CORS-configured CMS; it does not provide server rendering or full presentation parity. The shell is marked `noindex`. `node test/browser-search.mjs` runs the synthetic Chromium flow when Playwright's Chromium is installed (or set `READER_CHROME` to an executable); it does not contact a production site.

## Example screens

These captures use this example's real built UI and the synthetic responses in
`test/browser-search.mjs`. The invented Reader site contains one sample story.
They demonstrate presentation, not a live CMS deployment. Capture with
`READER_SCREENSHOTS` set to an existing output directory; the browser fixture
produces both images while checking navigation and search.

![Desktop reader with search, content type selection and a story card](screenshots/desktop.png)

![Arabic mobile reader showing RTL search and cursor continuation](screenshots/arabic-mobile.png)
