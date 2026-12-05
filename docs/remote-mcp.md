# Connect a remote MCP client

A site can offer an editor-approved MCP connection to a pre-registered public client. By default,
its legacy tools share only selected text, search description or eligible cover images from one saved
article. A deployment may explicitly enable native full-article read and versioned draft save. A deployment can separately enable site operations with exact per-operation approval, including draft creation, translation and publication where the current account permits them. Selected-article grants cannot broaden their article binding. The existing
article-specific stdio connection and personal integration keys remain separate.

The deployment owns a JSON configuration file with its canonical HTTPS desk origin and exact client
redirects. For example, replace the example origins with those registered for the deployment:

```json
{
  "issuer": "https://desk.example.org/oauth",
  "resource": "https://desk.example.org/mcp",
  "shared_article_operations": false,
  "shared_article_history": false,
  "shared_site_operations": false,
  "clients": [{
    "id": "editor-client",
    "name": "Editor client",
    "redirect_uris": ["https://client.example.org/callback"]
  }]
}
```

Issuer and resource must use the configured admin origin with exactly `/oauth` and `/mcp`. The
configuration file contains no client secrets. This version supports pre-registered public clients,
exact redirects including exact loopback ports, authorization code with required S256 PKCE and no
refresh tokens. It does not fetch client metadata or provide dynamic client registration. Clients
must support pre-registration with this site's authorization server. The protocol rejects requests
from cross-origin browser JavaScript; use a native client or a same-origin browser application. A
browser may navigate across origins to the authorization landing and registered client callback.

Initialize or change the active configuration with the current generation, then restart each serving
process with the same file. For example:

```sh
pressprout remote-mcp status --site-id <site-uuid>
pressprout remote-mcp configure --site-id <site-uuid> --expected-generation <generation> --config-file <path>
pressprout serve --remote-mcp-config-file <path>
```

`configure` advances the durable generation even when restoring an earlier file. Existing requests
and grants no longer work. A serving process starts the remote feature only when its validated file
matches the active stored fingerprint; it does not activate or rewrite configuration at startup.
Omitting `shared_article_operations` or setting it to false preserves the exact legacy scope
fingerprint. Setting it to true adds `article:full-read` and `article:save`; explicitly configure that
file with the expected generation and restart every serving process. Switching it back off requires
the same explicit generation change and restart. Either change invalidates the previous generation
of outstanding requests and tokens; installing this release alone does not enable native writes.
Restart all processes after changing configuration. `remote-mcp disable` takes the site ID and
expected generation, immediately invalidating the old generation. Remove the serve flag or explicitly
configure a fresh generation before restarting a disabled installation. The separate
`--remote-mcp-allow-loopback-http` serve flag and `--allow-loopback-http` configure flag permit
explicitly registered loopback HTTP development origins; do not use them for remote deployments.

The client opens the authorization URL. The landing page is in English and asks the user to continue
to the desk; it does not grant access. The editor signs in if needed, reviews the client, account,
resource and redirect, selects a saved article and explicitly selects fields before allowing or
denying the request. The approval is tied to that desk session and article revision. The request
expires after five minutes; an authorization code lasts at most one minute. A granted connection lasts
at most 15 minutes from approval and never outlives its approving desk session. Logging out, account
recovery, permission changes, an external saved revision change, explicit revocation or expiration can stop it
earlier. The desk's Connected clients screen lists the account's own retained connection metadata;
its expiry and revoke fields are not a promise that access is currently valid.

The authorization endpoint admits at most one request per second per serving process and the
shared site retains at most 1,000 pending requests and 1,000 connection records. Expired pending
requests and grants are reclaimed in small bounded batches during admission and approval, even if
the worker is stopped. The worker also expires records in bounded batches. These are per-process
admission and shared database limits; a multi-process deployment does not have one global rate
limiter. Restore disarms the remote configuration and advances its generation before release; the
operator must review and explicitly configure it again. The database stores digests of codes, browser flow credentials and access tokens; application logs do
not contain those credentials.

A connection's tool results can be sent to the model chosen by its client. Treat draft content and
client output as untrusted. See the [MCP authorization specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)
and [Streamable HTTP requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http).

## Native saved-article tools

With the deployment opt-in enabled, a client may request article:full-read and optionally article:save.
Save requires full-read. Both consent choices default off; the user selects a saved article and
explicitly approves the requested privileges. Full read exposes the same body and actor-visible
structured fields as the native private article API. It does not make hidden fields visible or grant
private module aggregate access. A read-only owner can approve native full read, while draft save and
the legacy selected-field choices retain their respective live edit requirement. Explicitly requested
legacy choices may be combined with the new scopes; unrequested choices cannot be added at approval.

Retained history additionally requires shared_article_history: true (which requires
shared_article_operations: true), an explicit article:history request, and full-read plus history
consent. Both absent and false keep the previous configuration fingerprint. Existing grants gain no
history access. A read-only owner may approve history. History adds list_article_revisions with
optional positive before and limit from 1 to 100 (default 20), and get_article_revision with a positive
revision. Both use only the selected article. Lists return native summaries with an exclusive next
cursor; details return the retained native snapshot with today's private field projection and no
current-draft etag. The latest retained revision may contain the current body. These tools grant no
restore, private-media delivery or referenced-article read access.

The new tools are get_saved_article (empty argument object) and save_draft. The read result is one JSON
text object containing article and its strong etag. Copy that exact etag into the save tool's if_match
string and supply the native editable draft object. There is no model-supplied site, actor or article
selector. The same native parser, field merge, current role/schema projection, layout validation and
version CAS used by Desk govern the save. New references stay within the selected article's scope;
private-media selection is not inherited from an operator owner. Existing unchanged references retain
the native draft rules. The tool cannot create, translate, publish or restore an article.

A successful save advances only that grant's selected version and revision in the same transaction
as the immutable native draft. It never extends the original 15-minute/session deadline. The client
can read its own save. A Desk edit or another grant's save invalidates the old binding and requires
fresh consent. Legacy-only grants never acquire full read/save and never follow later revisions.
Their read_draft projection and list_cover_images eligibility remain unchanged.

A stale version is not a request receipt. A lost response or release failure can follow a committed
save, so do not blindly retry a write. Re-read through the same connection when it remains valid and
review the saved state; an externally invalidated connection requires fresh consent. Credential,
complete live grant, active schema, article binding, config generation, expiry and restore epoch are
rechecked immediately before private output. That fence cannot retract network bytes already sent.
OAuth consent grants authority for the connection; it is not per-call human confirmation of a model's
proposed edit. API keys are never accepted at /mcp, and the native OAuth bearer is not a general REST
admin credential. These two tools cover native article read/save; history and site analytics
have their own separately approved operations described in this guide.

Native grants use a separate single active large-request slot, with busy calls refused; legacy-only
grants retain their 128 KiB input limit and existing bounded admission. Native input is bounded by the
native draft envelope (about 60.8 MiB plus 64 KiB JSON-RPC framing), and native article output by its
existing roughly 70.8 MiB bound before SDK escaping. The tools return one JSON text representation,
without duplicating the article in structuredContent. JSON escaping and several live input/output
buffers still require substantial memory. An optimized maximum-input benchmark allocated roughly
64 MB and peaked near 192 MiB in its container; a synthetic maximum escaped SDK response allocated
about 1.54 GB per operation and peaked near 1 GiB. These isolated measurements are not a full-host
peak-memory guarantee: provision additional headroom beyond that response peak. The single active
slot bounds concurrency, not the memory required by one request.
Serving instances have independent admission slots, while the persisted authorization quotas remain
shared per site. Batches and overlong encoded JSON-RPC IDs are refused before the native SDK body
path. Client compatibility still requires the documented pre-registration and stateless transport.

Schema 290 records closed legacy-v1 and native-v2 grant shapes; schema 295 adds explicit history-v3
grants while retaining old scopes unchanged. Rollback refuses retained history grants or pending
history requests, and the prior native-grant migration refuses records that an older binary
cannot interpret. Use the normal offline migration/release workflow and verified pre-update backup;
there is no automatic permission downgrade. Restore verifies the grant format/scope/binding and
then disarms its configuration generation and copied issuing sessions before release. Reusing the
old configuration fingerprint in a later generation cannot reactivate an old token.

## Explicit general CMS operations

Set `shared_site_operations` to true, explicitly configure the new generation and restart serving processes to offer the analytics, discussion, General date-convention, Reading, Search settings, media metadata and editorial collection tools listed in [Personal integration keys](personal-integration-keys.md#exact-site-analytics-authority). Omitting the flag or setting it to false preserves the previous article-only configuration fingerprint exactly. This option is independent of the article full-read/save/history flags.

Clients request `admin:read`, `admin:write` or `admin:transfer` presets. These are request labels: pending creation freezes exact currently implemented operation IDs and semantic versions. A request cannot mix article and admin scopes. Desk shows the exact requested choices, selects none automatically, and approves only an explicit nonempty subset that the current owner can use. A later operation added to a group never expands existing consent. A read preset does not authorize settings write or export. Site settings read/write each require a live site operator and the corresponding explicit operation.

Site grants use format 4 in separate grant/operation tables, with no fabricated selected article. Legacy formats 1/2/3 remain selected-article grants with their original wire shapes and permissions. General grants carry exact operations; each service resolves its own per-call targets and live owner rules. Analytics operations are whole-site; discussion edition operations resolve actual per-call targets. Other domains require their own explicit implemented authorization before they can enter the registry. Unknown or changed semantic versions fail closed at discovery/call. Metadata retains old granted versions for inspection and revocation.

Analytics MCP tool names equal the existing API operation IDs. Report JSON content matches the native HTTP DTO. `getAnalyticsSettings` returns `{setting,etag}`; `setAnalyticsSettings` accepts `{if_match,enabled,not_found_monitor}` and returns that envelope. A stale write returns an error containing only `{conflict:true,etag}` after the same final authority check. A committed write whose reply cannot be safely released has an unknown outcome; read before retrying.

`exportAnalytics` returns structured CSV-equivalent `{report,from,to,columns,rows,total_rows,total_csv_bytes,next?}`, preserving native order, values and spreadsheet escaping. Optional initial arguments are `report` (default `days`), `from`, `to` (default the last 30 site-calendar days through today) and `limit` (1–100, default 100). Continue with `cursor` plus optional `limit`, without repeating filters. A page has at most 100 rows and 64 KiB of encoded cells. Every page checks the same full-transfer ceiling as HTTP CSV: 100000 data rows and 16 MiB. Continuations are bounded deterministic selectors, not credentials or immutable snapshots; calls re-read live counters and recheck authority. No arbitrary download URL or raw file bytes are put into tool context.

Both grant tables share the existing 1000-record quota and expiry cleanup. Token lookup, code exchange, listing and revocation refuse ambiguous cross-format identifiers/digests; restore rejects ambiguity before disarming copied credentials. Schema296–302 adds bounded exact IDs/versions, request audit vocabulary, frozen pending entries and format4 storage/indexes. Downgrade refuses retained new policies, audit facts, requests or grants; use a verified pre-update backup. Restore verifies all formats, clears copied sessions/key verifiers and disables configuration for every site. Re-enabling configuration cannot revive old epoch/session-bound grants.

## Explicit discussion tools

The same `shared_site_operations` deployment option enables the six exact discussion permissions in [Personal integration keys](personal-integration-keys.md#exact-discussion-authority). New requests freeze the currently implemented exact IDs; existing pending snapshots and approved grants gain no discussion authority. The published `kind: site_operations` discriminator and format-4 storage remain compatible, including for edition-targeted general operations. Native selected-article formats 1/2/3 retain their original permissions.

`listDiscussion`, `getDiscussionPolicy`, `setDiscussionPolicy` and `moderateDiscussion` require `content_id` on every call. The consenting owner's live draft-read and discussion-moderation grants must cover that actual edition, including locale and content restrictions. A general grant never invents a selected article. `getDiscussionSettings` and `setDiscussionSettings` remain operator-only, with no article argument. Consent starts with no operations selected, and moderation consent explicitly states that approving a comment can make it public when the parent is eligible.

Tool names equal the native operation IDs. `listDiscussion` accepts optional `status`, `limit` and `after`, returning the native `{items,next?}` projection. Policy/settings reads return `{data,etag}`, where `data` is the native HTTP policy or rate-settings DTO. `setDiscussionPolicy` takes `{content_id,if_match,comments_open}`; `moderateDiscussion` takes `{content_id,comment_id,if_match,status}`; `setDiscussionSettings` takes `{if_match,client_limit,site_limit}`. Successful mutations return `{data,etag}` with the native updated DTO. `if_match` is one strong quoted native version. Stale mutations return an error containing only `{conflict:true,etag}` after a final authority check. All site/owner/credential identities are server-bound; extra or null arguments are refused.

Moderation's exact version-1 transition vocabulary is `approved`, `pending`, `spam`, `trash`. `post_trashed` remains available as a list filter only. Approval can make a comment public; it does not publish or restore the article itself. Native moderation/policy audits identify the real consenting actor. Private result delivery and mutation commit check live authority, real target and the earlier grant/session expiry. A lost or withheld committed reply has an unknown outcome: read before retrying. Visitor submission, editorial review comments and external plugin effects are outside these permissions.

## Explicit General date-convention tools

The same `shared_site_operations` option enables `getGeneralSettings` and `setGeneralSettings` for new exact requests. Both require a live site-wide operator and explicit consent for that operation. Existing pending requests, approved grants and selected-article permissions remain unchanged.

`getGeneralSettings` takes `{}` and returns `{data,etag}`, where `data` contains only `version`, `time_zone`, `date_format`, `time_format` and `week_start`. `setGeneralSettings` takes `{if_match,time_zone,date_format,time_format,week_start}` and returns the same envelope. The administration email has no delegated input or output member: an `admin_email` argument is rejected even when null or empty. Delegated writes preserve its current stored value within the same locked native CAS transaction. Native Desk sessions retain email access and control.

The strong quoted `if_match` value is the native General settings version, including changes made by Desk. A stale tool call returns an error containing only `{conflict:true,etag}` after the final authority check. Native validation, no-op semantics and cache invalidation remain shared. Calls reject extra or null arguments. Commit and private release check the current issuing credential, operator rights, restore epoch and earlier grant/session expiry. A committed write whose reply cannot be released has an unknown outcome; read before retrying. No new schema migration is required.

## Explicit Reading settings tools

`shared_site_operations` also offers `getReadingSettings` and `setReadingSettings` to new exact requests. Both require the consenting owner's live site-wide operator rights and explicit permission for the selected operation. The public host is bound by the serving configuration; arguments cannot select site/host identities or supply administration email. Existing pending snapshots, approved grants and selected-article scopes do not expand.

`getReadingSettings` accepts `{}` and returns `{data,etag}` with the native Reading settings DTO. `setReadingSettings` accepts `if_match`, required `default_locale` and `locales`, plus optional native `posts_per_page`, `feed_items` and `feed_content`. Locale entries require `locale` and may include `content_id`, `posts_page_id`, `site_title` and `tagline`. Omitting a homepage selects the locale archive. Omitted posts-page, branding and feed/page settings retain current values, resolved inside the locked CAS transaction; explicit `posts_page_id: null` clears that selection and empty branding strings clear their text. Other null values, unknown fields and duplicate members are rejected. New selections keep native public-host/locale validation and the posts-page `core/page` requirement. Target discovery requires its separate `listReadingTargets` permission.

A successful write returns `{data,etag}`. A stale strong `if_match` version returns a tool error containing only `{conflict:true,etag}` after the final authority check. Native no-op behavior, cache invalidation, issuing credential, operator rights, restore and earlier grant/session-expiry fences remain in force. A withheld committed reply has an unknown outcome: read before retrying. Reading arguments are bounded to the native 192 KiB; the shared MCP transport envelope permits 256 KiB, while other tool parsers retain their existing limits. This accommodates all 32 locale profiles even with escaped supplementary Unicode. No new schema migration is required.

## Explicit Reading target discovery tool

`listReadingTargets` independently delegates the native homepage/posts-page picker. It requires explicit exact consent and a live site-wide operator; existing `getReadingSettings` or `setReadingSettings` grants do not expand. Its host is fixed by the server. The tool accepts required `locale` and optional `q`, `after`, `limit`, `kind` and `content_id`. Unknown or null arguments, duplicate JSON members and caller site/host or administration-email fields are refused.

The native query grammar is preserved: empty `q` is allowed; `kind` can only be `posts-page`; a nonzero `content_id` cannot combine with `q` or `after`. UUID continuation uses `after`; page size defaults to 50 and positive values above 100 are clamped to 100. Search reads published revisions. Results include only current public, untrashed publications on the configured host in the requested canonical locale; posts-page candidates additionally require exact `core/page` identity.

The result is the native `{items:[{content_id,title,path}],next?}` projection, without the settings `{data,etag}` envelope. Items follow ascending content-ID order. Each response has at most 100 items plus one selection lookahead and at most 1 MiB of encoded JSON. Every bounded result is encoded and checked against current issuing credential and operator authority before release; revocation, demotion or restore prevents later release. Picker calls retain their own 64 KiB argument-parser bound. No new schema migration is required.

## Explicit editorial collection discovery tools

`listArticles` and `listArticleFilters` use the same `shared_site_operations` deployment option and exact format-4 consent model. Each requires its own explicit permission and the owner's current draft-read grant. They do not reuse or expand selected-article grants. Owner locale/article scope and personal-key locale/type UUID/article selectors remain conjunctive. General OAuth collections use the real consenting actor and live owner restrictions; they never fabricate a selected article.

`listArticles` accepts the native collection filters and returns the native typed page directly. Without `page`, use `after`, `limit`, optional `q`, `type_key`, `locale` and `state` (`active`, `trash` or `redirect-destinations`). Supplying `page` selects numbered mode with optional `per_page`, `status`, `author`, `category`, `month`, `orderby` and `order`. Mixed pagination is rejected. Native Trash/redirect-destination reads additionally require current publication rights. `listArticleFilters` accepts `type_key` and `locale` and returns the same scoped counts and choices as Desk. Mine counts use the consenting actor. No `{data,etag}` envelope is added to these native list/filter DTOs.

Tool arguments have a separate 64 KiB bound and reject unknown fields, nulls, duplicate members and caller-supplied identity or role fields. Results retain native pagination and field visibility; bounded child hydration refuses oversized responses rather than dropping metadata. Encoded responses have an 8 MiB ceiling. Every private page and filter result is encoded before a final current-credential, owner-rights, selector, expiry and restore fence. These are current queries, not immutable snapshots or exports. Collection consent grants no creation, save, publish, scheduling or lifecycle mutation. No new migration is required.

## Verify the integration

Run the native authority, consent and populated restore contracts with
`pwsh -File scripts/test-storage.ps1 -RemoteMCPOnly`. The native shared read/save, populated legacy
upgrade, concurrency and dump/restore contracts use `-MCPSharedDraftsOnly`; use
`-MCPSharedDraftsPart storage` for the SQL subset or `app` for the HTTP/protocol subset. Use `-Engine` and `-Line`
to select a supported database family and version line.

After building Desk with its locked dependencies, run
`node --test test/remote-mcp-host.integration.mjs` from `admin/`. The browser
contract builds the stock executable from the published dependency pins with
Go workspaces disabled. It requires cached Go modules and Docker images plus
installed Chrome; `PRESSPROUT_BROWSER_CHANNEL` can select another installed
Playwright browser channel. It creates and removes an isolated PostgreSQL site
and checks cross-site navigation, explicit consent, scope reset, the request
body deadline, immediate revocation and Arabic RTL. It does not connect a real
agent account or publish a site.

## Explicit Search settings tools

`shared_site_operations` offers `getSearchSettings` and `setSearchSettings` only
through fresh exact requests and explicit approval. Both require the consenting
owner's current site-wide operator rights. Existing grants and pending operation
snapshots gain no new authority. The publication host and immutable runtime
profile are server-bound.

`getSearchSettings` takes `{}` and returns `{data,etag}` with the complete native
Search settings DTO, including desired policy, effective mode, approved runtime
profile fingerprint/model/dimensions and current per-language index readiness.
These checks perform no embedding inference; readiness does not establish model
health. A missing runtime reports the native `runtime_unavailable`/keyword state.
Provider origins, database details, credentials and administration email are absent.

`setSearchSettings` takes `{if_match,mode,profile_id?}` and returns the same
envelope. Modes are `runtime`, `keyword` and `hybrid`; hybrid requires the exact
fingerprint provisioned by this server, while the other modes use an empty or
omitted profile ID. A profile change cannot silently approve a different model.
The tools cannot install models, alter dimensions or provider configuration,
rebuild indexes, supply site/host selectors or change public search queries.
Arguments retain the native 1 KiB bound; replies are bounded to 16 KiB. Unknown
fields and duplicate JSON members are refused.

A stale strong `if_match` returns only `{conflict:true,etag}` after checking current
authority. Native no-op versions and profile validation remain shared. The
issuing credential, live operator grant, restore epoch and earlier grant/session
expiry are locked through the native CAS and checked again before private output.
A committed write whose reply is withheld has an unknown outcome: read before
retrying. No schema migration is required.

## Private media metadata

`listMedia` and `listMediaVersions` are independent, explicitly approved read operations for the operator's private media metadata. They require the owner's current unrestricted site-wide operator grant. `listMedia` accepts optional `before`, `limit`, `view`, `type`, `month`, `unattached` and `prefix`; `listMediaVersions` requires `file_id` and accepts the same filters except `view`. The site is fixed by the connection, pages contain at most 100 rows, and continuation uses the native `next` version ID. Unknown or null inputs are rejected. The results contain metadata, not private file bytes or previews, and are fenced before release.


## Explicit navigation menu tools

`listNavigationMenus`, `getNavigationMenu` and `saveNavigationMenu` are independent exact permissions requiring the consenting owner's current unrestricted site-wide operator grant. The connection fixes the site; `locale` and, for detail/save, `key` are per-call inputs. The list accepts optional `after` and `limit` and returns the native keyset page. A valid unsaved detail has version zero. Detail and successful save return `{data,etag}`; save requires `if_match`, `entries`, and an optional `name`. A stale save returns only `{conflict:true,etag}` after the authority fence. Entry validation, locale target locks, menu audit, versioning and public invalidation are shared with the native menu. A withheld save receipt means the outcome is unknown; read before retrying. Delete and location assignments are not exposed by these tools.


Navigation list/detail arguments retain the 64 KiB parser limit. Only `saveNavigationMenu` accepts a native menu body up to 2 MiB plus 64 KiB of JSON-RPC framing, behind the authenticated native-document slot and bounded envelope check. Other tool parsers keep their own limits. Menu output is limited to 4 MiB and rechecks authority before reporting an encoding or size error.

MCP menu audits attribute the native save to the real locked consenting account. Only transaction-body conflicts with acknowledged rollback can retry; an unacknowledged COMMIT or rollback returns an explicit unknown outcome and never causes an automatic menu save replay. Native validation, authorization and confirmed rollback refusals retain their existing results.


## Explicit draft creation tool

A format-4 operation grant can independently approve `createDraft` under `admin:write`. Existing selected-article grants and `save_draft` never gain creation. The tool accepts the same typed `CreateDraft` object as `POST /api/v1/content`, including explicit `type_id` and `locale`, and returns one JSON text representation of the native, field-projected Article receipt. It does not publish, translate, grant access to other articles or add a caller-selected identity/actor/site.

The owner's current edit and field permissions, actual site type/schema, locale, reference scope and active-theme layout rules govern creation. Existing-article-scoped owners cannot create. New private-media selection is not inherited from an operator owner. Credential/grant/session expiry, revocation and restore are checked while the new identity is committed, then again against its real target and current schema before the receipt is released.

Authenticated grants containing `createDraft`, `createTranslation` or `saveNavigationMenu` enter one shared native-document slot and native JSON-RPC envelope validation before the SDK reads the body. Mixed grants use the largest required request ceiling and acquire that slot only once. Its argument ceiling matches native draft creation (the field document plus native editor document and 1 MiB framing allowance); the common envelope adds at most 64 KiB. Other tools retain their own smaller argument parsers. Native response bounds remain the same as article read/save.

This tool is non-idempotent. It has no replay token; an uncertain commit or lost/rejected receipt may still have created a draft. Check the article list before another creation call. Legacy selected-article tools retain their original body admission and authority paths. Exact-operation storage supports this permission without a migration.


## Exact type and schema discovery tools

`listTypes`, `typeSchema` and `listEditorialModuleFields` are separately approved editorial reads. `listTypes` accepts optional `after` and `limit` using native type UUID pagination. The other tools require `type_id`; `typeSchema` returns `{data,etag}` and module-field discovery returns `{items}`. Draft-read rights are required, with edit rights also required for module-field discovery. Live account and credential selectors intersect on every request. Selected-article access is limited to that article's type; an exact key type also applies before pagination. Schema definitions follow the native field-visibility projection, including hidden pending-update suppression. Credential, selected-object and schema-policy changes fence private output; no field values, schema edits or module configuration are exposed.

Module-field receipts recheck the exact compiled declarations and every relevant package’s activation state and generation. Disabling, replacing or re-enabling a module before release invalidates a prepared response.


## Translation discovery tool

`listTranslations` is a separate exact per-call read; it takes `content_id` and optional `after` and `limit`, returning the native `{items,next?}` page. The current owner must be able to read the source, and the owner and credential selectors restrict the source and siblings. An article-scoped grant returns no sibling identities. This permission does not create or publish translations, and legacy selected-article permissions do not imply it. Responses are bounded and fenced against credential, owner and source changes before release.

## Explicit publication tools

`publish` and `unpublish` are separately approved `admin:write` operations. Each accepts `content_id` and a strong `if_match`; `publish` additionally requires `revision`, `path` and `visibility` (`public` or `private`). They use the owner's current article read and publish permissions and the same native publication and review rules. Their JSON result is the native field-projected article receipt. These permissions do not grant password management or settings changes.

An uncertain commit or a withheld receipt can mean the publication changed. Inspect the article before retrying. A stale version is reported only after checking current authority, as are data-dependent rejection categories.


## Navigation location and deletion tools

`getNavigationLocations` takes `locale` and returns the native typed location/theme view. `assignNavigationLocations` takes `locale` and a required `assignments` array, with the same partial native last-write-wins rules and no `if_match`. Arguments are limited to 32 KiB; named locations are unique, menu keys resolve inside the fixed site and locale, and an empty menu key clears one assignment. The current theme's declarations are metadata, not a restriction on retained or new location keys. The serving Desk binds the repository; callers cannot supply theme, host, site or filesystem selectors.

`deleteNavigationMenu` takes `locale`, `key` and the exact strong `if_match` ETag. A stale result exposes only `{conflict:true,etag}` after authority fencing. Success returns `{deleted:true}` and performs the same native cascade, public invalidation and real-owner audit tombstone as HTTP 204. There is no implicit read, save, assignment or theme-management permission. Read/delete arguments retain 64 KiB; the existing shared native-document admission gate is unchanged.

All three permissions require the current unrestricted operator grant and independent exact consent. Location metadata is bounded to 4 MiB and checks the resolved immutable theme reference/generation, including missing/fallback availability transitions, with live credential authority before output or size/encoding errors. Writes retain credential/restore/expiry locks through commit; OAuth uses the earlier grant/session deadline and its actual consenting actor. An unacknowledged commit or rollback, or an unreleasable committed receipt, returns an explicit unknown outcome. Read state before retrying; uncertain commits never replay.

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


## Article editorial review tools

The four independent per-call tools `listArticleEditorialReviews`, `listEligibleEditorialReviewers`, `requestEditorialReview` and `decideEditorialReview` use `content_id` and current account plus credential article/type/locale restrictions. Reads take optional native `after` and `limit` and return `{items,next?}`. History is revision-descending, while reviewer IDs are ascending.

`requestEditorialReview` takes `revision`, the strong article `if_match`, optional `reviewer_id` and `note`. `decideEditorialReview` takes the review `revision`, the strong review `if_match`, `decision` (`approved` or `changes_requested`) and optional `note`. Writes return `{data,etag}`; stale conflicts expose only `{conflict:true,etag}` after authority and review-state checks. Notes are limited to 4,000 UTF-8 bytes; native command bodies retain 25,024 bytes, argument parsing 64 KiB and replies 2 MiB. Unknown/null/foreign fields are rejected; the existing MCP admission gate is unchanged.

Reviewer discovery and requests need native edit access; decisions need native publication capability and a real consenting actor who is neither requester nor article owner. An assignment restricts decisions to that reviewer. Native eligibility flags do not imply exact consent. There is no automatic publication, comment/queue access, withdrawal or reopening. Request notifications are queued atomically with the native review. The same live credential, reviewer, target, restore and expiry fences protect responses and data-dependent errors. An uncertain commit or withheld receipt returns `{outcome:"unknown"}`; read state before retrying. Legacy selected-article grants gain nothing automatically.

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

## Review queue and comment tools

`listEditorialReviews` independently reads the native review queue with optional `after`, `limit`, `locale`, `pending` and `assigned_to_me`. The last two are booleans; true assigned-to-me means explicitly assigned to the actual consenting user. Current account and credential selectors apply before review-ID pagination, including when restricted to one article. It returns `{items,next?}` without granting decisions or comment tools.

`listEditorialReviewComments` takes `content_id`, `revision` and optional `after`/`limit`; `appendEditorialReviewComment` takes `content_id`, `revision`, `request_id` and `body`. A comment read returns `{items,next?}`; append returns the native comment receipt, including for an exact replay. No `if_match` or ETag exists. Native draft-read plus edit-or-reviewer rules apply, including historical and terminal reviews. A site-wide request UUID may be retried only with the same actor, target and body; changing any conflicts. No article/review version, notification or publication state changes.

All three tools reject unknown/null/foreign inputs and retain 64 KiB argument parsing, 25,024-byte native append bodies, 4,000 UTF-8-byte comment text and 2 MiB replies. Live credentials and bounded source/review/comment proofs fence errors and replies, including size failures. An uncertain append returns `{outcome:"unknown",retry:"same_request_id_target_and_body"}`. Reuse that exact request ID and input after checking current state; never mint a fresh UUID to retry an uncertain append. Legacy selected-article grants do not acquire these permissions.


## Reversible article Trash tools

`trashArticle` and `restoreTrashedArticle` require independent exact consent and the current consenting user's native draft-read plus publication rights. Each takes only `content_id` and the strong article `if_match`, within a 64 KiB argument bound. Unknown, duplicate, null, actor, site, state, purge and private settings inputs are rejected. Account and credential selectors still restrict the real target; neither permission implies publishing, scheduling or permanent deletion.

Each tool returns the native role-projected Article receipt with its new `version`; use its quoted version as the next ETag. Stale calls return only `{conflict:true,etag}` after live authority checks, and a same-state command conflicts. Trash withdraws publication, cancels pending schedules and revokes previews. Restore reopens only the retained draft and native quality work. It does not republish, reschedule or restore old preview links.

Schedule-before-credential/schema/item locking, actual OAuth actor audits, current field policy and expiry/restore/revocation fences remain shared with HTTP. Replies retain the native article bound and are fenced before metadata, encoding or size failures. Only a confirmed-rollback first-schedule race can retry once internally. An unacknowledged commit/rollback or withheld committed receipt returns `{outcome:"unknown"}`. Reload current state before another command; there is no idempotent replay receipt. The shared MCP admission gate is unchanged.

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

The separate `createTaxonomyTerm` and `updateTaxonomyTerm` tools require an unrestricted site-wide operator and reject locale, type, and article selectors. Updates require `expected_state` with the current label, slug, description, and parent ID (use the all-zero UUID for a root term). Shared hierarchy changes affect every localization. Reload terms before retrying an uncertain write. The separate `deleteTaxonomyTerm` permission deletes a localization through multiple transactions: it can rewrite and republish articles and update schedules and menus. Supply the complete current snapshot. The result distinguishes complete, stale, in-use, partial and unknown outcomes and reports confirmed progress when authority still permits release. Inspect the term and affected articles before retrying a partial or unknown outcome.

## Measurement settings

The independent `getMeasurementSettings` and `setMeasurementSettings` tools share the native settings service and live site-operator checks. The read takes `{}` and returns `data` and `etag`. The write requires `if_match`, `enabled` and `measurement_id`; use the quoted ETag from the read. Credentials cannot restrict these site-wide operations by locale, type or article. Writes atomically publish the updated consent policy without granting visitor consent. A conflict returns its fenced current ETag; an `outcome: unknown` result requires reading current state before another write. No administration email is accepted or returned.

## Private media metadata tools

The independently approved `listMediaMonths`, `getImageDescription`, `getMediaRights` and `listMediaRightsHistory` tools require a current site-wide operator. These grants reject language, type and article selectors. Listing media alone does not authorize them. `listMediaMonths` takes an empty object. The other three require `version_id`; rights tools also accept `territory` (default `GLOBAL`, otherwise two uppercase letters). Rights history accepts positive integer `before` and `limit` from 1 to 100. Follow the returned `next` revision until absent, including when a page is shortened to meet the 1 MiB response bound. Description and rights revisions can be inspected without changing them or granting file delivery.

```json
{"name":"listMediaRightsHistory","arguments":{"version_id":"1cd16bc4-ce6d-4be7-a2b3-7401c7e2f7bc","territory":"GLOBAL","limit":25}}
```

Native Desk, integration keys and MCP use the same media read service. Every data response and data-dependent failure is checked against the current issuing credential, operator grant and recovery epoch before release. No tool accepts a site ID or administration email.

## Media metadata writes

`setImageDescription` and `saveMediaRights` are independent site-wide operator grants. PUT `/api/v1/media/versions/{id}/description` takes `description` (an empty string clears it); PUT `/api/v1/media/versions/{id}/rights` takes the native rights terms and optional `territory` query parameter, defaulting to GLOBAL. Both require the current strong metadata `If-Match`, initially `"0"`. MCP uses the same operation IDs with canonical `version_id`, strong `if_match`, and the native fields; rights territory is an optional argument. A stale HTTP write returns 412 with a fenced current ETag. Description whitespace/no-op, search terms, rights history, and UTC time semantics match Desk. Rights saves replace the complete terms: omitted text fields clear, omitted or null dates clear, and text fields require strings rather than null. Rights attribution uses the actual consenting actor. Locale, type and article credential restrictions are rejected. These grants never change media bytes, sharing, publication or download entitlements and do not imply a separate metadata read permission. Responses retain the bounded committed snapshot and recheck current authority and restore epoch before release. An unknown commit or post-commit receipt failure is never replayed; read current metadata through a separately authorized operation before retrying.

## Private form submission tools

Grant `listFormSubmissions` and `getFormSubmission` separately. The consenting account must retain the `forms` capability. These permissions do not imply article reads, draft creation or notification settings access. Account language restrictions apply before pagination; a personal key using the same services can further restrict language and submitted content type. Article restrictions are not supported. Returned fields retain their submitted labels while obeying current field visibility, and integer values are exact decimal strings.

`listFormSubmissions` accepts optional `limit` from 1 to 100 and the preceding `next_cursor` as `after`. `getFormSubmission` requires only `form_key` and the canonical `submission_id`. Both reject unknown or null arguments and return private responses bounded to 4 MiB. A linked draft ID is receipt metadata only. Native Desk, API keys and these tools share the same scoped service and final authority check. Draft promotion has its own write permission.

```json
{"name":"getFormSubmission","arguments":{"form_key":"contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91"}}
```

`setMediaTexts` separately grants an unrestricted site operator permission to replace a media version's alt text and caption for one content language using its current quoted revision. Both strings are required; an empty string clears that value. The locale is canonicalized and edits affect library defaults, not text already copied into article placements. After an uncertain outcome, inspect current texts in Desk before retrying. This grant does not include the native editor-readable `getMediaTexts` operation.

## Create a draft from a submission

Grant `createDraftFromFormSubmission` separately. The current account must retain both the `forms` and `content` capabilities, and its field editing permissions still apply. Language and submitted content type restrictions apply; article restrictions are not accepted. This operation creates an unpublished draft owned and edited by the actual authorizing account. It does not grant access to article reads, notification settings or `admin_email`.

Call `createDraftFromFormSubmission` with `form_key`, the canonical `submission_id`, `title`, `slug`, and optional `locale`. A legacy receipt requires a locale for its first promotion. A linked replay may omit locale; when supplied, it must match the linked content. For newer receipts, locale must match the receipt. Unknown and null properties are rejected, and arguments are limited to 4 KiB.

The response contains only `content_id` (HTTP 201 for creation or 200 for the existing link). While the receipt link exists, an explicit repeat returns the linked content ID without changing its title, slug or values. The content may since have been published or trashed. Permanent purge clears the link, allowing a later promotion to create a new draft. Current compatible schema and field permissions are enforced before creation. Commits are never internally replayed when their outcome is uncertain. After HTTP 503 `outcome-unknown` or the equivalent MCP `outcome: unknown`, inspect the current receipt in Desk or using a separate read grant before retrying. If purge or restore may have intervened, confirm that creating a new draft is intended before repeating promotion.

Approve `listLayouts` under `admin:read` for a draft reader and pass an empty arguments object. The active theme supplies layout keys and labels, sorted by key. An empty `layouts` array can mean the theme offers only its default templates or that the account and credential restrictions leave no eligible editorial scope. This grant does not allow theme selection or editing.

## Read localized media defaults

Grant `getMediaTexts` separately from `setMediaTexts`. Operators can read any site-owned version; other accounts need current native draft-read permission and can read only versions shared with editors. Account language and article restrictions retain their native capability context. Library defaults are global version metadata, not article content, so personal keys cannot attach language, content type or article selectors to this operation. The request locale selects the library text language; this does not grant article reads, edits, downloads or administration email access.

Call `getMediaTexts` with only `version_id` and `locale`. The result contains `data` with `version_id`, canonical `locale`, `alt`, `caption`, and `revision`, plus a quoted strong `etag`. Unknown, duplicate and null arguments are rejected; the argument limit is 4 KiB. A new locale returns revision 0 and empty strings.

The shared service rechecks the issuing credential, current role, recovery epoch and editor sharing before releasing the response, bounded to 64 KiB. To change defaults, obtain the separate operator-only `setMediaTexts` permission and supply the returned ETag with both new strings. Existing article placements keep their own alt text and caption. After an uncertain write, this independent read can inspect current defaults before deciding on another change.

`listGrantCapabilities` and `listManagedUserRoles` are independent, read-only site permissions for a current unrestricted operator. The first returns the built-in grant capability matrix; the second returns custom role definitions in pages, using the returned `next` as `after`. These operations do not grant account or role changes.

`createManagedUserRole`, `updateManagedUserRole`, and `deleteManagedUserRole` are separate permissions for an owner with the site-wide `users` capability. Only an administrator writes a role with capabilities the owner lacks; a role with holders cannot be deleted. Updates and deletes require the current strong role version. Capability changes end the sessions of role holders. Send the custom role ID with a literal colon in key HTTP paths, and supply an explicit capabilities array even when clearing it. After an uncertain result, read the current role before deciding whether to retry.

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
