# Build a public reader with categories, search and article views

This example connects a frontend to Pressprout's anonymous public API. It works
with ordinary content types and public taxonomy assignments. It needs no admin
key, Desk session or MCP connection.

Turn on the `headless-api` built-in module on the CMS (`pressprout module enable --module headless-api`). For a browser served from another
origin, also configure `--public-content-api-origin https://frontend.example`.
Use the deployment's public origin for `publicOrigin` below. The [public API
reference](../../public-content-api.md) describes its visibility, CORS and
pagination rules. Run the browser snippets below together in a modern browser.
For a complete application, choose a reader.

- [Reading Room on Node.js](../../../examples/frontends/reading-room-react/README.md#run-the-server-rendered-reader)
  renders HTML without browser JavaScript. See its
  [desktop list](../../../examples/frontends/reading-room-react/screenshots/server-desktop.png)
  and [Arabic mobile article](../../../examples/frontends/reading-room-react/screenshots/server-arabic-mobile.png).
- [Reading Room in the browser](../../../examples/frontends/reading-room-react/README.md#run-the-browser-reader)
  shows a [desktop list and mobile article](../../../examples/frontends/reading-room-react/README.md#browser-example-screens).
  Follow [App.tsx](../../../examples/frontends/reading-room-react/src/App.tsx)
  for route changes and cancellation.
- [Field Notes in Vue](../../../examples/frontends/field-notes-vue/README.md)
  shows [desktop and right-to-left mobile search](../../../examples/frontends/field-notes-vue/README.md#example-screens).
  Follow [useReader.ts](../../../examples/frontends/field-notes-vue/src/useReader.ts)
  for paging and language changes.

## Serve HTML without browser JavaScript

Start with a running CMS and an enabled public API. Use Node.js 24 or later.
From the repository root, replace the example origin with the public CMS
origin and run the following commands.

```sh
cd examples/frontends/reading-room-react
npm ci
npm run build
PRESSPROUT_PUBLIC_ORIGIN=http://127.0.0.1:8080 npm start
```

Open [the local reader](http://127.0.0.1:3000/?locale=en) with a language
configured on the CMS. Node makes anonymous requests directly, so it needs
no browser CORS entry or Desk credentials. It serves each page as HTML
without client hydration. Use the article's original link for the full
canonical presentation. The reader marks its own pages `noindex`.

The [page loader](../../../examples/frontends/reading-room-react/src/Server.tsx)
reads the first collection pages and keeps the supplied filters when
following a continuation. Use the native site for archive filter controls
and unsupported fields. The [HTTP server](../../../examples/frontends/reading-room-react/server/main.mjs)
keeps no CMS response cache. Even a conditional HTML request rereads the
CMS before it can return 304. Private or `no-store` data suppresses the
HTML validator. A withdrawn article returns 404 with no old body.

## Make anonymous, bounded requests

The helper accepts only the four list endpoints used by this walkthrough. It
uses URL query encoding, omits cookies and treats a failed request as an error.
In particular, a temporary 503 must not clear the screen as though the category
had no articles.

```javascript
const publicOrigin = new URL("https://cms.example");
const apiPath = "/_pressprout/api/v1/";

class PublicAPIError extends Error {
  constructor(status) {
    super(`Public content request failed (${status})`);
    this.status = status;
  }
}

async function readPage(endpoint, query) {
  if (!["terms", "types", "content", "search"].includes(endpoint)) {
    throw new Error("Unsupported list endpoint");
  }
  const url = new URL(apiPath + endpoint, publicOrigin);
  url.search = query.toString();
  const response = await fetch(url, {
    credentials: "omit",
    redirect: "error",
    cache: "no-store",
    signal: AbortSignal.timeout(15_000),
  });
  if (!response.ok) throw new PublicAPIError(response.status);
  const page = await response.json();
  if (!Array.isArray(page.items) ||
      (page.next_cursor !== undefined && typeof page.next_cursor !== "string")) {
    throw new Error("Unexpected public page response");
  }
  return page;
}
```

There is no automatic retry or background crawl. This small reader deliberately
uses fresh list requests. Term discovery and term-filtered content already have
`no-store` server responses without ETags. Other readers can use the documented
conditional-read contract on endpoints that issue validators.

## Discover terms and types

Choose an exact configured locale. Categories and tags use separate requests.
The returned count covers direct assignments on current public revisions for
that host and locale, including public `noindex` articles. It excludes private,
password-protected, withdrawn and draft-only publications.

```javascript
function listTerms(locale, kind = "category", after = "") {
  const query = new URLSearchParams({locale, kind, limit: "20"});
  if (after) query.set("after", after);
  return readPage("terms", query);
}

function listTypes(locale, after = "") {
  const query = new URLSearchParams({locale, limit: "20"});
  if (after) query.set("after", after);
  return readPage("types", query);
}
```

Use a term's `id` to filter articles. Its `canonical_url` opens the native HTML
archive. Use a type's returned `selector` unchanged as the `type` query value;
do not reconstruct it from a label, lowercase it or decode it first.
`URLSearchParams` supplies the outer query-encoding layer.

Keep the term and type cursors separate. A term cursor also belongs to its
category/tag kind. Never use a term-list cursor to continue an article list.

## Read one page for a selected term

The term filter matches direct assignments on the selected public revision. A
new unpublished draft can change its terms without changing this page. The
filter does not include child categories automatically.

```javascript
function listTermArticles({
  locale, termID, typeSelector = "", filters = {}, sort = "", after = "",
}) {
  if (!termID) throw new Error("Select a term from discovery first");
  const entries = Object.entries(filters);
  if ((entries.length || sort) && !typeSelector) {
    throw new Error("Field filtering and sorting require an exact type");
  }
  const query = new URLSearchParams({locale, term_id: termID, limit: "20"});
  if (typeSelector) query.set("type", typeSelector);
  for (const [key, value] of entries) query.set(`filter.${key}`, String(value));
  if (sort) query.set("sort", sort);
  if (after) query.set("after", after);
  return readPage("content", query);
}
```

Pass an ID returned by term discovery, using its canonical lowercase UUID
spelling. For an ordinary documentation type, the same call can combine
`filters: {software_release: "v0.1.0"}` and `sort: "display_order"`, provided
those exact fields are public and filterable in that type. Integer sorting and
up to four equality filters combine with the term using AND before pagination.
These custom fields do not require legacy documentation-import bindings.

Retain the selected locale, term, type, filters and sort alongside the returned
`next_cursor`. Send that cursor as `after` for the next page. Changing any of
those selections starts a fresh first page. Stop when the cursor is absent or
empty. Pages reflect current state, so they are unsuitable as a frozen export.

A valid unknown or no-longer-localized term yields an empty page. An
unconfigured locale or a selected type without a current public edition can
return 404. A malformed selector or invalid cursor returns 400. A restore, or a
field-policy change for field-filtered pagination, can invalidate a cursor;
refresh the available choices before starting over. A membership change during
the response recheck can return 503: retain the previous UI and let the reader
retry deliberately.

## Render titles and native links safely

Use text nodes for authored titles. This small renderer opens each article's
native public page. A headless renderer can follow the returned `detail_url` and
render the supported public blocks as the React and Vue readers do.

```javascript
function renderArticleLinks(container, page) {
  const list = document.createElement("ul");
  for (const item of page.items) {
    const target = new URL(item.canonical_url);
    if (target.origin !== publicOrigin.origin || target.username || target.password) {
      throw new Error("Unexpected article origin");
    }
    const row = document.createElement("li");
    const link = document.createElement("a");
    link.href = target.href;
    link.textContent = item.title;
    row.append(link);
    list.append(row);
  }
  container.replaceChildren(list);
}
```

Use the returned public translation links when a reader switches language.
Discover terms again in the target locale: an available article translation
does not imply that every category has a localization there. Browser history,
loading states, an accessible language chooser and cancellation of outdated
requests belong in the frontend around these functions.

## Keep search results and their continuation together

Call `searchStories({locale: "en", q: "reading"})` for a keyword search.
Save the returned `next` object alongside the results. A **More stories**
button can pass it back to the same function. Discard it when the query,
language or type changes. Even an empty page can have another cursor if a
publication changed while the server was checking the results.

```javascript
async function searchStories({locale, q, type = "", mode = "keyword", after = ""}) {
  if (mode === "hybrid" && (type || after)) {
    throw new Error("Hybrid search has one page and no type selector");
  }
  const query = new URLSearchParams({locale, q, mode, limit: "20"});
  if (type) query.set("type", type);
  if (after) query.set("after", after);
  const page = await readPage("search", query);
  return {
    items: page.items,
    mode: page.mode,
    fallback: page.fallback,
    next: mode === "keyword" && page.next_cursor
      ? {locale, q, type, mode, after: page.next_cursor}
      : null,
  };
}
```

For a single page of blended results, pass `mode: "hybrid"`. Show the actual
`mode` in the response. If `fallback` is true, explain that the reader is
seeing keyword results. Offer a fresh keyword search for pagination. Even
when fallback occurs, a hybrid request has no continuation. Field filters are
available only in keyword mode with an exact type. Keep them unchanged across
pages if you extend this example. Search responses use `no-store`.

## Revalidate a story and handle withdrawal

Pass a summary's `detail_url` to this one-entry reader. Await each call before
starting the next. Keep the body and its validator together in memory and
revalidate on every open. A `304` has no JSON body. A `404` can mean that the
article was withdrawn or made private, even if it was visible a moment ago.

```javascript
let savedStory;

async function openStory(detailURL) {
  const url = new URL(detailURL);
  if (url.origin !== publicOrigin.origin || url.username || url.password ||
      url.pathname !== apiPath + "content/resolve" || url.hash) {
    throw new Error("Unexpected article address");
  }
  const previous = savedStory?.url === url.href ? savedStory : undefined;
  savedStory = undefined;
  const response = await fetch(url, {
    credentials: "omit",
    redirect: "error",
    cache: "no-store",
    signal: AbortSignal.timeout(15_000),
    headers: previous ? {"If-None-Match": previous.etag} : {},
  });
  if (response.status === 304 && previous) {
    savedStory = previous;
    return previous.article;
  }
  if (response.status === 404) return null;
  if (!response.ok) throw new PublicAPIError(response.status);
  const article = await response.json();
  const etag = response.headers.get("ETag");
  const policy = response.headers.get("Cache-Control") || "";
  if (etag && !/no-store/i.test(policy)) {
    savedStory = {url: url.href, etag, article};
  }
  return article;
}
```

Clear the previous article pane before opening a story. On `null`, show an
unavailable message and refresh the list. On a timeout or `503`, show a retry
action without displaying the saved body. This reader rejects redirects, so
refresh discovery to pick up a moved article's current `detail_url`. An
article containing a public aggregate uses `private, no-store` without an ETag.

The example apps render a subset of structured blocks. Check `body.incomplete`,
the format, version and block types. When your renderer cannot show a featured
image, custom fields, a posts page or a module block, explain what is missing
and link to `canonical_url`. Use returned links for native archives and
translations. Avoid guessing routes from titles or language prefixes.

## Read a page's collections

After `openStory` succeeds, use the article's optional `collections_url` to
discover its posts, attached archive or related cards. Ordinary articles may
return an empty list. The examples below keep the server's ordering and page
size. They make one request at a time.

```javascript
async function readCollections(address, after = "") {
  const url = new URL(address);
  if (url.origin !== publicOrigin.origin || url.username || url.password ||
      url.pathname !== apiPath + "content/collections" || url.hash) {
    throw new Error("Unexpected collection address");
  }
  if (after) url.searchParams.set("after", after);
  const response = await fetch(url, {
    credentials: "omit",
    redirect: "error",
    cache: "no-store",
    signal: AbortSignal.timeout(15_000),
  });
  if (!response.ok) throw new PublicAPIError(response.status);
  const data = await response.json();
  if (!Array.isArray(data.collections)) throw new Error("Invalid collections");
  return data.collections;
}

async function discoverCollections(article) {
  if (!article?.collections_url) return [];
  return readCollections(article.collections_url);
}

async function selectChoice(entry, key, value) {
  const choice = entry.choices.find(item => item.key === key);
  if (entry.kind !== "archive" ||
      !choice?.options.some(option => option.value === value)) {
    throw new Error("Choose an available archive option");
  }
  const url = new URL(entry.url);
  url.searchParams.set("filter." + key, value);
  const [selected] = await readCollections(url);
  return selected;
}

async function moreCards(entry) {
  if (!entry.next_cursor) return null;
  const [next] = await readCollections(entry.url, entry.next_cursor);
  return next;
}
```

For example, call `const groups = await discoverCollections(article)`.
Render each group's `items` with `renderArticleLinks` in its own container.
If a group has `kind: "archive"`, show the labels from `choices`. Use
`index_filter` as a suggested first control when provided. For a shelter
archive offering the value `cat` for `species`, call
`const selected = await selectChoice(archive, "species", "cat")` with that
group. Replace the displayed cards when a filter changes.

Pass `selected` to `moreCards` on a **More** click. The server supplies a
fresh `url` retaining the selected filters and a separate `next_cursor`.
Append the new page's items and keep that new page for the next click.
Hide **More** when the cursor is absent. Related cards are a fixed selection
and posts pages do not accept choice filters.

On a stale cursor (400), rediscover the choices and restart. On 404, remove
unavailable cards and check the source article again. A 503 calls for a
retry, even if the previous request succeeded. This example rejects
redirects, so refresh article discovery if the source moved.

## Send visitors to the CMS for forms and discussion

The [Reading Room browser example](../../../examples/frontends/reading-room-react/README.md#visitor-forms-and-discussion)
now includes these independent visitor controls. Configure one exact public
form key and the separate CMS command origin policies. Its
[desktop and mobile native captures](../../../examples/frontends/reading-room-react/README.md#native-visitor-verification-and-screens)
show actual local CMS forms and approved discussion, including hosted fallbacks.
The focused native browser scenario verifies Unicode/exact values, conditional
validation, same-ID immutable retries after lost responses, moderation and
withdrawal. The Node.js renderer and Vue reader retain their existing visitor
fallback behavior.

On a site with a published form keyed `contact`, use an ordinary link to
`https://cms.example/_pressprout/forms/contact`. Replace the origin and key
with your site's values. For comments, link to the article's `canonical_url`
and use its discussion link when available. The native thread at
`/_pressprout/discussion/{content-id}` displays approved comments and offers
a reply form when allowed.

The CMS pages supply the current form version or discussion request ID and
submit URL-encoded data on their own origin. The form's optional
`Accept: application/vnd.pressprout.form+json` response carries a receipt or
problem and may ask the visitor to restart. It does not provide a form schema.
Allowing the frontend origin for anonymous reads grants no cross-origin POST
access to either service.

For an independent form UI, read `/_pressprout/api/v1/forms?key=contact` using
the existing anonymous read origin policy. This returns explicit controls and
the exact form version, with no answers or private delivery configuration.
The [public form contract](../../public-content-api.md#read-one-public-form-definition)
explains the field shapes and separate `--public-form-origin` submission opt-in. Submission needs the `forms` built-in module.
Render every control. A `conditional` field remains editable and is required
only when its server-side condition applies; the boolean is not a client
visibility rule. Keep `max_bytes` separate from the optional Unicode-character
`max_length`. Keep integer and decimal values as strings.

Prepare the URL-encoded payload once per response, using the returned version,
`crypto.randomUUID()` as `submission_id`, and declared field UUID names
(repeated `UUID[]` names for multiple choices). Retain the ID and encoded body
while the result is uncertain. Submit to the returned `submit_url`:

```js
async function sendForm(submitURL, encodedBody, signal) {
  const response = await fetch(submitURL, {
    method: "POST", credentials: "omit", redirect: "error", cache: "no-store",
    headers: {
      Accept: "application/vnd.pressprout.form+json",
      "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
    },
    body: encodedBody, signal,
  });
  const json = response.headers.get("Content-Type") ===
    "application/vnd.pressprout.form+json";
  return { status: response.status, retryAfter: response.headers.get("Retry-After"),
    result: json ? await response.json() : null };
}
```

Use the same configured-origin URL checks and bounded abort handling as the
reader. Do not log answers or store them in a URL. Confirm completion only from
a successful result with a receipt. Keep the original ID and payload after a
network error, timeout or 503; show an explicit retry instead of automatically
sending another response. A known validation rejection lets the visitor edit.
A changed form, conflicting response or unavailable form needs a deliberate
restart. Refetch the definition before starting another response. Replays do
not bypass a subsequent form edit or disable. The hosted form remains usable
without the independent UI.

For discussion, read
`/_pressprout/api/v1/discussion?content_id=UUID&limit=20` through the existing
anonymous read policy. Render `author_name` and `body` as text, link items to
the supplied native permalinks, and retain the edition and limit when following
`next_cursor`. `open: false` disables a new reply while preserving approved
history. Never synthesize hidden parent context or show unapproved comments.

Independent comment submission needs its own `--public-discussion-origin`
opt-in; the form setting grants no comment authority. Create the payload once:

```js
const encodedComment = new URLSearchParams({
  request_id: crypto.randomUUID(),
  parent_id: approvedParentID || "",
  author_name: visitorName,
  body: visitorComment,
}).toString();
```

Submit it to the thread's `hosted_url` using the same fetch constraints as the
form, with exact `Accept: application/vnd.pressprout.discussion+json` instead
of the form media type. A successful result has only `accepted: true` and the
same `request_id`; say that the comment was accepted. It does not report its
current moderation state or disclose a private comment ID. Refresh approved
pages to discover published comments. On network loss or 503, retain the
encoded body and ID for explicit retry. A 409 requires deliberate restart;
429 supplies Retry-After. Closing or withdrawing a thread can deny an old
retry even after a commit. Do not silently submit a new ID. As with forms,
inspect status and Content-Type because early errors may be plain text.
Submission needs the `discussion` built-in module. See the [discussion contract](../../public-content-api.md#read-approved-discussion).
Hosted pages and feeds remain usable independently of this UI.

## Preview a saved draft in the desk

Save the draft, select **Create preview link**, then **Open preview**. Check
the revision before comparing it with the published page. The preview opens
as private HTML on the configured preview origin. A site can use a dedicated
preview host or serve private links on its public origin with
`--preview-origin public`. The link pins the saved revision and expires
within ten minutes or sooner if the issuing session expires.
Save again and create a fresh link to see newer edits.

Keep preview URLs out of reader routes, caches, logs and analytics. Public
resolve and search continue to reflect eligible publications. A preview link
does not enable draft JSON access in a separate frontend.
