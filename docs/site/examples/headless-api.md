# Build a public category browser

This example connects a frontend to Pressprout's anonymous public API. It works
with ordinary content types and public taxonomy assignments. It needs no admin
key, Desk session or MCP connection.

Enable `--public-content-api` on the CMS server. For a browser served from another
origin, also configure `--public-content-api-origin https://frontend.example`.
Use the deployment's public origin for `publicOrigin` below. The [public API
reference](../../public-content-api.md) describes its visibility, CORS and
pagination rules; the [React and Vue readers](../../../examples/frontends/README.md)
show complete applications and structured body rendering.

## Make anonymous, bounded requests

The helper accepts only the three list endpoints used by this walkthrough. It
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
  if (!["terms", "types", "content"].includes(endpoint)) {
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

The public API returns authored text. Put titles into text nodes rather than
HTML. This small renderer intentionally opens each article's native public
page; a fully headless renderer can follow the returned `detail_url` and render
the supported public blocks as demonstrated by the React and Vue readers.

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
