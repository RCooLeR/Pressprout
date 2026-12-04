# Personal integration keys

Personal integration keys are owner-managed server-to-server credentials for explicitly selected saved-article, site analytics and discussion administration operations. Existing `article`, `save` and `history` permissions retain their meanings. Analytics permissions use the exact existing API operation IDs below. Keys do not authorize MCP tools; delegated MCP has its own explicit consent. The operation catalog describes implemented adapters and never authorizes a request.

## Issue and manage

In Desk, open your profile's integration keys section. Only the owner can create, rotate or reduce a key. An operator may inspect bounded key metadata and revoke another owner's key from that user's detail; an operator cannot mint or rotate a credential for someone else. Existing session and CSRF requirements protect these lifecycle operations, and native storage rechecks the actual session, current actor grant, owner credential generation and restore epoch.

Choose an explicit expiry no later than 90 days ahead. There are fixed limits of 25 unrevoked keys per owner and 1,000 per site, plus retained-row limits of 250 per owner and 10,000 per site. Transactional site admission enforces these limits across processes. Expired or generation-invalid keys may occupy admission capacity until bounded maintenance retires them; issuance also performs bounded cleanup. Revoked rows remain available for 90 days after retirement before bounded maintenance removes them. History cleanup is gradual, rather than a promise that every row disappears at its exact deadline.

The credential is shown once after a successful create or rotation. Store it in the integrating service's secret manager; do not put it in browser code, URLs, source control, screenshots or logs. Listing keys never returns credentials or digests. The canonical credential format is ppk1_<UUID>_<43-character base64url secret>; the random secret has 32 bytes of entropy. Storage retains its SHA-256 verifier, never the credential. The UUID identifies a candidate row and grants no authority by itself.

Rotation atomically replaces the verifier under the same key identity and increments its version, with no overlap between the old and new secret. It preserves the scope and expiry. Reduction may remove exact operations, narrow compatible selectors or shorten expiry; it cannot widen an existing policy or upgrade its frozen semantic versions. Metadata exposes readonly `operation_versions` beside `policy`; an older semantic version remains visible and revocable, but cannot execute a newer operation. A key invalidated by owner changes, expiry or restore cannot be revived through rotation. Any unrevoked metadata row can be explicitly revoked, including an expired row. Mutations require the listed strong If-Match version. A 412 requires a fresh list and an intentional retry. A 5xx or lost response may follow a committed change: reload successfully before another lifecycle change; a lost one-time secret cannot be retrieved.

## Exact article authority

Choose article, history, or both; save additionally requires article. History is independent: existing article/save keys gain no history permission, and a history-only key cannot read or save through the current-article endpoint. The latest retained revision can contain the current body, so history is still private-body access. Locale, type and article selectors are optional and conjunctive. They narrow, rather than replace, the live owner's role and resource grants. A particular article must match every supplied selector. Hidden field projection and editable field rules use the current role and active schema. Current grant changes invalidate older credentials through the owner's credential version, including custom-role capability changes affecting holders.

History lists use an optional positive before revision and limit from 1 to 100 (default 20). They return native summaries newest first and an exclusive next cursor. Detail decodes the retained schema and applies today's live private field permissions. Responses remain private, no-store and carry no current-draft ETag; HEAD returns no body. Missing revisions and buffered results pass the same final authority fence. History grants no revision restore, private-media delivery or referenced-article read operation.

Single-session logout does not revoke an independent integration key. Recovery-address changes and adding a federation login do not automatically revoke keys either. Explicit key revocation, relevant credential-generation changes, expiry and restore disarming do. Always revoke a suspected exposed key directly.

Read, save and buffered response release recheck native authority, key revision/verifier, exact scope, current grant, active schema and restore epoch. Native CAS remains authoritative: a successful save returns the committed revision's receipt; an authorized stale save receives 412 and the current version. Revoked or invalid credentials do not receive draft bodies or current ETags on error or HEAD.

Keys cannot select a new private-media version merely because the owner is a site operator. Retained unchanged references preserve the existing native draft rules. New article and reusable-section references are constrained by the key's locale/article/type selectors as applicable; a type-scoped key therefore cannot add cross-type reusable-section references. No private-media read or picker operation is granted by this first slice.

## Exact site analytics authority

Select each operation explicitly, with no locale, type or article selector. A selector is rejected for a whole-site operation, including a policy mixing article and site permissions. Selecting `article`, `save`, `history` or an article preset grants no site statistics.

| Permission / MCP tool | HTTP route | Live owner requirement |
| --- | --- | --- |
| `getAnalyticsSummary` | GET /api/v1/analytics/summary | Site analytics reader |
| `getAnalyticsOverview` | GET /api/v1/analytics/overview | Site analytics reader |
| `listAnalyticsArticles` | GET /api/v1/analytics/articles | Site analytics reader |
| `getAnalyticsArticle` | GET /api/v1/analytics/articles/{id} | Site analytics reader |
| `listAnalyticsListings` | GET /api/v1/analytics/listings | Site analytics reader |
| `listAnalyticsReferrers` | GET /api/v1/analytics/referrers | Site analytics reader |
| `listAnalyticsSearches` | GET /api/v1/analytics/searches | Site analytics reader |
| `getAnalyticsNotFound` | GET /api/v1/analytics/not-found | Site analytics reader |
| `getAnalyticsSettings` | GET /api/v1/analytics/settings | Site operator |
| `setAnalyticsSettings` | PUT /api/v1/analytics/settings | Site operator |
| `exportAnalytics` | GET /api/v1/analytics/export.csv | Site analytics reader |

A site analytics reader is a site-wide operator, editor or publisher, or a site-wide custom role with draft-read plus edit or publish permission. Locale/article scoped accounts, translators and generic draft readers do not qualify. Settings read, settings write and export are independent choices; an operator owner does not implicitly lend those operations to a key. The 404 report's redirect-management hint is available only to an operator Desk session.

Reports keep the native site-day ranges, pagination, search-term threshold and current article descriptions. Reads observe live counters across separate queries, so they are not immutable snapshots. Native authority is checked before reading and again before releasing bounded JSON or a missing-target response. Responses are private, no-store; HEAD returns no body. Settings PUT retains the strong If-Match CAS contract and returns 409 with the current ETag after an authorized stale write. If response authority fails after a committed save, reload before retrying.

CSV export is generated and authorized before response headers, with at most 100000 data rows and 16 MiB of CSV. Narrow the date range when that ceiling is exceeded. Spreadsheet formula escaping and native row order are preserved. Article translation-group reports accept at most 1024 items, and encoded JSON responses are bounded to 32 MiB.

Exact policies contain at most 1024 supported IDs, each at most 128 bytes, with no wildcard or future operations. The session-only GET /api/v1/session/integration-keys/operations returns current operation eligibility and exact convenience presets. Selecting a preset captures its listed IDs; later additions do not expand an existing key.

## Exact discussion authority

These six version-1 permissions reuse the existing native paths. Each operation is an independent choice; `article`, `save` and `history` do not imply discussion access.

| Operation | Native HTTP route | Current owner authority |
| --- | --- | --- |
| `listDiscussion` | GET /api/v1/content/{id}/discussion | Draft read and discussion moderation on the actual edition |
| `getDiscussionPolicy` | GET /api/v1/content/{id}/discussion/policy | Same actual edition authority |
| `setDiscussionPolicy` | PUT /api/v1/content/{id}/discussion/policy | Same actual edition authority |
| `moderateDiscussion` | PUT /api/v1/content/{id}/discussion/{comment} | Same actual edition authority |
| `getDiscussionSettings` | GET /api/v1/site/discussion | Site-wide operator |
| `setDiscussionSettings` | PUT /api/v1/site/discussion | Site-wide operator |

The four edition operations have `scope_kind: article` and `binding_kind: per_call`. They resolve the real current content, locale and type on every call and intersect the owner's current draft-read/moderation rights with the key's explicit locale/type/content selectors. A scoped moderator may delegate only reachable editions. The two site settings operations cannot use editorial selectors and remain operator-only. General operation eligibility is not target authority.

`listDiscussion` preserves the native private administration projection and newest-first cursor paging: `status`, `limit` (1 to 100, default 20), and `after`. Duplicate known parameters and noncanonical cursors are rejected. Existing unknown HTTP query parameters remain ignored. Author contact/IP data, import identifiers and credential data are excluded. Editorial review comments are a separate workflow.

Policy changes and moderation use the current strong If-Match ETag and return 412 when stale. Site rate settings retain their own CAS and return 409 when stale. Policy saves retain their native import override and native audits. Moderation accepts only `approved`, `pending`, `spam` and `trash`; `post_trashed` is a readable internal status, never a requested transition. **Approving a comment can make it public when its parent content is eligible.** This permission does not grant article publication or visitor submission.

Reads fence the issuing credential, owner rights and real target before private delivery. Mutations retain those locks through the native CAS, native audit and final credential expiry check; OAuth uses the earlier grant/session expiry. Revocation, reduction, demotion, restore or a trashed parent prevents later release. A committed write whose safe reply cannot be released reports an unknown outcome: reload before retrying. Existing trusted local storage entry points remain explicit and are never inferred from missing web credentials. No additional schema migration is required beyond exact operation storage introduced for analytics.

## Exact General settings authority

Two version-1 permissions share the native `GET` and `PUT /api/v1/site/general` paths: `getGeneralSettings` and `setGeneralSettings`. Both require the owner's current site-wide operator grant. Each is an independent exact choice; earlier keys and frozen requests gain neither permission. Global locale/type/article selectors are invalid for these site operations.

Personal keys receive only `{version,time_zone,date_format,time_format,week_start}`. The administration email is omitted entirely. Machine PUT accepts the four date-convention fields, requires the current strong `If-Match` ETag and rejects any `admin_email` member, including null or an empty string. It preserves the current stored administration email inside the same locked version check and write. Desk cookie sessions retain their existing full General settings representation and email control.

Native validation, no-op version behavior and public cache invalidation remain shared. Stale writes return 412 with the current ETag after an authority fence, without settings or email data. Issuing credential, current operator rights, restore epoch and expiry are checked through commit and private response release. If a committed reply cannot be safely released, the outcome is unknown: read the settings before retrying. The existing exact-operation schema supports these permissions without another migration.

## Exact Reading settings authority

`getReadingSettings` and `setReadingSettings` are independent version-1 permissions on `GET` and `PUT /api/v1/site/reading`. Both require a current site-wide operator. The configured publication host is supplied by the server; keys cannot choose another host or site in the request. Global locale/type/article selectors are invalid for these whole-site operations. Existing exact policies and frozen requests gain neither permission. Target discovery uses the independent `listReadingTargets` permission.

The native DTO contains `version`, `default_locale`, `locales`, `posts_per_page`, `feed_items` and `feed_content`. Locale entries can select a homepage and separate posts page and include public `site_title` and `tagline`. Reading settings have no administration-email member. PUT requires the native strong `If-Match` ETag, `default_locale` and the replacement `locales` array. Omitting `content_id` selects that locale's archive; omitting a retained locale's posts-page or branding fields preserves them. `posts_page_id: null` clears that assignment and an empty branding string clears that text. Omitted feed and page-size settings retain their current values.

Optional values are resolved against the locked current settings inside the same native CAS transaction. Native limits, canonical locale rules, public host/locale target validation, no-op versions and cache invalidation remain shared. Newly selected posts pages must be public `core/page` identities and differ from the homepage. Input is limited to 192 KiB. Stale writes return 409 with the authorized current ETag; a committed write whose reply cannot be safely released has an unknown outcome. Reads and writes retain the existing credential, operator, expiry, revocation and restore fences. No additional schema migration is required.

## Exact Reading target discovery authority

`listReadingTargets` is a separate version-1 read permission on `GET /api/v1/site/reading/targets`. It requires the owner's current site-wide operator grant and accepts no global editorial selector. Existing Reading read/write permissions and frozen policies do not imply target discovery. The publication host is fixed by serving configuration.

Supply a canonical `locale`. Optional `q` searches the published revision using the native search rules; an empty query is allowed. `kind=posts-page` restricts results to exact `core/page` identities. `content_id` hydrates a known current selection and cannot combine with `q` or `after`, even when `q` is empty. Otherwise continue in ascending content-ID order with the returned `next` UUID as `after`. `limit` defaults to 50; positive values above 100 are clamped to 100. Unknown, duplicate, malformed or unsupported parameters are rejected with the existing native problem categories.

The typed response is `{items:[{content_id,title,path}],next?}`. Only current public, untrashed publications on the configured host in the requested locale appear. Private, wrong-host, wrong-locale and draft-only editions are absent; unpublished draft edits do not replace published titles or search terms. A response selects at most 100 items plus one lookahead and is bounded to 1 MiB of encoded JSON, with no partial oversized result. It contains no administration-email or credential fields. Private no-store responses, including HEAD, retain the current credential, operator and restore release fences. No schema migration is required.

## Exact Search settings authority

`getSearchSettings` and `setSearchSettings` are independent version-1 site settings
permissions on `GET`/`HEAD` and `PUT /api/v1/site/search`. Both require the owner's
current site-wide operator rights and reject global locale, type or article
selectors. Existing permissions and frozen pending requests do not expand.

The read and successful write return the same native DTO as Desk: desired policy,
version, provisioned profile fingerprint/model/dimensions, effective mode, reason
and current language-index readiness. Readiness checks do not invoke the embedding
model and do not prove inference-provider health. Deployment origins, credentials,
database details and administration email have no delegated input or output fields.

Writes accept native `mode` (`runtime`, `keyword` or `hybrid`) and `profile_id`,
with the strong current `If-Match` version and the native 1 KiB JSON input bound.
Hybrid requires the exact profile fingerprint provisioned on this server. Missing
or changed runtimes retain the saved approval and use the native keyword fallback;
these operations cannot configure providers, install models or rebuild indexes.
The serving configuration fixes the publication host and runtime. Native no-op
versions, 412 `stale` conflicts with the authorized current ETag and 422
`profile_unavailable` failures remain unchanged.

Issuing credential, current operator rights, profile approval, host-bound CAS and
commit-time expiry are checked together. Replies are bounded to 16 KiB and fenced
again before release, including after revocation or restore. A committed write
whose reply cannot be released has an unknown outcome; read before retrying. No
schema migration is required.

## Exact editorial collection discovery authority

`listArticles` and `listArticleFilters` are independent version-1 read permissions on `GET /api/v1/content` and `GET /api/v1/content/filters`. They use `scope_kind: editorial` and `binding_kind: per_call`. An owner must still have current draft-read rights. The live owner's locale/article restrictions intersect the key's locale, exact type UUID and article selectors before item selection, pagination, totals, status counts and filter choices. A friendly `type_key` request filter cannot replace or broaden an exact type selector. Existing `article`, `save`, `history`, site settings and selected-article MCP grants gain neither permission.

The native list modes remain available. The default uses content-ID keyset order with `after`, `limit`, optional draft search `q`, `type_key` and `locale`; `state=trash` and `state=redirect-destinations` retain their native publication-right checks. Supplying `page` selects the Desk's numbered mode with `per_page`, status/author/category/month filters and native title/date/author ordering. Numbered and keyset pagination cannot be mixed. The native typed row representations, categories, translation metadata and error categories remain intact. Filters return the native scoped counts and author/month/locale/category choices; Mine uses the real issuing account, including the consenting OAuth actor.

These read permissions grant no creation, draft save, publication, scheduling, trash, restore or credential management. Results are current reads, not immutable exports. Final private response release rechecks the exact issuing credential, owner rights, selectors, expiry and restore state. Rows are limited by native pagination; retained child metadata and encoded JSON are bounded to 8 MiB. An oversized response fails as a whole with 503 and no silent metadata truncation; narrow the filters or page size. No schema migration is required.

## Translation discovery

`listTranslations` is an independent version-1 per-call read on `GET /api/v1/content/{id}/translations`. It requires the owner's current draft-read access to the source article, intersected with every key locale, exact type and article restriction. A source outside that scope is unavailable. An article-scoped key or account does not see sibling identities; a locale restriction also limits the returned siblings. Existing `article`, `save`, `history` and selected-article MCP grants do not grant this operation.

The native UUID cursor and page size rules apply, with at most 100 returned summaries. This read exposes no draft body and grants no translation creation or publication. Private no-store output is bounded and rechecks current credential, owner, source identity, expiry and restore state before release.

## Transport and requests

Send Authorization: Bearer <credential> without a browser Origin header or a Desk session cookie. Ambiguous cookie-plus-key requests and every Origin-bearing key request are refused. The configured admin origin must be HTTPS, with the existing explicit localhost or loopback HTTP development exception. Reverse-proxy TLS is supported through the configured origin rather than the backend socket's TLS state. An insecure nonloopback Desk still works with its normal sessions, but key creation, rotation and use are unavailable; metadata, reduction and revocation remain available.

Use the existing article JSON representation and strong If-Match header for PUT. Caller-supplied identity headers, role names and operation-catalog labels are not credentials. Request size, field validation, layout rules and native version checks remain in force.

Each API instance admits four concurrent key operations and 32 waiting requests, with a 30-second request deadline. Process-local bounded rate limiters allow 120 requests per candidate key per minute and 1,200 per API instance per minute. These rate limits are not a cluster-wide quota. Durable issuance quotas are separate.

## Audit, maintenance and restore

Key-specific events contain closed metadata: bare site/key/actor/owner identities, action, operation, outcome, version, target, correlation and time. They do not contain secrets, verifiers, key labels, article bodies or raw request/error details. Lifecycle and request events have separate fixed pools of 2,000 and 8,000 rows per site, so request flooding cannot evict lifecycle history. Each pool removes expired events in bounded batches and evicts its oldest rows when full; saturated drop counters record capacity evictions. Ninety-day history is a retention ceiling targeted by bounded recurring worker maintenance and activity cleanup, not a minimum guaranteed retention under pool pressure. This slice does not provide a Desk event-history viewer.

A prepared read/operation, committed save/operation and authorized response release are distinct event outcomes. Release authorization records the immediate native fence, not proof that a remote client received network bytes. Last-used time is observational, updated at most about once per minute after response output, and conditional on the same live key revision. It cannot extend lifetime or reactivate a rotated/revoked key.

Native backup verification checks bounded key, allowlist, admission and event pages before credentials are scrubbed. Past key metadata (created, updated, revoked and last-used) and event times must fit the portable UTC year range 1000–9999 and cannot exceed the verification host clock by more than five minutes. Malformed restored times are rejected without rewriting them; ordinary future expiry remains permitted within the key lifetime. Restore explicitly clears copied verifiers for every retained site and uses the fresh global restore epoch; a separately configured secondary site is not exempt. Copied keys remain disarmed even when account credential versions happen to match. Account erasure clears key labels and verifiers while retaining bare identity receipts. Restoring old credential material is not a supported way to reactivate a key: sign in with a fresh session and issue a new key after restore verification.

## Media library reads

`listMedia` and `listMediaVersions` independently delegate the native private media metadata lists at `GET /api/v1/media/files` and `GET /api/v1/media/files/{id}/versions`. Each requires its exact permission and the owner's current unrestricted site-wide operator grant. A global locale, type or article selector is not valid for either site operation. Existing keys do not gain these permissions automatically. Native filters and a maximum page size of 100 apply; the result contains metadata, not file bytes. Responses are private, no-store and recheck authority before release.

## Lifecycle HTTP routes

- GET /api/v1/session/integration-keys/operations: current exact operation choices and presets.
- GET /api/v1/session/integration-keys: owner metadata and fixed limits.
- POST /api/v1/session/integration-keys: create an owner key with name, operations, scope and expires_at.
- PUT /api/v1/session/integration-keys/{key}/policy: reduce the complete policy.
- POST /api/v1/session/integration-keys/{key}/rotate: atomically rotate, with an empty JSON object.
- DELETE /api/v1/session/integration-keys/{key}: revoke an owner key.
- GET /api/v1/users/{id}/integration-keys: operator metadata inspection.
- DELETE /api/v1/users/{id}/integration-keys/{key}: operator revocation.

These lifecycle and operation-choice routes require Desk sessions and never accept integration keys. Lists use bounded UUID keyset pagination (after and limit, maximum 100). The OpenAPI document preserves the existing cookie and external-editorial bearer schemes while adding the personal integration bearer alternative only to explicitly implemented article/history, analytics, discussion, General date-convention, Reading settings, Search settings, media metadata and editorial collection adapters. Other core admin domains keep their existing credential paths.


## Navigation menu operations

`listNavigationMenus`, `getNavigationMenu` and `saveNavigationMenu` are separate exact operations on the native locale menu routes. Each requires the owner's current unrestricted site-wide operator grant; editorial selectors are not valid on these whole-site permissions. The locale and menu key are per-call inputs, within the serving site. Existing keys do not acquire new operations automatically.

List pages use the native key cursor and a maximum of 100 results. A valid unsaved menu has version zero. Save requires its current strong `If-Match`, accepts the native bounded menu tree and optional name, and retains same-site and same-locale target validation, audit and invalidation. Reads and save receipts are private and fenced before release. A save whose response is withheld may have committed; reload before retrying. An unacknowledged commit or rollback also returns an explicit unknown outcome and is never replayed internally; confirmed validation, authorization and expiry rollback failures retain their native result. Delete and location assignments are separate Desk-only operations.


## Creating unpublished drafts

`createDraft` is an independent version-1 write permission for `POST /api/v1/content`. It creates a new localized identity and its first immutable draft revision. It grants no article read, save, list, publication, translation or lifecycle operation. Existing keys gain nothing automatically. An owner scoped to one existing article, or a key with an article selector, cannot create new identities. Optional locale and exact type selectors constrain both creation and new references; the owner's current locale and field rights still apply.

Send the native `CreateDraft` object: `type_id`, `locale`, `title`, `slug`, `body`, and optional `values`, `term_ids`, `layout_key`, `featured_image_version_id` and `module_overrides`. The type belongs to the authenticated site; omitting it does not choose a default. Caller-chosen identity, owner, editor, translation group, site, role and publishing members are rejected. Native JSON and field-volume limits, custom schema field write rules, taxonomy, module overrides, reference validation and active-theme layout validation remain shared. Native Desk operators keep their private-media selection ability. Delegated creation follows delegated draft-save policy: the owner's operator role does not itself permit selecting a new private-media version.

Success returns HTTP 201 with `Location`, the strong version ETag and the native Article receipt, projected through current field visibility. The issuing credential, current owner grant, active schema and restore epoch remain locked through insertion and commit-time expiry. OAuth uses the earlier grant/session deadline. Before private no-store delivery, the same authority, schema and actual new identity/type/locale are checked again. Revocation, grant reduction, demotion, restore or trashing the new identity blocks its receipt.

Creation has no idempotency token and no safe general replay. Each successful call creates another identity. Only known rolled-back database conflicts can be retried internally. A lost connection at commit or a rejected post-commit receipt leaves an unknown outcome: inspect the article list before creating again. No publication is performed, and no schema migration is needed for this exact permission.


## Exact type and schema discovery

`listTypes`, `typeSchema` and `listEditorialModuleFields` are independent read permissions on the native type list, type schema and module-field routes. Type list and schema require the owner's current draft-read authority; module-field discovery also requires current edit authority. The owner's locale and article limits intersect the key's exact type, locale and article selectors before type selection and pagination. A selected article restricts discovery to its own active type. Existing grants do not gain these operations automatically.

The schema response retains the native role projection: hidden fields and confidential conditions are omitted, and pending definitions with hidden fields are suppressed. Operators retain their native definition visibility. Module-field results contain enabled field IDs and labels, not values. Their final release also checks the exact compiled declarations, package identity and activation generation, including disable/re-enable changes. Results are bounded, private and no-store. Final release checks the issuing credential, role, selected article identity and schema policy, including expiry and restore state. These operations cannot edit types, fields, settings or module configuration.

## Publication operations

`publish` and `unpublish` are separate exact write permissions for the native article publication route. Each call requires the owner's current draft-read and publication rights, intersected with any key locale, type and article selectors. Existing keys acquire neither permission automatically. Send the current strong `If-Match`; publish uses the native revision, path and public or private visibility fields. The same native review, section approval, route, audit and invalidation rules apply.

The issuing key and current article scope are checked through the transaction and before releasing its field-projected receipt or data-dependent error. An unacknowledged commit or a withheld receipt returns `outcome-unknown`: check the article before trying again. Neither operation grants password management or changes any publication settings.


## Navigation locations and deletion

`getNavigationLocations`, `assignNavigationLocations` and `deleteNavigationMenu` are independent version-1 site operations. Each requires the owner's current unrestricted site-wide operator grant. Locale, content-type and article key selectors cannot scope these permissions. Reading locations does not grant assignment, menu reading, deletion or theme activation.

GET/PUT `/api/v1/navigation-locations/{locale}` share the native typed location view: canonical locale, current immutable theme reference (or null), optional `theme_unavailable`, and location/label/menu-key/template/declared metadata. Built-in `primary` appears first, then declared locations and retained assignments the active theme does not declare. Missing repository or unreadable active release retains native fallback behavior. No theme paths or deployment configuration are returned.

PUT accepts `{assignments:[{location,menu_key}]}` within 32 KiB and at most 64 unique location keys. It partially changes only named locations; an empty menu key clears an assignment, and an empty array changes none. Target menus must be saved in the same site and locale. Undeclared locations remain valid. **Assignments have no ETag/CAS precondition: the native last-write-wins behavior applies.** Changed location generations invalidate public navigation. Theme selection, immutable-release availability/fallback state and live authority are rechecked before returning the assembled view, which is bounded to 4 MiB. An unacknowledged commit or withheld post-commit response has an unknown outcome; read before retrying.

DELETE `/api/v1/navigation/{locale}/{key}` requires the current strong menu `If-Match`. Missing menus return 404 `navigation-menu`, missing preconditions 428 and stale versions 412 with the fenced current ETag. Success is 204 without a body. Native deletion invalidates the menu and assigned locations before cascading its reverse references and assignments. A real-account audit tombstone remains; a later recreated key continues the audited versions. Issuing authority, current operator rights, restore epoch and expiry remain locked through the transaction; final output is fenced. Unknown outcomes are never automatically replayed. No schema migration is required.

## Publication schedules

`getSchedule`, `schedule` and `cancelSchedule` are independent exact permissions for a target article. The owner must currently be able to read and publish it, and credential locale, type and article selectors apply. Read returns the current native schedule. Scheduling requires a strong article version and the expected schedule generation; cancellation uses only the expected schedule generation. The native revision approval, edition, time zone, action and publication-window rules apply. Existing credentials do not gain these permissions automatically.

A committed schedule retains the real owner's identity. At its due time the worker rechecks that owner's publication grant; later expiry or revocation of the key or delegated connection does not itself cancel the schedule. A lost commit acknowledgement or withheld write receipt means the schedule may have changed; read it before retrying.

## Exact SEO read authority

Four independent version-1 operations share native SEO reads with Desk sessions:

| Operation / MCP tool | HTTP route | Current owner requirement |
| --- | --- | --- |
| `listEditorialSEODrafts` | GET /api/v1/seo/drafts | Draft read and edit in the intersected editorial scope |
| `getSEOOverview` | GET /api/v1/seo/overview | Draft read and edit in the intersected editorial scope |
| `getArticleSEOFocus` | GET /api/v1/content/{id}/seo-focus | Draft read on the actual current article |
| `getSiteSEOSettings` | GET /api/v1/site/seo | Site-wide operator, without key selectors |

Draft listings and overview intersect current owner restrictions with the key's optional locale, exact type UUID and article selectors before pages or totals. Quality finding counts additionally retain the native owner's quality eligibility. Focus phrases are private editorial metadata; the article must remain a nontrashed draft outside reusable sections. Site defaults include native public metadata, verification codes, robots rules and per-type defaults. Administration email is excluded. These permissions grant no SEO write, publication or private-media delivery. Existing selected-article grants and keys receive no new operation automatically.

Draft queries accept only single nonempty `after`, `limit`, `locale` and `type` values; `type` is the native content type key. The native limit defaults to 50 and caps at 100. MCP uses these same named optional fields; focus requires canonical `content_id`. Other SEO tools take an empty object. API-key focus paths require a canonical UUID; API-key overview, focus and settings reject queries. Historical Desk focus/settings query acceptance is unchanged.

Responses are private, no-store, with empty HEAD bodies; focus and site defaults retain their native strong ETags. MCP focus and settings return `{data, etag}`; the list and overview return the native JSON directly. The overview reads live data with the native 5000-draft ceiling and `complete` flag, rather than an immutable snapshot. Whole encoded responses are capped at 2 MiB for a draft page, 64 KiB for overview, 320 KiB for focus and 2 MiB for site defaults. Site defaults allow room for JSON escaping of all 256 per-type entries; the native settings request limit stays 512 KiB and the CLI file limit stays 16 KiB. Oversized output fails as a whole. Credentials, live owner rights, exact operation consent, restore epoch, active schemas and applicable target state are rechecked before buffered data or data-derived errors are released.


## Article editorial reviews

`listArticleEditorialReviews`, `listEligibleEditorialReviewers`, `requestEditorialReview` and `decideEditorialReview` are independent version-1 article permissions. All require current draft-read rights, intersected with credential locale, type and article selectors. Reviewer discovery and requests additionally require edit rights; decisions require publication rights and native reviewer eligibility. None grants publication, comments or the site-wide review queue.

GET `/api/v1/content/{id}/reviews` retains revision-descending history and its review-ID continuation cursor; GET `/api/v1/content/{id}/reviewers` returns only eligible IDs and usernames in user-ID order. Both accept only `after` and `limit` (native default 50, capped at 100). The `can_decide` and `can_comment` flags describe the current user's native eligibility; they never grant an unapproved operation.

POST `/api/v1/content/{id}/reviews` accepts `revision`, optional `reviewer_id` and `note`, with the strong **article** `If-Match`. Success is 201 with the new review's ETag. A request pins the current immutable draft without advancing the article version; only one request exists per revision. It transactionally queues the native notification for the assignee or up to 20 eligible reviewers when mail notifications are configured. It never sends email in the request handler.

POST `/api/v1/content/{id}/reviews/{revision}/decision` accepts `decision` (`approved` or `changes_requested`) and optional `note`, using the strong **review** `If-Match`. Changes requested needs a nonblank note. The actual key owner or consenting OAuth user must be an eligible publisher distinct from both the requester and article owner; an assigned review can be decided only by its assignee. Pending version 1 becomes a terminal version 2 once; there is no withdraw, revoke, reassign or reopen operation. A superseded draft cannot be decided. Approval never publishes an article; existing publication and scheduling gates remain unchanged.

Notes retain the native 4,000 UTF-8 byte limit and JSON bodies the 25,024 byte ceiling. Typed responses are bounded to 2 MiB without truncation. Issuing credentials, current grants, target ownership and relevant review/assignee state are checked through commit and before output, ETags, data-dependent errors or size errors. Unknown commits and withheld committed receipts return `outcome-unknown`; inspect current review state before another write. Request uniqueness and decision CAS do not supply a replay receipt. No migration is required.

## Exact SEO mutation authority

Three independent version-1 write permissions reuse native SEO mutations:

| Operation / MCP tool | HTTP route | Current owner requirement |
| --- | --- | --- |
| `saveEditorialSEO` | PATCH /api/v1/content/{id}/seo | Draft read and edit on the actual article |
| `setArticleSEOFocus` | PUT /api/v1/content/{id}/seo-focus | Draft read and edit on the actual article |
| `setSiteSEOSettings` | PUT /api/v1/site/seo | Site-wide operator, without editorial selectors |

Article mutations intersect the current owner's rights with optional key locale, exact type UUID and article selectors. Their target must remain an active, nontrashed draft outside reusable sections. These choices are independent of article save, publication and SEO reads; existing credentials gain nothing automatically. Delegated callers cannot supply an actor, owner, site, administration email or deployment configuration. MCP requires a canonical `content_id` for article operations and a strong `if_match` ETag. The patch is supplied in `patch`, site defaults in `settings`; focus uses `phrases` and optional `related`.

Draft SEO PATCH accepts the native eight optional scalar fields within 8 KiB. It requires the current draft ETag (version at least 1), preserves omitted overrides and clears an override with an empty string or false. A changed patch creates one draft revision while retaining unrelated body bytes, hidden field values, retained schema, media/reference claims, terms and module data. It does not publish. No-op patches create no revision. A stale version returns 412 with the current SEO projection and ETag.

Focus PUT accepts the native 320 KiB object: at most six primary phrases, 32 related groups of at most six phrases each, and 256 UTF-8 bytes per phrase. Omitted `related` preserves existing groups; `related: []` clears them. This private resource has its own ETag, starting at zero. It changes no draft revision or article publication state; native audits record the actual consenting actor. A stale version returns 412 and current private focus. No-op focus saves retain their version.

Site settings PUT replaces the complete native object within 512 KiB, starting at ETag zero. Native normalization, newly selected public-image validation, noindex mirroring and cross-process settings invalidation remain authoritative. **Changing site defaults immediately affects existing public SEO metadata, robots rules and sitemap behavior.** It publishes no article. A stale save returns 409 with the current ETag and no settings body; no-op saves retain their version and dependency generation. The CLI file ceiling remains 16 KiB.

Successful responses retain native JSON and ETags; MCP returns `{data, etag}`. Article conflicts also return current `data` with `conflict: true`; site conflicts return only `conflict` and `etag`. Encoded receipts are bounded to 32 KiB for draft SEO, 320 KiB for private focus and 2 MiB for site settings. Current credential, operation, owner, schema, target, expiry and restore authority fence both results and data-derived errors. Key last-use recording is best effort only after HTTP success.

Mutation transactions retain native revision, audit, quality queue, search projection and settings-dependency work. COMMIT acknowledgement failures and uncertain rollbacks are never replayed internally. A 503 or MCP outcome `unknown` can follow a committed write or a failed final receipt authorization; it returns no current data or ETag. Reload the appropriate resource successfully before deciding whether to retry with its current ETag.

## Review queue and contextual comments

`listEditorialReviews` is an independent editorial read on GET `/api/v1/reviews`. It retains native `after`, `limit`, `locale`, `pending` and `assigned_to_me` filters, default 50/cap 100, and ascending review-ID ordering even when account or key selectors restrict the queue to one article. Locale/type/article restrictions intersect before pagination. Pending means the current pending revision; assigned-to-me means an explicit assignment to the real consenting user, excluding unassigned reviews. Every retained row, its source article and native eligibility flags are rechecked before release. This permission grants neither article history, comments nor decisions.

`listEditorialReviewComments` and `appendEditorialReviewComment` independently bind GET/POST `/api/v1/content/{id}/reviews/{revision}/comments` to one existing review. Reads need draft-read authority and use ascending comment-ID pagination. Append needs draft read plus edit permission or native reviewer eligibility. Owners and requesters with edit rights may comment; historical and decided reviews remain eligible under the same native rules. Comments do not advance article/review versions, publish, invalidate public content or enqueue notifications.

POST accepts `request_id` and a nonblank `body` of at most 4,000 UTF-8 bytes within the native 25,024-byte JSON ceiling. There is no CAS or ETag. Both a new append and an identical accepted retry return 201. Request IDs are unique across the site: another review, actor or body conflicts rather than returning somebody else's receipt. Every retry rechecks current credentials, target scope and comment eligibility. An uncertain commit or withheld committed response returns `outcome-unknown`; retry only with the **same request ID, target review and body**. Unknown commits never replay internally.

The three operations require separate exact consent and preserve native no-store typed pages/receipts. Replies are bounded to 2 MiB without truncation; credential, current source/review/comment, restore and expiry proofs run before output, data-dependent errors or size failures. No migration or new MCP admission gate is required.


## Reversible article Trash operations

`trashArticle` and `restoreTrashedArticle` are independent version-1 article writes for PUT and DELETE `/api/v1/content/{id}/trash`. Each requires the owner's current draft-read and publication rights, intersected with any locale, type and article selectors. These exact permissions grant no publish, schedule, purge or other lifecycle operation. Legacy selected-article MCP grants acquire neither operation automatically.

Send the current strong article `If-Match`. Both routes retain their native ignored-body/query behavior and return HTTP 200, the new ETag and the role-projected retained Article. Missing preconditions return 428; stale versions return 412 with a fenced current ETag. Repeating the same state with its current version conflicts with 409. An account without publication rights receives 403 for an active article and 404 for a trashed one; other out-of-scope targets are also concealed.

Trash withdraws current publication and routes, cancels pending schedule work, deletes preview grants, records the native audit/withdrawal event and advances article version and publication generation. Restore keeps the draft and immutable revisions, advances version/generation, records the restoration audit and queues native content-quality work. It never republishes, reactivates schedules or restores preview links. Native field visibility, news dates and public invalidation remain shared. Purge is unavailable through these operations.

The schedule lock precedes credential/grant, active-schema and item locks. Mutations acquire an exclusive item lock initially; current permission, key/OAuth revocation, restore epoch and the earlier OAuth grant/session expiry remain protected through commit. Authority and exact receipt state are fenced before private no-store delivery, errors, ETags, encoding or size failures. If a first schedule appears after an initial miss, only a confirmed rollback permits one fresh transaction in the same lock order. An uncertain commit/rollback or withheld committed receipt returns `outcome-unknown`; reload current state and use its current version before another command. There is no replay token, and uncertain commits never replay internally. No schema migration is required.

## Current-source translation creation

`createTranslation` is an independent exact `admin:write` operation for `POST /api/v1/content/{id}/translations` and the same-named MCP tool. Delegated creation supports the current source draft only: required `source_revision` must equal the source draft revision at commit, independently of the source version in HTTP `If-Match` or MCP `expected_version`. Retained-source creation remains native Desk/CLI functionality and deferred delegated work. Adding selected-article `history` consent does not widen this operation.

The live account needs source draft read and destination create/read rights. Locale- or article-restricted accounts cannot create another locale identity. Integration key issuance rejects locale and article selectors for this operation; exact type restrictions remain supported and apply to source, destination and article pickers. The operation creates one unpublished identity in the source translation group; an occupied destination locale, including Trash, conflicts. It never restores, overwrites, publishes or adopts a newer shared edition.

Supply the native title, slug, body, translated values, terms, cover and optional module overrides. The server copies permitted current-source `copy_once`/`shared` field values and source layout. Source body/title, terms, featured image and module overrides are not inherited. Hidden or edit-restricted seed fields and unavailable picker references reject the whole delegated creation. Copied media counts as selection for the new identity: private media cannot be selected by delegated credentials, including operator-owned credentials. Native Desk/CLI intentional inheritance behavior remains unchanged. No caller-selected site, destination identity, owner, editor, layout or translation group is accepted.

The argument ceiling is `MaxFieldsDocumentBytes + MaxJSONBytes + 1 MiB`, matching native creation; MCP framing adds 64 KiB and shares the native-document slot with other native-size operations. The encoded private Article receipt uses the existing `MaxFieldsDocumentBytes + 6*MaxJSONBytes + 1 MiB` ceiling and fails whole, without truncation. Current credential/owner rights, revocation, expiry, restore epoch, active schema and both identities are rechecked before success or error release. No automatic retry follows an unknown COMMIT outcome; inspect readable translations with a separately authorized read before creating again.

`listTaxonomyTerms` grants read-only access to term labels in a requested canonical locale. Current draft-read rights and any key locale restriction apply. Type and article restrictions cannot be combined with this permission because terms are shared by locale. Site-wide published counts (`counts=1` in HTTP or `counts: true` in MCP) require an unrestricted site-wide operator; other actors must omit counts. This permission does not grant taxonomy changes.


## Restore a retained revision as a draft

`restoreRevision` is an independent version-1 `admin:write` operation. HTTP uses `POST /api/v1/content/{id}/revisions/{revision}/restore` with the current strong article `If-Match`. The MCP tool accepts only `content_id`, a positive retained `revision`, and the strong current item `expected_version`. The native HTTP route ignores bodies and query input; neither can supply content overrides. Existing `article`, `save`, `history`, Trash or translation consent never implies restoration. This operation grants no separate history listing, draft-read endpoint, publishing or media delivery permission.

The actual consenting actor needs current draft-read and edit rights for the item. Account and key locale, article and exact type restrictions intersect that target on every call. The server appends one new unpublished draft revision and advances the current item version. Existing publication pointers, publication generation and schedules remain unchanged; restoring a revision never makes it public or restores an item from Trash.

Restoration shares native same-item replay rules. It restores retained body, title, slug, layout, editable custom values, terms, module overrides and attribution against today's schema. Current protected fields remain current, and a shared edition is reused only when it still describes the restored values. Deleted localized terms are dropped and reported. Historical picker references and media remain retained selections, including references outside the editor's selection scope and media retracted from the editorial library. These immutable IDs do not grant readable referenced content, private media metadata or delivery. Reusable-section validation keeps its native current-scope rules. This retained same-item replay differs from creating a new translation identity, whose copied references/media are new selections.

Credential, current actor grant, recovery epoch, active schema and exclusive item CAS remain protected through the append transaction. The response is the bounded committed role-projected Article snapshot, never a later replacement read; live authority, schema, item and retained-source fences precede output and data-dependent errors. The native encoded Article ceiling remains `MaxFieldsDocumentBytes + 6*MaxJSONBytes + 1 MiB`. MCP arguments remain within 64 KiB and require no native-document admission slot. Unknown COMMIT or rollback outcomes are not replayed internally. If the write outcome or receipt is unavailable, reload the current draft through separately authorized read access before another restore.

Integration keys and delegated MCP can be granted `getConsentSettings`, `setConsentSettings`, `getConsentPolicies`, and `getConsentReceipts` separately. Each operation requires the owner's current site-wide operator grant; language, content type and article restrictions cannot be combined with these site operations. Reads include the same default-article theme-slot diagnostic as Desk. History returns at most 128 policy snapshots or 50 receipt summaries, subject to an 8 MiB encoded response bound. Writes require the current strong ETag, return the committed settings and policy, and never retry an uncertain commit; read the settings before retrying if the outcome is unknown. These permissions do not include administration email.

The separate `createTaxonomyTerm` and `updateTaxonomyTerm` grants require an unrestricted site-wide operator and reject locale, type, and article selectors. POST creates a term; PUT to its term ID updates one localization using `expected_state` with the current label, slug, description, and parent ID (use the all-zero UUID for a root term). Shared hierarchy changes affect every localization. Reload terms before retrying an uncertain write. The separate `deleteTaxonomyTerm` permission deletes a localization through multiple transactions: it can rewrite and republish articles and update schedules and menus. Supply the complete current snapshot. The result distinguishes complete, stale, in-use, partial and unknown outcomes and reports confirmed progress when authority still permits release. Inspect the term and affected articles before retrying a partial or unknown outcome.

## Measurement settings

Grant `getMeasurementSettings` and `setMeasurementSettings` independently for GET/HEAD and PUT `/api/v1/measurement/settings`. Both require an unrestricted current site operator and reject locale, type and article key selectors. PUT takes `enabled` and `measurement_id` with the current strong `If-Match`; it commits the GA4 destination and consent policy together. The response includes the saved version and the shared default-template slot diagnostic. Enabling measurement still requires visitor opt-in before analytics runs. A stale write returns 409 with a fenced current ETag. After 503 `outcome-unknown`, read current settings before considering another write. `admin_email` is excluded.

## Private media metadata reads

`listMediaMonths`, `getImageDescription`, `getMediaRights`, and `listMediaRightsHistory` are independent site-wide read permissions. The consenting account must remain an operator. Language, content-type and article restrictions cannot accompany these grants. Existing `listMedia` or `listMediaVersions` consent does not imply any of them.

HTTP uses `GET` or `HEAD` on `/api/v1/media/files/months`, `/api/v1/media/versions/{id}/description`, `/api/v1/media/versions/{id}/rights`, and `/api/v1/media/versions/{id}/rights/history`. The version ID identifies an immutable media version. Rights default to `territory=GLOBAL`; use an uppercase two-letter territory to select another record. History accepts `limit=1..100` and the returned positive revision as `before`. Follow `next` even when the byte budget returns fewer rows than the requested limit. Responses are private, uncacheable and bounded to 1 MiB; description and current-rights responses carry their revision as a strong ETag. Reads do not grant file delivery, publication or metadata edits.

```js
const response = await fetch(`${adminOrigin}/api/v1/media/versions/${versionId}/rights?territory=GLOBAL`, {
  headers: {Authorization: `Bearer ${integrationKey}`},
});
if (!response.ok) throw new Error(`Media rights request failed: ${response.status}`);
const rights = await response.json();
const currentETag = response.headers.get("ETag");
```

## Media metadata writes

`setImageDescription` and `saveMediaRights` are independent site-wide operator grants. PUT `/api/v1/media/versions/{id}/description` takes `description` (an empty string clears it); PUT `/api/v1/media/versions/{id}/rights` takes the native rights terms and optional `territory` query parameter, defaulting to GLOBAL. Both require the current strong metadata `If-Match`, initially `"0"`. MCP uses the same operation IDs with canonical `version_id`, strong `if_match`, and the native fields; rights territory is an optional argument. A stale HTTP write returns 412 with a fenced current ETag. Description whitespace/no-op, search terms, rights history, and UTC time semantics match Desk. Rights saves replace the complete terms: omitted text fields clear, omitted or null dates clear, and text fields require strings rather than null. Rights attribution uses the actual consenting actor. Locale, type and article credential restrictions are rejected. These grants never change media bytes, sharing, publication or download entitlements and do not imply a separate metadata read permission. Responses retain the bounded committed snapshot and recheck current authority and restore epoch before release. An unknown commit or post-commit receipt failure is never replayed; read current metadata through a separately authorized operation before retrying.

## Private form submission review

`listFormSubmissions` and `getFormSubmission` are independent read operations. The account needs its current native `forms.review` capability, including the normal baseline required by its role; the key does not need an article-read or draft-write grant. Account and key language restrictions intersect before pagination. A key may also restrict the submitted content type. Article-scoped accounts or keys cannot review receipts. Notification addresses and other form configuration are excluded from these responses; `admin_email` is not an operation or an accepted input.

Use `GET /api/v1/form-submissions?limit=50` and follow `next_cursor` as `after`. Page size is capped at 100. Read one receipt with `GET /api/v1/form-submissions/{form-key}/{submission-id}`; this route takes no query parameters. Detail uses the submitted field labels from the retained schema and applies today's field visibility to values. Integers are strings to preserve their full precision in JavaScript. Both routes support bodyless `HEAD`, use private no-store responses, and recheck the issuing credential, role, recovery epoch and relevant field policy before releasing data. The response ceiling is 4 MiB. A receipt's linked `content_id` grants no access to that draft. Draft promotion has its own write permission.

```js
const response = await fetch(`${adminOrigin}/api/v1/form-submissions?limit=25`, {
  headers: {Authorization: `Bearer ${integrationKey}`},
});
if (!response.ok) throw new Error(`Receipt listing failed: ${response.status}`);
const page = await response.json();
const next = page.next_cursor
  ? `${adminOrigin}/api/v1/form-submissions?limit=25&after=${encodeURIComponent(page.next_cursor)}`
  : null;
```

`setMediaTexts` separately grants an unrestricted site operator permission to replace a media version's alt text and caption for one content language using its current quoted revision. Both strings are required; an empty string clears that value. The locale is canonicalized and edits affect library defaults, not text already copied into article placements. After an uncertain outcome, inspect current texts in Desk before retrying. This grant does not include the native editor-readable `getMediaTexts` operation.

## Create a draft from a submission

Grant `createDraftFromFormSubmission` separately. The current account must retain both `forms.review` and `content.edit`, and its field editing permissions still apply. Language and submitted content type restrictions apply; article restrictions are not accepted. This operation creates an unpublished draft owned and edited by the actual authorizing account. It does not grant access to article reads, notification settings or `admin_email`.

POST `/api/v1/form-submissions/{form-key}/{submission-id}/draft` with JSON `title`, `slug`, and optional `locale`. A legacy receipt requires a locale for its first promotion. A linked replay may omit locale; when supplied, it must match the linked content. For newer receipts, locale must match the receipt. Desk sessions send their configured Origin; personal keys omit Origin. No query parameters are accepted.

The response contains only `content_id` (HTTP 201 for creation or 200 for the existing link). While the receipt link exists, an explicit repeat returns the linked content ID without changing its title, slug or values. The content may since have been published or trashed. Permanent purge clears the link, allowing a later promotion to create a new draft. Current compatible schema and field permissions are enforced before creation. Commits are never internally replayed when their outcome is uncertain. After HTTP 503 `outcome-unknown` or the equivalent MCP `outcome: unknown`, inspect the current receipt in Desk or using a separate read grant before retrying. If purge or restore may have intervened, confirm that creating a new draft is intended before repeating promotion.

With the separate `listLayouts` grant, a draft reader can call `GET /api/v1/layouts` without query parameters. The active theme supplies layout keys and labels, sorted by key. An empty `layouts` array can mean the theme offers only its default templates or that the account and credential restrictions leave no eligible editorial scope. This grant does not allow theme selection or editing.

## Read localized media defaults

Grant `getMediaTexts` separately from `setMediaTexts`. Operators can read any site-owned version; other accounts need current native draft-read permission and can read only versions shared with editors. Account language and article restrictions retain their native capability context. Library defaults are global version metadata, not article content, so personal keys cannot attach language, content type or article selectors to this operation. The request locale selects the library text language; this does not grant article reads, edits, downloads or administration email access.

Use GET `/api/v1/media/versions/{version-id}/texts?locale=en` with exactly one locale parameter. HEAD returns the same strong ETag without a body. The private no-store JSON contains `version_id`, canonical `locale`, `alt`, `caption`, and `revision`. A new locale returns revision 0 and empty strings.

The shared service rechecks the issuing credential, current role, recovery epoch and editor sharing before releasing the response, bounded to 64 KiB. To change defaults, obtain the separate operator-only `setMediaTexts` permission and supply the returned ETag with both new strings. Existing article placements keep their own alt text and caption. After an uncertain write, this independent read can inspect current defaults before deciding on another change.

`listGrantCapabilities` and `listManagedUserRoles` are independent, read-only site permissions for a current unrestricted operator. The first returns the built-in grant capability matrix; the second returns custom role definitions in pages, using the returned `next` as `after`. These operations do not grant account or role changes.

`createManagedUserRole`, `updateManagedUserRole`, and `deleteManagedUserRole` are separate site-wide operator permissions. Custom roles cannot include `site.operate`; a role with holders cannot be deleted. Updates and deletes require the current strong role version. Capability changes end the sessions of role holders. Send the custom role ID with a literal colon in key HTTP paths, and supply an explicit capabilities array even when clearing it. After an uncertain result, read the current role before deciding whether to retry.

### Inspect taxonomy relationships

`taxonomyTermUsage`, `listTaxonomyTranslations`, and `listTaxonomyAliases` are separate read permissions for a current unrestricted site operator. They share the native admin services and do not grant term creation, translation changes, slug release, or deletion. Credentials with a language, type, or article restriction cannot use these site-wide inspections.

For a term UUID, `GET /api/v1/taxonomy/terms/{id}/usage?locale=en` returns the native article, publication, menu, menu-item, and schedule counts. Article counts include terms retained only by a pending scheduled revision. Counts are advisory: deletion checks current usage again. `GET /api/v1/taxonomy/terms/{id}/translations?limit=50` pages available languages; pass the returned canonical-language `next` value as `after`. `GET /api/v1/taxonomy/terms/{id}/aliases?locale=en&limit=50` pages historical slugs; URL-encode the returned `next` slug as `after`. Both lists default to 50 entries and accept at most 100. Translation entries contain only `term_id`, `kind`, `locale`, `label`, and `slug`; fetch full current term state with `listTaxonomyTerms` before a compare-and-swap update.

The corresponding MCP tools take `term_id`, with `locale` required for usage and aliases. Lists accept optional `limit` and `after`. For example, `listTaxonomyAliases` accepts `{ "term_id": "00000000-0000-4000-8000-000000000001", "locale": "en", "limit": 20 }`. Results are private and are checked against current account and credential authority before release.

`listMediaSelections` and `mediaSelectionSummaries` are separate read permissions for global media picker metadata. A current draft reader sees editor-shared versions; a site-wide operator also sees private versions. The list supports a version UUID cursor, prefix, kind and at most 100 items. Summaries accept at most 100 version IDs and omit missing, foreign or inaccessible versions. Media version IDs are not article IDs. Personal keys with locale, type or article selectors cannot use these global reads. Each returned version’s sharing and the issuing authority are rechecked before release.

### Discover host redirects

`listSiteRedirects` (`GET /api/v1/redirects`) and `listPrefixRedirects` (`GET /api/v1/redirects/patterns`) are separate site read permissions for a current unrestricted operator. Both reject credential language, type and article restrictions, share native storage and current authority checks, and grant no redirect mutation. They list the configured publication host; clients cannot supply another host.

Both support `limit` (default 50, maximum 100) and the exact returned `next` cursor as `after`. URL-encode cursors in HTTP queries. Exact redirects additionally accept `q`, a literal case-sensitive path fragment of at most 256 UTF-8 bytes; `%` and `_` are literal search characters. Native article IDs and versions are returned with the publication title when a published row exists, otherwise the draft title. Retained redirects to nonpublic destinations have `public: false` and no `target_path`; withdrawing an article removes its aliases. Prefix rules have their own versions; `enabled` reports whether the current deployment applies prefix redirects, independently of whether rules have been prepared.

MCP uses the same operation names and query fields, for example `listSiteRedirects` with `{ "q": "/legacy/", "limit": 20 }`. Results are private and current account, key/OAuth and recovery state are checked before release.

`listManagedUsers`, `countManagedUsers`, and `getManagedUser` are separate read grants for a current unrestricted site operator. Account results contain the native username, account ID, effective role, optional language/article scope, version, and authenticator and linked-sign-in presence flags; they contain no email or credential material. Lists page by username, support prefix and role filters, and return at most 100 accounts. Detail returns the current strong version. Counts include at most 1,024 distinct effective roles; the request fails instead of returning incomplete totals when this bound is exceeded. All credential selectors are refused. Current authority and the existence of each returned account are checked again before release, so an account erased before the final check is not disclosed.

### Inspect operational readiness

`getSiteHealth` (`GET /api/v1/site/health`) and `getCrawlerReadiness` (`GET /api/v1/site/crawler-readiness`) are independent site read permissions for a current unrestricted operator. Both reject credential language, type and article selectors. MCP takes an empty argument object; personal-key HTTP requests accept no query parameters or bare query delimiter. These private reports recheck current account, credential and recovery state before release.

Site health returns only the database engine, leading numeric server version, and core migration journal version/required version/dirty flag. Crawler readiness returns the configured public origin, robots/sitemap links and optional bounded discovery settings. `runtime: null` means a custom host did not report its configuration; it does not mean disabled. Configured routes are not proof that pages are currently public or indexable. These reads perform no external URL fetches, mail delivery, schema changes or configuration changes.

`listAccountActivity` and `listManagedUserGrantHistory` are separate read grants for a current unrestricted site operator. Activity pages contain the native redacted action, account or role IDs, currently available usernames, bounded details and timestamps; no email addresses or credential material are returned. Activity may be filtered by user or custom role and kind, and pages by audit ID. Grant history pages one live account by descending version. Each page contains at most 100 entries; current authority and the live accounts whose names are included are checked again before release. Personal-key locale, type and article selectors are refused.

### Read operator schema configuration

`getTypeSettings` (`GET /api/v1/types/{id}/settings`) and `getFieldGroup` (`GET /api/v1/field-groups/{location}/{key}`) have separate site read grants. They require a current unrestricted operator and reject all credential locale, type and article selectors. The first returns type presentation and archive settings; a never-configured active type has version 0. The second returns a private definition for `options`, `category`, `tag` or `users` and a valid 1–64 character group key. Definitions include configured defaults, choices, conditions and instructions, which can contain sensitive operator-authored text; they never read saved option, taxonomy or profile values.

HTTP returns the native DTO and strong `ETag`; MCP takes `{type_id}` or `{location,key}` and returns `{data,etag}`. Empty field lists remain `[]`. Personal-key requests take no query parameters. Both outputs are private/no-store and bounded to 8 MiB with current authority and recovery checks before release. Neither permission permits schema changes, listing arbitrary groups or editing settings.
