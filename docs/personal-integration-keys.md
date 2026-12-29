# Personal integration keys

Personal integration keys are owner-managed server-to-server credentials. A key holds a subset of its owner's capabilities, may be narrowed to one language, and expires. Every request also needs the owner's current grant, so a key never does more than its owner can do at that moment. A key may also authorize an MCP client that cannot do OAuth, for reading and draft-only changes; see [Use a key with an MCP client](#use-a-key-with-an-mcp-client). A key never holds the agents capability: connecting an AI agent with OAuth is described in [Remote MCP](remote-mcp.md#agent-connections).

## Issue and manage

Integration keys are the `api-keys` [built-in module](themes-and-modules.md#built-in-modules), off by default on a new site. While it is off, key management and every call with a key answer 404 `module_disabled`.

In Desk, open your profile's integration keys section. Only the owner can create, rotate or reduce a key. An operator may inspect bounded key metadata and revoke another owner's key from that user's detail; an operator cannot mint or rotate a credential for someone else. Existing session and CSRF requirements protect these lifecycle operations, and native storage rechecks the actual session, current actor grant, owner credential generation and restore epoch.

Choose an explicit expiry no later than 90 days ahead. There are fixed limits of 25 unrevoked keys per owner and 1,000 per site, plus retained-row limits of 250 per owner and 10,000 per site. Transactional site admission enforces these limits across processes. Expired or generation-invalid keys may occupy admission capacity until bounded maintenance retires them; issuance also performs bounded cleanup. Revoked rows remain available for 90 days after retirement before bounded maintenance removes them. History cleanup is gradual, rather than a promise that every row disappears at its exact deadline.

The credential is shown once after a successful create or rotation. Store it in the integrating service's secret manager; do not put it in browser code, URLs, source control, screenshots or logs. Listing keys never returns credentials or digests. The canonical credential format is ppk1_<UUID>_<43-character base64url secret>; the random secret has 32 bytes of entropy. Storage retains its SHA-256 verifier, never the credential. The UUID identifies a candidate row and grants no authority by itself.

Rotation atomically replaces the verifier under the same key identity and increments its version, with no overlap between the old and new secret. It preserves the capabilities, language and expiry. Reduction may remove capabilities, add a language to a key without one, or shorten expiry; it cannot widen a key. A key invalidated by owner changes, expiry or restore cannot be revived through rotation. Any unrevoked metadata row can be explicitly revoked, including an expired row. Mutations require the listed strong If-Match version. A 412 requires a fresh list and an intentional retry. A 5xx or lost response may follow a committed change: reload successfully before another lifecycle change; a lost one-time secret cannot be retrieved.

Single-session logout does not revoke an independent integration key. Recovery-address changes and adding a federation login do not automatically revoke keys either. Explicit key revocation, relevant credential-generation changes, expiry and restore disarming do. Always revoke a suspected exposed key directly.

## What a key may do

A key's capabilities are the same 13 area capabilities as roles (see [Manage a teammate's site access](guides/security-and-access.md#1-roles-20-capabilities--multi-grant-scoped-access)). The owner chooses them from their own; issuance refuses a capability the owner does not hold. Each machine operation needs one capability:

| Capability | Operations |
|---|---|
| content, seo or publish (draft reading) | `appendEditorialReviewComment`, `article`, `getArticleSEOFocus`, `history`, `listArticleEditorialReviews`, `listArticleFilters`, `listArticles`, `listEditorialReviewComments`, `listEditorialReviews`, `listLayouts`, `listTaxonomyTerms`, `listTranslations`, `listTypes`, `typeSchema` |
| `content` | `convertHTMLFragment`, `createDraft`, `createTranslation`, `listEditorialModuleFields`, `listEligibleEditorialReviewers`, `requestEditorialReview`, `restoreRevision`, `save` |
| `seo` | `getSEOOverview`, `getSiteSEOSettings`, `listEditorialSEODrafts`, `listPrefixRedirects`, `listSiteRedirects`, `saveEditorialSEO`, `setArticleSEOFocus`, `setSiteSEOSettings` |
| `publish` | `cancelSchedule`, `decideEditorialReview`, `getSchedule`, `publish`, `restoreTrashedArticle`, `schedule`, `trashArticle`, `unpublish` |
| `media` | `getImageDescription`, `getMediaRights`, `getMediaTexts`, `listMedia`, `listMediaMonths`, `listMediaRightsHistory`, `listMediaSelections`, `listMediaVersions`, `mediaSelectionSummaries`, `saveMediaRights`, `setImageDescription`, `setMediaTexts` |
| `menus` | `assignNavigationLocations`, `deleteNavigationMenu`, `getNavigationLocations`, `getNavigationMenu`, `listNavigationMenus`, `saveNavigationMenu` |
| `taxonomy` | `createTaxonomyTerm`, `deleteTaxonomyTerm`, `listTaxonomyAliases`, `listTaxonomyTranslations`, `taxonomyTermUsage`, `updateTaxonomyTerm` |
| `discussion` | `getDiscussionPolicy`, `getDiscussionSettings`, `listDiscussion`, `moderateDiscussion`, `setDiscussionPolicy`, `setDiscussionSettings` |
| `forms` | `createDraftFromFormSubmission`, `getFormSubmission`, `listFormSubmissions` |
| `analytics` | `exportAnalytics`, `getAnalyticsArticle`, `getAnalyticsNotFound`, `getAnalyticsOverview`, `getAnalyticsSettings`, `getAnalyticsSummary`, `listAnalyticsArticles`, `listAnalyticsListings`, `listAnalyticsReferrers`, `listAnalyticsSearches`, `setAnalyticsSettings` |
| `users` | `countManagedUsers`, `createManagedUserRole`, `deleteManagedUserRole`, `getManagedUser`, `listAccountActivity`, `listGrantCapabilities`, `listManagedUserGrantHistory`, `listManagedUserRoles`, `listManagedUsers`, `updateManagedUserRole` |
| `settings` | `getConsentPolicies`, `getConsentReceipts`, `getConsentSettings`, `getCrawlerReadiness`, `getFieldGroup`, `getGeneralSettings`, `getMeasurementSettings`, `getReadingSettings`, `getSearchSettings`, `getSiteHealth`, `getTypeSettings`, `listReadingTargets`, `setConsentSettings`, `setGeneralSettings`, `setMeasurementSettings`, `setReadingSettings`, `setSearchSettings` |

- Reading and previewing drafts come with content, SEO or publishing, as they do for roles. A key with only `seo` reads drafts and saves SEO fields, but cannot save article content. A key without `seo` saves article content only with the body's SEO fields as saved.
- A key works with its own capabilities and language in every operation, as an [agent connection](remote-mcp.md#agent-connections) does. What its owner holds besides does not count. The one exception is `createDraftFromFormSubmission`: `forms` alone turns an answer into a draft.
- Choosing images while writing (`getMediaTexts`, `listMediaSelections`, `mediaSelectionSummaries`) needs `media` or draft reading. A key without `media` sees only the files that are shared with editors.
- Some parts of an operation need one more capability, and the refusal names it: `publish` for the Trash and the redirect destinations in `listArticles`, `taxonomy` in the garden for the counts in `listTaxonomyTerms`, and `settings` for `first_published_at` in `publish`. Commenting on a review (`appendEditorialReviewComment`) needs nothing beyond reading the draft.
- `content` also stands for the smaller rights inside it. A person who may only view drafts, or edit only their own articles, can give a key `content`; the key then views, or edits those articles, and nothing more. `publish` stands for `review` and `trash` in the same way.
- A key with `users` manages only roles within its own capabilities. It cannot give a role a capability that it does not hold itself, and it cannot change or delete a role that has one.
- A key narrowed to a language holds only the capabilities used inside one: content, seo, publish, discussion and forms, and media with the [limits for pictures](guides/security-and-access.md#scoped-user-grants) of an account with one language. Its language must match the owner's when the owner has one, and other site-wide operations refuse it.
- Creating a translation reads one language and writes another, so it needs an owner and a key without a language.
- Converting an HTML fragment (`convertHTMLFragment`, [contract](publishing.md#html-fragment-conversion)) reads no article and saves nothing, so a key's language does not limit it; the draft creation that stores the result does. A key maps only editor-shared images.
- Keys cannot select a new private-media version merely because the owner is a site operator. Retained unchanged references preserve the existing native draft rules.
- Grant changes invalidate older credentials through the owner's credential version, including custom-role capability changes that affect holders.

Read, save and buffered response release recheck native authority, the key revision and verifier, the current grant, the active schema and the restore epoch. Every state-changing request made with a personal key also proves the live key, its narrowed access, the owner's grant, and the restore epoch inside the write transaction before commit, so revoking or reducing a key stops in-flight writes too. Native CAS remains authoritative: a successful save returns the committed revision's receipt; an authorized stale save receives 412 and the current version. Revoked or invalid credentials do not receive draft bodies or current ETags on error or HEAD.

History lists use an optional positive before revision and limit from 1 to 100 (default 20). They return native summaries newest first and an exclusive next cursor. Detail decodes the retained schema. Responses remain private, no-store and carry no current-draft ETag; HEAD returns no body. History grants no revision restore, private-media delivery or referenced-article read operation.

Each operation's request and response shape, limits and replay rules are in the OpenAPI document; the delegated MCP equivalents are in [Remote MCP](remote-mcp.md).

## Use a key with an MCP client

Some agents cannot do OAuth and send only fixed headers, such as the GitHub Copilot cloud agent. Such
a client may call the site's remote MCP endpoint `/mcp` with `Authorization: Bearer <key>` when remote
MCP is configured. Over MCP a key gets only reads and draft-only writes: creating and saving drafts,
creating translations, restoring a revision as a draft, draft SEO and private focus, review requests
and comments, drafts from form submissions, private media uploads and imports when the key holds media,
and image generation when it holds media for the whole site, without a garden or language limit. It never publishes, unpublishes, schedules, trashes, changes settings,
menus, taxonomy, discussion or roles, and it cannot ask for publication approval. The key must live at
most 30 days in total (from creation to expiry); a longer key keeps working over HTTP but is refused
over MCP. The owner's current grant and the key's capabilities and language still apply on every
call, and history records the owner as the editor. Prefer [agent connections](remote-mcp.md#agent-connections)
for any agent that supports OAuth: they need the owner's consent per agent, end on sign-out and route
publication through the approval inbox.

## Transport and requests

Send Authorization: Bearer <credential> without a browser Origin header or a Desk session cookie. Ambiguous cookie-plus-key requests and every Origin-bearing key request are refused. The configured admin origin must be HTTPS, with the existing explicit localhost or loopback HTTP development exception. Reverse-proxy TLS is supported through the configured origin rather than the backend socket's TLS state. An insecure nonloopback Desk still works with its normal sessions, but key creation, rotation and use are unavailable; metadata, reduction and revocation remain available.

Use the existing article JSON representation and strong If-Match header for PUT. Caller-supplied identity headers, role names and capability labels are not credentials. Request size, field validation, layout rules and native version checks remain in force.

Each API instance admits four concurrent key operations and 32 waiting requests, with a 30-second request deadline. Process-local bounded rate limiters allow 120 requests per candidate key per minute and 1,200 per API instance per minute. These rate limits are not a cluster-wide quota. Durable issuance quotas are separate.

## Audit, maintenance and restore

Key-specific events contain closed metadata: bare site/key/actor/owner identities, action, operation, outcome, version, target, correlation and time. They do not contain secrets, verifiers, key labels, article bodies or raw request/error details. Lifecycle and request events have separate fixed pools of 2,000 and 8,000 rows per site, so request flooding cannot evict lifecycle history. Each pool removes expired events in bounded batches and evicts its oldest rows when full; saturated drop counters record capacity evictions. Ninety-day history is a retention ceiling targeted by bounded recurring worker maintenance and activity cleanup, not a minimum guaranteed retention under pool pressure. This slice does not provide a Desk event-history viewer.

A prepared read/operation, committed save/operation and authorized response release are distinct event outcomes. Release authorization records the immediate native fence, not proof that a remote client received network bytes. Last-used time is observational, updated at most about once per minute after response output, and conditional on the same live key revision. It cannot extend lifetime or reactivate a rotated/revoked key.

Native backup verification checks bounded key, admission and event pages before credentials are scrubbed. Past key metadata (created, updated, revoked and last-used) and event times must fit the portable UTC year range 1000–9999 and cannot exceed the verification host clock by more than five minutes. Malformed restored times are rejected without rewriting them; ordinary future expiry remains permitted within the key lifetime. Restore explicitly clears copied verifiers for every retained site and uses the fresh global restore epoch; a separately configured secondary site is not exempt. Copied keys remain disarmed even when account credential versions happen to match. Account erasure clears key labels and verifiers while retaining bare identity receipts. Restoring old credential material is not a supported way to reactivate a key: sign in with a fresh session and issue a new key after restore verification.

## Lifecycle HTTP routes

- GET /api/v1/session/integration-keys: owner metadata and fixed limits.
- POST /api/v1/session/integration-keys: create an owner key with name, capabilities, an optional locale and expires_at.
- PUT /api/v1/session/integration-keys/{key}/policy: reduce the complete policy.
- POST /api/v1/session/integration-keys/{key}/rotate: atomically rotate, with an empty JSON object.
- DELETE /api/v1/session/integration-keys/{key}: revoke an owner key.
- GET /api/v1/users/{id}/integration-keys: operator metadata inspection.
- DELETE /api/v1/users/{id}/integration-keys/{key}: operator revocation.

These lifecycle routes require Desk sessions and never accept integration keys. Lists use bounded UUID keyset pagination (after and limit, maximum 100). The OpenAPI document adds the personal integration bearer alternative to each operation a key can run.
