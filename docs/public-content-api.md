# Public content API

Turn on the anonymous content API with the `headless-api` [built-in module](themes-and-modules.md#built-in-modules): run `pressprout module enable --module headless-api` or use **Settings › Modules** in the desk. It is off by default on a new site and works without enabling the publishing desk. While it is off, its routes answer 404 `module_disabled`. Requests use the configured public origin and its existing Gate and IP rules. The editorial API at `/api/v1` keeps its authentication and draft-editing contract.

Add repeated `--llms-path /article` selections to `serve` to list articles in the small [public reading index](agent-discovery.md) at `/llms.txt`, which the same module serves. It links to these interfaces and eligible Markdown pages without granting agent write access.

The public specification is available at `/_pressprout/api/v1/openapi.json` while enabled. [Source OpenAPI document](../internal/httpserver/content_api_openapi.json)

Build a standalone reader with [React](../examples/frontends/reading-room-react/README.md)
or [Vue](../examples/frontends/field-notes-vue/README.md). Both examples cover
search, pagination, native translation links, browser history and structured
rendering. For filtered archive pages, see [page collections](#read-collections-for-a-public-page).
For search fallback, see [published article search](#search-published-articles).

## Read publications

All endpoints accept GET and HEAD. An article's `canonical_url` opens its public HTML page; `detail_url` reads its JSON presentation and `markdown_url` reads its public Markdown representation.

| Endpoint | Result |
| --- | --- |
| `/_pressprout/api/v1/search?locale=en&q=reading` | Search current public articles in the requested locale. |
| `/_pressprout/api/v1/navigation?locale=en&location=primary` | Eligible links at a declared active-theme location. |
| `/_pressprout/api/v1/site?locale=en` | Public site branding and date conventions for that exact configured locale. |
| `/_pressprout/api/v1/locales` | `default_locale` and the host's configured reader `locales`. |
| `/_pressprout/api/v1/terms?locale=en&kind=category` | Localized categories or tags with direct current public members, their counts and native HTML archive URLs. |
| `/_pressprout/api/v1/types?locale=en` | Active content types with a current public publication in that locale, identified by `namespace`, `key` and `label`. Private-only types are omitted. |
| `/_pressprout/api/v1/content?locale=en` | Current public article summaries, newest publication first. |
| `/_pressprout/api/v1/content?locale=en&type=core/post` | Summaries for an exact namespace/key. |
| `/_pressprout/api/v1/content/resolve?path=%2Fguide` | The current public article at the escaped canonical path `/guide`. |
| `/_pressprout/api/v1/content/collections?path=%2Fanimals` | Posts, an attached type archive or related cards for the public page at `/animals`. |
| `/_pressprout/api/v1/content/resolve?path=%2Fguide&format=markdown` | A text representation derived from that same anonymous public projection. |
| `/_pressprout/api/v1/documentation/releases?locale=en` | Software identities with published documentation in that locale, in ascending lexical order. |
| `/_pressprout/api/v1/documentation/resolve?software_release=v1.0.0&topic_id=get-started.first-article&locale=en` | The currently published edition bound to that software release, topic and locale. |

Lists selected by `locale` require an exact canonical locale configured in **Reading settings**. They use 20 items by default; `limit` accepts 1–50 by default (configurable up to 250 in **Settings › Limits**). Sub-gardens mounted at a path prefix serve the same endpoints under `/<garden-address>/_pressprout/api/v1/*` and emit prefixed follow-up URLs. Follow a nonempty `next_cursor` using the same endpoint, locale and type selector in `after`. Cursors are opaque and scoped to this site and public host. Every page reads current publications; pagination does not freeze a historical export. A missing or empty `next_cursor` ends pagination. Continue when a cursor is present, even if publication rechecks leave a search page with an empty `items` array. Type discovery has the same page-size bounds and its own cursor order. Use the returned type `selector` as the `type` query value. It preserves the registry's exact case and percent-escapes each namespace/key component before normal URL query encoding.

The resolve endpoint takes a site path, not a URL. Encode the path as a query value; a Unicode canonical path uses its escaped URL spelling inside that value. Generated `detail_url` links already apply both encoding layers. Former paths and normalized spellings redirect to the current **API resolve address**. Literal percent characters are invalid under the existing publication route contract, including an escaped `%25`. There is no automatic language fallback. A current canonical route remains authoritative after the site's default language changes. Translation links include only currently configured host locales from the same publication snapshot.

Unknown or repeated query parameters, invalid cursors and unsupported selectors return 400. An unconfigured locale, missing article, withdrawn article or private publication returns 404. `release=latest` remains unsupported: release relationships and preferences are never inferred from titles, paths or version ordering.

## Read collections for a public page

Follow the optional `collections_url` in article detail. Its presence offers
discovery, even when the page has no collections. The response identifies the
source by `content_id`, `locale` and `canonical_url`. An empty `collections`
array is a successful result.

GET and HEAD require `path` in the same escaped site-path form as
`/content/resolve`. For example, use
`/_pressprout/api/v1/content/collections?path=%2Fanimals`. The source supplies
the locale and theme. An alias redirects to the canonical API address with the
other selectors intact. Omit `name` to discover all entries, or supply an exact
returned name. There is no `limit`, `locale`, `type` or `sort` override.

| Entry kind | Selection and paging |
| --- | --- |
| `posts` | A designated posts page takes precedence. Follow the native sticky order and the site's posts-per-page setting. |
| `archive` | A public page layout binds an enabled type archive. The archive uses the site's page size and can be empty before the first publication. |
| `related` | The selected article template can supply up to eight named collections. Each excludes the source and contains at most the declared 1–100 cards. These fixed lists accept no filters or continuation. |

Each entry has `name`, `kind`, `type`, `url`, `items`, `choices` and `filters`.
Cards contain public summaries, `sticky`, a `fields` object and an optional
approved `featured_image`. The response omits raw revisions, schema versions
and the theme's internal query definitions.

For an attached archive, build controls from `choices`. Each choice has a
`key`, `label` and `options` with machine `value` and display `label`. The
optional `index_filter` names a choice that is still available. For example,
use `filter.species=cat` only if `species` offers `cat`. Supply up to eight
distinct keys, each with one exact value. All must match. Keys and values
are limited to 128 and 4,096 UTF-8 bytes respectively before query encoding.
Discovery omits empty options, keys or values containing control characters,
and choices with no selectable options. The `filters` object reports the
selected values without the `filter.` prefix.

The API reserves space for the cursor in addition to the encoded filters on
collections, content lists and search. When using long selectors, check the
request URL limit on any reverse proxy serving the API.

For posts or archives, add `after=` followed by the encoded `next_cursor` to
the entry's `url`. It already includes the name and selected filters. Stop
when the cursor is absent. Start over on a selector change, a restore or a
change to the source, theme, field policy or page size. A stale cursor or
invalid selection can return 400. An unavailable source or requested name
returns 404. Drop the old view after withdrawal.

The server checks the public page, selection, cards and restore epoch again
before returning a body or honoring `If-None-Match`. A changed projection can
return 503 without a partial page. GET and HEAD share the same validator.
With browser reading enabled, OPTIONS checks the origin and requested method
without requiring a path or looking up a publication.

## Discover taxonomy terms

`GET /_pressprout/api/v1/terms?locale=en&kind=category` lists localized categories with at least one current public member. Use `kind=tag` for tags. Each item contains only the public term ID, kind, locale, label, slug, native HTML `canonical_url` and `published_count`. The count covers direct assignments on current published revisions on this host and locale; it does not include descendants. Draft-only terms, private and password-protected publications, withdrawn items, unconfigured locales and other hosts do not contribute. Public `noindex` articles remain eligible, matching native archive listings. No editorial term fields or account data are returned.

Pages use an ID-ordered opaque `next_cursor`, bound to the host, locale, kind and restore epoch. The default limit is 20 and the maximum 50; use the same locale and kind for continuation. Pages are fresh observations, not frozen exports. Eligibility and term metadata are rechecked before output: a concurrent change can return 503 without a partial page. Counts may inspect more rows than the page limit within the normal request deadline. GET and HEAD use the normal anonymous CORS and Gate rules, with `Cache-Control: no-store`, no ETag or 304. The canonical link opens the native HTML archive; this endpoint does not provide a JSON archive filter.

## List articles for a term

Add `term_id=<UUID>` to `/content` using the ID from term discovery. The UUID must use its canonical lowercase spelling and be nonzero. The filter selects direct assignments on current public revisions for the requested host and locale; it does not include descendants or draft assignments. A valid unknown, nonpublic or unlocalized term produces an empty page. Private, password-protected, withdrawn and wrong-host items are excluded. Public `noindex` articles retain the native archive behavior and remain eligible.

The term combines with an exact type and otherwise supported field filters, sorting and documentation selectors using AND. Existing restrictions on field filters and documentation selectors still apply. Follow `next_cursor` with the same term and other selectors. Term-filtered cursors bind the restore epoch as well as the term; a restore or changed selector requires a fresh page. These responses use `Cache-Control: no-store` and no ETag or 304. The selected page and field policy are rechecked before release; concurrent membership or policy changes can return 503 without a partial document. Pagination bounds output, not the number of rows examined; work remains subject to the existing request deadline.

## Search published articles

`GET /_pressprout/api/v1/search?locale=en&q=reading` searches the same public keyword index as the site's native search. The locale must be exact and configured on this host. The query is required, limited to 256 UTF-8 bytes and eight distinct native search terms, and must contain searchable text. Keyword results are current public summaries, newest publication first. An optional exact `type` selector from `/types` is applied before selecting the keyword page. The default `limit` is 20, with a range of 1–50. Continue with `next_cursor` in `after` while keeping the exact query, locale and type. The cursor binds the site, host, restore epoch, selected type policy and native search stream. A type policy change requires a fresh search. Pages are current snapshots, not a historical export; a concurrent change may shorten a page.

`mode=hybrid` requests the site's existing configured hybrid service. It returns only a bounded first page and accepts neither `type` nor `after`. `mode` in the response identifies the actual result mode; `fallback: true` means the service was unavailable or disabled and the result used native keyword search. Hybrid and fallback responses do not advertise a continuation. Hybrid does not accept `filter.<field>` predicates. Keyword searches can combine up to four exact field filters with an exact type, using the same public-field rules described below. Filters apply before page selection and before the literal-to-subject fallback. Keep all filters unchanged when following a cursor. Current and retained schema versions must both expose each filtered field as public and filterable; an active policy change requires a fresh search. Publication and filter eligibility are rechecked before release, so concurrent edits may shorten a page. The page limit bounds returned items; matching and ordering may inspect more rows under the existing request deadline.

The public API does not record search text as analytics. A deployment's proxies and access logs can have their own logging policies. Results are rechecked against current publication, canonical route, revision, generation and search-field policy before release; private, password-protected, withdrawn and stale field-policy hits are excluded. Responses use `Cache-Control: no-store`, do not issue validators or return 304, and use the normal anonymous CORS, HEAD and OPTIONS contracts.

## Filter ordinary content types

Use the exact `type` selector from type discovery, then add up to four `filter.<field-key>=<value>` query parameters. They combine with AND and compare top-level public, filterable text or integer fields for exact equality. Field keys are limited to 128 bytes and filter values to 1,024 bytes. Text matching uses exact UTF-8 bytes; integers use canonical signed decimal notation. For example, `/content?locale=en&type=site%2Fdocumentation&filter.software_release=v1.0.0&filter.section_key=getting-started&sort=display_order` works with ordinary documentation content-package articles when those fields are declared public and filterable. These are generic fields, independent of the legacy importer bindings described below.

`sort=<field-key>` orders by a top-level public, filterable integer ascending; prefix the key with `-` for descending. Missing and null values come last in either direction. Integer sorting may scan and sort qualifying rows under the existing request deadline; it does not guarantee a fixed database-work bound. Equal values use publication time and article identity as deterministic ties. Without `sort`, matching articles use the existing newest-first order. The page size remains 1–50. Continue with `next_cursor` using the same locale, type, filters and sort. A cursor also binds the current field policy and restore epoch; a policy change requires a fresh first page. Pages read current state, not a frozen export.

The active field must be both public and filterable, and the field must have the same identity and kind, public and filterable in the retained schema of each publication. A publication with an incompatible retained schema is omitted rather than exposing historical private values. Unknown, private, non-filterable, nested, repeated or unsupported fields and malformed values return 400. A type with no current public edition on the requested host and locale returns 404. The query supports at most 128 retained schema versions among eligible publications for that type/host/locale; if that ceiling is exceeded it returns 503 without a partial result. Field filters and sort cannot be combined with the legacy `software_release` or `topic_id` selectors.

## Select documentation releases

Articles with retained legacy documentation plan/apply bindings have a stable binding to `software_release`, `topic_id` and their locale. Ordinary documentation content-package imports do not create these bindings, and these selectors do not provide generic custom-field release or topic filtering. A bound article's summary and detail include `documentation` with those first two identities and `development`. The development flag is true for deliberately published `next` documentation. Stable software identities use `vMAJOR.MINOR.PATCH`.

Use `software_release=v1.0.0` on `/content` to list only publications bound to that release. Add `topic_id=get-started.first-article` to select one topic; a topic filter requires a software release. These filters apply before the result limit. They can be combined with the exact content-type selector. Cursors include every selected filter, so a cursor from another release or topic returns 400. Unfiltered lists preserve their existing behavior and may contain several releases.

`/documentation/releases` supports the normal `locale`, `limit` and `after` parameters. It lists only identities with a current public edition on this host in that configured locale. Private, withdrawn, purged, wrong-host and draft-only editions do not make a release discoverable. Discovery uses ascending lexical order, not semantic-version precedence: `next` sorts before `v…`, and `v1.10.0` can sort before `v1.2.0`. Readers choose an exact identity; there is no automatic latest selection.

The logical resolve address stays unchanged when an editor moves the article's canonical route. It returns the same public DTO directly, with the current `canonical_url` and `detail_url`. Its translations must be current public editions bound to the same release and topic, in configured host locales, and members of the native translation group. A public group sibling without that binding is omitted.

Importing a correction changes drafts and import baselines. It does not replace the selected public revision. The API therefore exposes no `docs_revision`, bundle digest, facts digest or source-commit claim as publication provenance. The public body changes only when a revision is published. Local editorial changes remain part of that selected publication. Purged imports retain private identity tombstones for recovery and idempotency, but cannot resolve through this API.

These endpoints do not create HTML routes, publish articles, change menus or supply release-filtered semantic search. The retained bindings remain available for previously imported native articles. [Legacy documentation import compatibility](release-documentation.md#legacy-documentation-import-compatibility)

## Read public Markdown

Both `/content/resolve` and `/documentation/resolve` accept `format=markdown`. Omit `format` or use `format=json` for the JSON contract. Other endpoints reject this parameter. Selection is explicit in the URL; the server does not negotiate on `Accept` or change the ordinary HTML route. Canonical redirects preserve the selected format.

Markdown uses `text/markdown; charset=utf-8`, `Content-Language`, a `Link` header naming the canonical HTML page, and `X-Pressprout-Markdown-Version: 1`. The document identifies its canonical URL and locale, includes available publication/update timestamps, and retains exact documentation software/topic identities. Published `next` documentation carries an explicit development notice. Its language links use the same eligible native editions as JSON, including release/topic matching for documentation.

This is a readable body projection, not a source export or a full theme render. Native headings, paragraphs, quotations, nested lists, inline code, links, approved inline image URLs/alt/captions and available language links are supported. Bold and italic styling becomes plain text. Numeric list labels are explicit bullet text so zero, negative and reversed counters are not silently renumbered; alphabetic/Roman styling is not reproduced. Line breaks in headings become spaces. Text punctuation is escaped using [CommonMark's rules](https://spec.commonmark.org/0.31.2/#backslash-escapes), and inline code uses matching [code-span delimiters](https://spec.commonmark.org/0.31.2/#code-spans). Relative links resolve against the canonical article, not the API endpoint. Raw HTML is not emitted, and URLs are restricted to HTTP, HTTPS and mailto links. The media type follows [RFC 7763](https://www.rfc-editor.org/rfc/rfc7763.html).

Custom field values, flexible field rows, module-specific blocks and theme-generated navigation/collections are not expanded. Unsupported block content, public custom fields, a posts-page listing, or deleted/super/subscript and special list formatting set `X-Pressprout-Markdown-Incomplete: true` and append a visible note pointing readers to the canonical page. `false` means no such omission was observed in this projection; it does not promise pixel or semantic equivalence to every theme. The JSON projection remains available for consumers that support structured fields. Featured-image presentation belongs to the theme; only body-selected approved inline images are included here.

The same opt-in flag, public origin, Gate/IP rules, current-publication checks and 16 MiB response bound apply. Every GET, HEAD and conditional read checks current eligibility before returning content or 304. Errors remain bounded JSON problem responses with `no-store`; Markdown does not expose drafts, unlocked articles, raw module attributes or private media. Its public API URL retains `X-Robots-Tag: noindex` to keep the canonical HTML as the indexable presentation. This format grants no agent write authority and makes no training-consent or ranking promise; consuming agents should treat authored text as untrusted content.

## Navigation

`GET /_pressprout/api/v1/navigation?locale=en&location=primary` returns `locale`, `location` and ordered `items`. Locations are limited to `primary` and locations actually declared by active theme entry templates, including inherited declarations and child overrides. An unknown location or unconfigured locale returns 404; a declared location without an assigned or same-key menu returns an empty array. The menu is bounded to 100 entries and four levels, and excludes editor menu names, keys and IDs.

Article links are included only for current public canonical publications on this host and locale. Authored external HTTPS links and nonempty groups are retained; links that open a new tab include `noopener` in their relation tokens. A localized category or tag link includes `term_id` and the escaped, root-relative archive `url`. Resolve it against the public origin, or pass the ID to [list articles for that term](#list-articles-for-a-term). Manually entered internal or same-host URLs and the descendants of omitted links remain excluded. Private, withdrawn and password-protected articles remain unavailable. GET and HEAD use the anonymous API CORS, Gate and IP rules. Each request rechecks the active theme, menu and current eligibility before conditional validation; a restore epoch or selected theme change also changes the validator.

## Site presentation

`GET /_pressprout/api/v1/site?locale=en` reads the configured public origin, exact `locale`, `site_title`, `tagline`, `time_zone`, `date_format`, `time_format` and `week_start`. Title and tagline come from the requested host and locale in Reading settings. Empty branding remains empty; the server does not borrow another language's profile. Date conventions are site-wide. Patterns use the native WordPress/PHP-style date syntax, not JavaScript `Intl.DateTimeFormat` options; week start is 0 for Sunday through 6 for Saturday.

Use `latest_articles: true` to select the latest-articles listing. For a public homepage, follow the absolute `homepage_detail_url` to read its publication. If `latest_articles` is false and the detail URL is absent, the root may be protected. Do not substitute another publication.

The response is an explicit public projection. Administration email, private settings versions, homepage draft assignments and credentials are omitted. Branding, configured-locale eligibility and date settings are read from one database snapshot on every request. Changes to public values or the restore epoch change the validator; changing only the administration email does not. Removing a locale returns 404 even when the caller sends an older ETag. The endpoint supports the same HEAD, anonymous CORS, Gate/IP and no-cache contracts as publication reads. It does not publish drafts or expose navigation definitions.

## Presentation data

Summaries contain the public article ID, actual locale, type identity, title, authored excerpt, canonical URL, detail URL and publication/update times. Detail responses add `body`, `fields`, approved media and available public translation links. Raw stored revisions, editable draft data, editorial values, private originals and module attributes are excluded.

`body.format` is `pressprout.public-blocks` and `body.version` is `1`. Its blocks describe native paragraphs, headings, supported rich-text runs, quotations, lists, approved inline images and selected flexible field rows. Image records contain public delivery URLs, intrinsic width and height, with alt text and captions on their containing blocks. A server without its private media directory omits media it cannot deliver.

Public fields carry `kind`, `state` and `value`. Explicit empty fields use `state: "null"` and `value: null`; absent fields are omitted. Containers preserve their row order, field order and selected layout. Article references contain current public titles and URLs, and image references contain approved rendition URLs and dimensions. The field must have been public in the published revision's retained schema and remain public under the current schema. Making a formerly private field public does not expose its old saved values. Revoking a public field takes effect on the next read.

Integer and decimal values and price amounts use exact decimal strings. This preserves the full signed 64-bit integer range in JavaScript clients as well as other consumers. JSON-kind field source is returned as a string. A public rich HTML field has `format: "html"`; its value passes through the same supported-markup sanitizer as the public field renderer. Unsupported markup suppresses that field's presentation value.

The API does not execute private module envelopes. `body.incomplete: true` reports content that needs an additional public presentation contract. Use `canonical_url` to open its HTML presentation. Read menus from `/navigation` and page collections from `collections_url`. A page assigned as the posts page has `posts_page: true` and an empty saved body and fields. Its `posts` collection supplies the public cards. The `noindex` flag reflects the article's effective crawler restriction and does not make a public article private.

## Read one public form definition

`GET /_pressprout/api/v1/forms?key=contact` returns the current enabled form
on this site. `HEAD` and conditional reads use the same current-state checks.
Use an exact configured key; this endpoint does not enumerate forms. Forms
follow the hosted form's site ownership and saved locale, independently of
article publication and reader language configuration.

The response contains `key`, `title`, `locale`, an exact decimal-string
`version`, `hosted_url`, `submit_url`, ordered `fields` and, while the site
requires reCAPTCHA, `recaptcha`. Each field contains `id`, its schema `key`,
`label`, `kind`, `required`, `conditional`, `multiple`, `max_bytes`,
optional `max_length`, and ordered `{value,label}` options. It contains no
editorial defaults, role configuration, delivery addresses, submitted answers
or private receipt lookup. Render labels and options as text.

Render every declared control. `required` means unconditionally required;
`conditional` means required when the server's condition is met. As with the
native form, this boolean does not expose a visibility expression or let the
client decide whether conditional validation passes. Leave those controls
editable without unconditional HTML `required`; the server checks the values.
`max_bytes` is the 16,384-byte UTF-8 bound per submitted field value. Multiple
choices must fit that bound as a JSON string array, including escaping.
`max_length`, when present, is a separate schema limit in Unicode characters
for text or each choice token. Integer and decimal inputs remain strings.
A theme that draws its own markup can map `key` to its own localized labels
and submit under `id`.

`recaptcha` holds `site_key` and `field` (`g-recaptcha-response`). Load
Google's script only after the visitor agrees, by a click or a consent choice,
render the v2 checkbox with `site_key`, and send its token in `field` with the
submission. The member appears and disappears with the setting, and the ETag
changes with it. [reCAPTCHA for public forms](platform-services.md#recaptcha-for-public-forms)

A strong ETag covers the bounded definition. The server rechecks the complete
enabled definition and restore epoch before returning bytes, HEAD metadata
or 304. Editing or disabling a form invalidates old controls. A failed recheck
returns an error without an ETag. The public-read origin setting allows only
GET/HEAD/OPTIONS here; it grants no submission authority.

The resource also needs the `forms` built-in module. While that module is off,
GET and HEAD answer 404 `module_disabled`, even with a current validator.

## Submit a visitor form from another frontend

The existing `POST /_pressprout/forms/{key}` belongs to the `forms` built-in module and has an independent opt-in setting:

```sh
pressprout serve \
  --public-content-api-origin https://reader.example \
  --public-form-origin https://reader.example
```

Repeat `--public-form-origin` for up to 32 exact HTTPS or loopback HTTP origins,
or use `PRESSPROUT_PUBLIC_FORM_ORIGINS`. It is independent of the optional
reader API. Without it, the native same-origin form and its JSON enhancement
retain their original behavior. It enables no discussion, Desk, MCP or reader
route. Command preflights allow POST with Accept/Content-Type only, no
credentials and no preflight caching; anonymous read CORS remains read-only.

An external request needs its exact allowed browser Origin, exactly
`Accept: application/vnd.pressprout.form+json`, and
`Content-Type: application/x-www-form-urlencoded` (optional UTF-8 charset).
Use `credentials: "omit"`; Cookie and Authorization headers are rejected before
storage access. Do not send admin keys. Origin checks also apply to a simple
POST that needs no preflight.

Send the current decimal-string `version`, a fresh canonical nonzero UUID as
`submission_id`, and only the declared field UUIDs. A multiple-choice field
uses repeated `UUID[]` names containing option values, not labels. An empty
value is omitted unless it is a declared empty option. Each form admits 120
distinct submissions per database minute across instances. Submissions and
notification intents commit together as private data; submission never
creates or publishes an article.

While the definition has `recaptcha`, also send the widget's token as
`g-recaptcha-response`. A missing or refused token returns 403 and an
unverifiable one 503; nothing is stored in either case. Each token is good for
one verification, so a retry, including an exact replay, needs a new check; a
JSON result with `recaptcha: true` says so.

A successful JSON result contains only `receipt`. Validation returns 422;
429 carries `Retry-After: 60`; 409 with `restart: true` means the form or that
submission changed. Early parsing, origin and not-found errors can be
`text/plain`, so inspect status and Content-Type before parsing a JSON result.
After a timeout, network failure or 503, retain the original submission ID
and exact payload. Offer an explicit retry with those values; do not
silently generate a new response. Exact successful replays do not queue
another notification or charge quota. Replays still check the current form's
enabled state and version first; a later edit or disable can require restart
or return 404 even after an earlier commit. A new ID is for a deliberate new
response. Hosted form links remain the fallback.

## Read approved discussion

`GET /_pressprout/api/v1/discussion?content_id=UUID&limit=20` reads one native
public edition's discussion on this host. Use a canonical lowercase nonzero
UUID. `limit` is 1–100, default 20. Pass `next_cursor` as `after` with the same
edition and limit; the continuation also binds the site, host and restore
epoch. Unknown, duplicate and malformed query parameters return 400.

The response contains `content_id`, `title`, `locale`, `canonical_url`,
`hosted_url`, `feed_url`, `open`, `items` and optional `next_cursor`. Items have
`id`, `url`, `author_name`, `body`, `kind` and `created_at`, with `parent_id` and
`parent_author` only when the parent is still approved. Render author and body
as plain text. Imported approved pingbacks and trackbacks retain their native
kind. Private moderation metadata, request receipts, pending, held, spam and
removed comments are excluded. A reply to a hidden parent remains readable
without revealing its parent's identity or author.

The publication must remain canonical and public with an active content type
on the requested host. The native publication locale is returned; this endpoint
does not invent a language fallback. Closed discussions with approved history
remain readable. A draft, private, password-protected or withdrawn article is
unavailable. GET, HEAD and conditional reads recheck the complete bounded
projection and current epoch before returning bytes or a validator. An
in-flight publication, moderation or policy change withholds the stale page.
Refresh the current page rather than treating a 503 as an empty discussion.
The resource also needs the `discussion` built-in module. While that module is
off, GET and HEAD answer 404 `module_disabled`, even with a current validator.
The normal anonymous read origin policy remains GET/HEAD/OPTIONS only.

## Submit a visitor comment or reply

The existing `POST /_pressprout/discussion/{content-id}` belongs to the `discussion` built-in module and separately supports
credential-free external JSON-result submissions when the operator enables
`--public-discussion-origin https://reader.example` (repeat up to 32 exact
HTTPS or loopback HTTP origins), or `PRESSPROUT_PUBLIC_DISCUSSION_ORIGINS`.
The form and reader origin settings grant no discussion write access. With
no discussion origin entries, native CMS-Origin HTML submission remains the
default. This opt-in enables no Desk, MCP, form or public reader access.

Send exactly `Accept: application/vnd.pressprout.discussion+json` and UTF-8
`application/x-www-form-urlencoded` data, using `credentials: "omit"` and no
Authorization header. The browser Origin must exactly match an entry; Cookie
and Authorization headers are rejected before storage access. Command OPTIONS
allows only POST and Accept/Content-Type request headers, with no credentials
or preflight caching. Simple POSTs still undergo the same Origin check.

Exactly four fields are required: a fresh canonical nonzero UUID `request_id`,
`parent_id` (empty for a root comment), `author_name`, and `body`. For a reply,
the parent must currently be approved in this edition. Keep values in the
request body, never the URL. The encoded body limit is 24,736 bytes. After
trimming, names are 1–160 UTF-8 bytes and bodies 1–8,000; body line endings
normalize to LF. Names reject control characters; bodies allow line breaks
and tabs. Validation, publication/open policy, reply parent, receipt and rate
checks are shared with hosted comments. New comments enter moderation.

A 200 JSON result contains only `accepted: true` and the caller's `request_id`.
It reports durable acceptance or a matching receipt replay, without a private
comment ID, submitted text or current moderation state. A replay after approval
must not be presented as a fresh pending comment. Only approved comments
appear in the reader API. Native HTML submissions retain their 303 confirmation.

422 means invalid values or reply target; 409 with `restart: true` means a
conflicting request or duplicate normalized payload under another ID. A known
validation failure also checks public thread eligibility like native error
rendering. 429 includes `Retry-After` under the current shared operator limits
(default five client-bucket and 120 site posts per ten minutes). Trusted proxy
configuration alone determines the verified client address; payloads and
arbitrary forwarded headers cannot select it. Early protocol errors can still
be `text/plain`, so inspect status and Content-Type before parsing JSON.

After timeout, network loss or 503, retain the exact request ID and immutable
payload and offer an explicit retry. Identical successful replays do not
create another comment or charge quota. Changed IDs are not a retry mechanism.
Current publication/open checks precede receipt replay: closing or withdrawing
the article can deny an old request even after an earlier commit. Do not infer
that a denied replay means the earlier comment was never accepted. Keep the
hosted thread and approved permalinks as the fallback.

## Validation and access

Successful reader responses without aggregate blocks use `Cache-Control: no-cache` and a strong `ETag`. Send `If-None-Match` to revalidate; the server reads current eligibility before returning 304. A withdrawal or visibility change therefore cannot be served through an old validator. Changing public field policy, approved media or the restore epoch changes the corresponding representation or validator. HEAD returns the same status and representation headers without the body. Errors use `no-store` and never include private database diagnostics.

Responses are limited to 16 MiB. If the projection cannot be completed within its request deadline or byte bound, the server returns 503 without a partial JSON document. Consumers should handle this status without treating it as an empty publication.

The API is anonymous. Desk sessions and article-unlock cookies do not expand its visibility, and password-protected articles remain unavailable. Cross-origin browser access is disabled by default; an application can always read through its own server. An explicit public-read origin allowlist enables the browser flow below. It grants no private API or MCP access.

Approved native image DTOs also expose optional `variants` and `srcset` with actual width descriptors and URLs under the configured public origin. Only fixed JPEG presets are supported; an SVG image (URL ending in `.svg`) lists only its approved URL. Native placement approval is checked again when each image is requested, including conditional requests. [Preset, cache and restore contract](responsive-images.md).

A public video field whose MP4 the operator allows to play has an object `value` with `url`, `width`, `height`, `duration_ms`, an optional `poster_url` and `subtitles` (`url`, `locale`, `label`). Without the permission the field is absent. The addresses answer byte ranges and check the permission on every request. [Public video](storage.md#public-video)

For an external player, set `--public-content-api-origin` to the player origin and opt in with `--public-video-cors`. A `<video crossorigin="anonymous">` element can then fetch public MP4 and WebVTT tracks with anonymous GET or HEAD, including a single byte range. A same-origin proxy for both resources is also possible. The setting never authorizes playback of a withdrawn file.

Approved module aggregate blocks use the closed `public-aggregate` DTO. Aggregate-containing responses are buffered and rechecked before delivery, with `private, no-store`, no ETag and no 304. Markdown retains its omitted/incomplete behavior and does not invoke aggregate presenters. [Contract and limits](public-aggregate-views.md).


## Read directly from a browser application

With the public API enabled, add `--public-content-api-origin https://frontend.example` for each allowed frontend origin, up to 32 entries, or set `PRESSPROUT_PUBLIC_CONTENT_API_ORIGINS` using the CLI's comma-separated list convention. This is deployment configuration and takes effect when that server starts. Use the same configuration across replicas. HTTPS origins and explicit loopback HTTP origins such as `http://127.0.0.1:3000` are accepted; paths, trailing slashes, credentials, wildcard origins and `null` are refused. Standard default ports and hostname case are canonicalized.

Browser clients use anonymous reads:

```javascript
const response = await fetch(
  "https://cms.example/_pressprout/api/v1/content?locale=en",
  { credentials: "omit" }
);
if (!response.ok) throw new Error(`Public API returned ${response.status}`);
const page = await response.json();
```

Only explicitly registered public API routes receive this policy. Public JSON and Markdown still use GET or HEAD. A valid browser preflight uses OPTIONS, requests GET or HEAD, and may request `If-None-Match` for manual revalidation. Other extra headers, including `Authorization`, are refused. Valid preflights return 204 after runtime readiness checks and retain the public Gate and IP rules. They check transport availability, not whether an article currently exists. Preflight caching is disabled. Without a configured origin allowlist, OPTIONS retains the existing 405 behavior.

An allowed response returns the exact origin and `Vary: Origin`; it never sends `Access-Control-Allow-Credentials`. JavaScript can inspect `ETag`, `Link`, `Content-Language`, `X-Pressprout-Markdown-Version` and `X-Pressprout-Markdown-Incomplete`. Allowed requests' API errors, canonical redirects and 304 responses retain those headers, so handle their normal status codes. Wrong hosts, unknown routes and denied origins/preflights grant no browser access. A known public route with a disallowed or malformed Origin returns 403. Requests without Origin retain the ordinary server-client contract; CORS is browser response-sharing policy, not authentication or content secrecy.

The public API origin setting alone adds no headers to the admin API, MCP, previews, media files, visitor commands or the rest of the website. To share approved MP4 and WebVTT responses with those origins, also enable `--public-video-cors`. Do not put long-lived admin keys in frontend JavaScript. Cookies and article-unlock state never expand public visibility, and `credentials: "include"` is not supported for cross-origin reads. Current publication checks, field/media policy, byte limits, cache rules and aggregate rechecks remain unchanged.

To exercise the browser contract after installing the admin's Playwright dependency and Chrome, set `PRESSPROUT_PUBLIC_API_BROWSER=1` and run `go test ./internal/httpserver -run '^TestContentAPIBrowserContract$' -count=1 -v`. `PRESSPROUT_BROWSER_CHANNEL` selects another installed Playwright browser channel. The test uses three disposable local HTTP origins and the actual Go handler; the native host contract separately checks stored publications and Gate/IP composition.
