# Public content API

Enable the anonymous content API with `pressprout serve --public-content-api` or `PRESSPROUT_PUBLIC_CONTENT_API=true`. It is disabled by default and works without enabling the publishing desk. Requests use the configured public origin and its existing Gate and IP rules. The editorial API at `/api/v1` keeps its authentication and draft-editing contract.

The public specification is available at `/_pressprout/api/v1/openapi.json` while enabled. [Source OpenAPI document](../internal/httpserver/content_api_openapi.json)

## Read publications

All endpoints accept GET and HEAD. An article's `canonical_url` opens its public HTML page; `detail_url` reads its JSON presentation.

| Endpoint | Result |
| --- | --- |
| `/_pressprout/api/v1/locales` | `default_locale` and the host's configured reader `locales`. |
| `/_pressprout/api/v1/types?locale=en` | Active content types with a current public publication in that locale, identified by `namespace`, `key` and `label`. Private-only types are omitted. |
| `/_pressprout/api/v1/content?locale=en` | Current public article summaries, newest publication first. |
| `/_pressprout/api/v1/content?locale=en&type=core/post` | Summaries for an exact namespace/key. |
| `/_pressprout/api/v1/content/resolve?path=%2Fguide` | The current public article at the escaped canonical path `/guide`. |

List requests require an exact canonical locale configured in **Reading settings**. They use 20 items by default; `limit` accepts 1–50. Follow a nonempty `next_cursor` using the same endpoint, locale and type selector in `after`. Cursors are opaque and scoped to this site and public host. Every page reads current publications; pagination does not freeze a historical export. An empty `items` array ends the list. Type discovery has the same page-size bounds and its own cursor order. Use the returned type `selector` as the `type` query value. It preserves the registry's exact case and percent-escapes each namespace/key component before normal URL query encoding.

The resolve endpoint takes a site path, not a URL. Encode the path as a query value; a Unicode canonical path uses its escaped URL spelling inside that value. Generated `detail_url` links already apply both encoding layers. Former paths and normalized spellings redirect to the current **API resolve address**. Literal percent characters are invalid under the existing publication route contract, including an escaped `%25`. There is no automatic language fallback. A current canonical route remains authoritative after the site's default language changes. Translation links include only currently configured host locales from the same publication snapshot.

Unknown or repeated query parameters, invalid cursors and unsupported selectors return 400. An unconfigured locale, missing article, withdrawn article or private publication returns 404. There is no documentation-release filter or inferred release relationship: `release=latest` is unsupported. Independently published documentation releases can both appear.

## Presentation data

Summaries contain the public article ID, actual locale, type identity, title, authored excerpt, canonical URL, detail URL and publication/update times. Detail responses add `body`, `fields`, approved media and available public translation links. Raw stored revisions, editable draft data, editorial values, private originals and module attributes are excluded.

`body.format` is `pressprout.public-blocks` and `body.version` is `1`. Its blocks describe native paragraphs, headings, supported rich-text runs, quotations, lists, approved inline images and selected flexible field rows. Image records contain public delivery URLs, intrinsic width and height, with alt text and captions on their containing blocks. A server without its private media directory omits media it cannot deliver.

Public fields carry `kind`, `state` and `value`. Explicit empty fields use `state: "null"` and `value: null`; absent fields are omitted. Containers preserve their row order, field order and selected layout. Article references contain current public titles and URLs, and image references contain approved rendition URLs and dimensions. The field must have been public in the published revision's retained schema and remain public under the current schema. Making a formerly private field public does not expose its old saved values. Revoking a public field takes effect on the next read.

Integer and decimal values and price amounts use exact decimal strings. This preserves the full signed 64-bit integer range in JavaScript clients as well as other consumers. JSON-kind field source is returned as a string. A public rich HTML field has `format: "html"`; its value passes through the same supported-markup sanitizer as the public field renderer. Unsupported markup suppresses that field's presentation value.

The API does not execute private module envelopes. `body.incomplete: true` reports content that needs an additional public presentation contract. Use `canonical_url` to open its HTML presentation. This core API also omits theme-generated navigation and article collections. A page assigned as the posts page has `posts_page: true` and an empty saved body and fields; use the publication-list endpoint for articles. The `noindex` flag reflects the article's effective crawler restriction and does not make a public article private.

## Validation and access

Successful responses use `Cache-Control: no-cache` and a strong `ETag`. Send `If-None-Match` to revalidate; the server reads current eligibility before returning 304. A withdrawal or visibility change therefore cannot be served through an old validator. Changing public field policy, approved media or the restore epoch changes the corresponding representation or validator. HEAD returns the same status and representation headers without the body. Errors use `no-store` and never include private database diagnostics.

Responses are limited to 16 MiB. If the projection cannot be completed within its request deadline or byte bound, the server returns 503 without a partial JSON document. Consumers should handle this status without treating it as an empty publication.

The API is anonymous. Desk sessions and article-unlock cookies do not expand its visibility, and password-protected articles remain unavailable. CORS is not enabled; a separate browser application should read through its own server. No credential or arbitrary origin configuration is accepted by this API.
