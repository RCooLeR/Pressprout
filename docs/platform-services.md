# Platform services and operations

[Architecture overview](README.md)

This document specifies the services shared by publishing, themes, modules and the admin. The first installation may run them in one process. Their storage ownership, failure modes and access decisions remain explicit if background workers or blob storage later move elsewhere.

## Identity and request context

Resolve site and allowed host from configuration. Trust forwarding headers only from configured proxies. Establish the principal from a revocable session or a scoped API credential and attach site, actor, locale and request ID to application calls. A durable job carries an initiating actor or an explicit service identity and records which authority allows the operation. Recheck current privileges before a scheduled publish or protected delivery.

An initial local-account implementation should use an established password hashing implementation, server-side session storage, expiring single-use reset tokens and CSRF protection for cookie-authenticated writes. Rotate sessions at sign-in and privilege changes. Store API token verifiers, scopes and revocation state. Redact cookies, tokens, password-reset URLs, SMTP credentials and private form values from logs and traces. [Go Argon2](https://pkg.go.dev/golang.org/x/crypto/argon2) · [Go session management](https://github.com/alexedwards/scs) · [Go cross-origin protection](https://pkg.go.dev/net/http#CrossOriginProtection)

Capability checks live at service entry points. A role can grant editing for one locale without granting publication, theme installation, file delivery, SMTP administration or diagnostics. Evaluate membership, ownership, object visibility and field access consistently across lists, counts, actions and background jobs. For a cookie-authenticated account with a revoked role, a still-valid session identifies the actor but cannot preserve a revoked grant. Resolved capability sets are cached only under the site's `access` generation, which every role, grant or membership change advances. [WordPress object-specific capability resolution](https://developer.wordpress.org/reference/functions/map_meta_cap/)

An OpenID Connect identity becomes a desk session only through a link to a local account; a matching email address never creates one. A link binds a digest of the exact issuer and subject to one account and is made in one of two ways. A trusted local operator runs `pressprout federation link`, or the account holder starts a link from the desk after re-entering their local password. The holder's attempt pins the account, its credential version and the session that started it, expires with other sign-in attempts after five minutes, and completes only while all three still hold and no other account has that identity. Linking, like every change to how an account signs in, ends all the account's sessions. Unlinking needs the password too. [Link flow](../internal/httpapi/federation.go) · [Storage contract](../internal/storage/account_identity_test.go)

An account holder adds or changes their recovery address after a password check; the address is used only once the single-use link mailed to it is opened within 24 hours, and any later credential change cancels a pending address. A site-wide administrator can turn off another account's authenticator only after confirming their own password and a fresh code from their own authenticator. The account's sessions end and, if it has a recovery address, it receives a notice. Custom role edits sign out every holder when capabilities change; no custom role can carry `site.operate`, so built-in Administrators keep user management. These changes and the holder's link, unlink and recovery-address changes are recorded in the account audit, without passwords, codes, tokens, identities or mail addresses. [Account audit](storage.md#account-audit-recovery-address-confirmations-and-first-grants)

The site worker removes dormant sign-in and password-recovery counters 24 hours after their throttling window expires. Each pass takes up to 128 expired counters for that site and skips rows another transaction has locked. Workers can share this maintenance while processing mail and publication jobs. [Storage contract](../internal/storage/sign_in_limit_test.go)

## Request hardening and outbound calls

The signed-out desk accepts recovery requests at its configured admin origin. SQL counters allow five requests per username and thirty per client address in fifteen minutes. The confirmation endpoint has a separate limit of forty attempts per address in that window. An active request keeps its original email and expiry. Enrolled, unenrolled and unknown usernames receive the same acknowledgment. The recipient gets a single-use link in the URL fragment, which the desk removes before sending the token in a same-origin JSON request. Successful redemption commits the new password verifier, session revocation and confirmation email together. [Operator setup](../README.md#recover-access-to-the-publishing-desk) · [OWASP password recovery guidance](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html)

The desk sends its current interface language in `Accept-Language` with each recovery form. The server selects among the languages the built-in mail texts have catalogs for when it queues the reset link and independently when it queues confirmation. A client without a supported preference receives English. Asking for an outstanding link in a different language keeps the existing message and expiry. [Language selection](../internal/httpapi/recovery_language.go) · [HTTP and SMTP contract](../internal/app/password_reset_integration_test.go)

The queue encrypts reset message bodies with a deployment key shared by the server and SMTP workers. The worker checks that the mail still belongs to a current challenge before connecting and again before completing delivery. A worker reporting `recovery_key_unavailable` needs the server's current key file. If the retry window or link has expired, request a fresh email after correcting the worker configuration. Backups contain the database and its encrypted mail. Restoration discards both outstanding challenges and snapshot mailbox enrollments before service resumes. [Delivery code](../internal/mail/recovery.go) · [Storage contract](../internal/storage/account_recovery_test.go)

Servers set header, read, write and idle timeouts and cap the request body per route. Rate-limit sign-in, password reset, form submission and download-grant requests per client and per account, and answer 429 with `Retry-After`. Keep those counters in SQL when several instances serve, because a per-instance counter multiplies the limit by the instance count. The admin sends a strict Content-Security-Policy that allows only scripts the host serves and forbids framing.

An outbound request is a privilege. Webhooks, provider APIs, remote media fetches and import downloads go through one client. It allows only configured schemes and ports, resolves the host, refuses loopback, link-local and private ranges unless the operator has allowed them, and connects to the address it checked. It limits redirects, total time and response size, and never forwards credentials across a redirect. A module reaches the network only through that client and only with a declared capability. [SSRF prevention](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)

## Files, media and protected downloads

Media owns a logical file and its immutable versions. A version records its opaque storage key, byte length, checksum, detected content type and processing state. An article revision refers to a specific file version. A download package associates one or more versions with a site, entitlement, optional expiry and quota policy. Object storage permissions and the HTTP delivery policy must agree.

The offline WordPress importer derives an attachment's logical file and initial version IDs from the destination site, source key and WordPress post ID. Concurrent imports arbitrate on the version's existing primary key. Different source attachments retain separate identities even when their bytes share one checksum-named blob. On an ordinary retry the importer compares the source name and bytes with the recorded metadata and verifies the stored blob. A mismatch in the source leaves the previous version intact for reconciliation. A missing or corrupt destination blob stops the run for recovery. [Importing original files](../README.md#import-acf-images-and-files)

An operator can make an individual version selectable by draft readers on its site. The picker returns a bounded page of metadata. The editor resolves existing selections in batches of up to 100 distinct version IDs. A draft transaction checks new selections against their site, sharing state and detected type, then holds a shared lock on those versions until commit. Retraction and selection therefore have a defined order. Previously saved values stay attached to their original field occurrences, including in reordered repeater rows. Sharing a replacement version is a separate operator decision. [Media picker and import](../README.md#import-acf-images-and-files)

| Operation | Required behavior |
| --- | --- |
| Upload | Authorize within the site and enforce size limits while streaming to private staging storage. Detect type independently of the display filename and verify the checksum. Make a file version available only after its blob is complete. Reconcile interrupted uploads and orphaned blobs using a grace period. |
| Attach or replace | Validate that the version is ready and the editor may use it. Store the reference in the draft revision. A later replacement leaves existing published and historical references intact. |
| Grant a download | Check current article/package eligibility, principal, expiry and quota. Reserve quota and record a grant in one database transaction. Bind it to the intended immutable file version, audience and policy generation. A repeated request with the same idempotency key can recover the same grant. |
| Accept package terms | Present the current UTF-8 text (up to 16 KiB) to an eligible grant holder. Record one receipt per grant and version on explicit acceptance. Check the presented version again when writing the receipt. A change requires fresh acceptance from existing grant holders. Clearing the requirement preserves its history. |
| Deliver bytes | Authorize the grant before returning file bytes or metadata, including HEAD and range requests. A resumed transfer uses its existing grant. The grant is the unit counted toward quotas. A failed or partial transfer is a separate diagnostic fact. Responses are `private, no-store`, and the version checksum is the validator a resumed range presents in `If-Range`. |
| Revoke or unpublish | Invalidate the relevant entitlement or publication generation synchronously. The next request, including a resumed range, checks current eligibility. Bytes already delivered to a client are outside the server's control. |
| Retain or purge | Track references from live and retained revisions. Reclaim only blobs with no surviving references after the configured retention window. A failed deletion is retryable and remains visible to operators. |

An uploaded file never executes on the site's origin. Serve media with `X-Content-Type-Options: nosniff` and the detected type, and deliver anything a browser could run, such as HTML or SVG, as an attachment or from a separate origin without cookies.

The operator's download report reads the audit by site, package and request start time. The package's lifetime quota count and the count of grants first issued during the selected interval are distinct. A resumed transfer contributes a new request against its existing grant. GET and HEAD outcomes, ranges, unfinished requests and recorded bytes remain available for expired or revoked packages. Only an unrestricted site operator can inspect the site-wide package list and reports.

Concurrent file requests share the grant's remaining transfer allowance. Admission locks the account quota when configured, then the grant counter, and reads the package policy under a shared lock. MySQL and MariaDB also lock the existing grant by primary key before inserting the authorization audit, so both transactions acquire the grant before the package. Requests for different grants can share the package lock. The last permitted transfer consumes its use atomically and subsequent requests receive HTTP 429. [Admission transaction](../internal/storage/downloads.go) · [Concurrent HTTP contract](../internal/app/download_transfer_test.go)

An agreement receipt identifies the bearer grant. Multiple people who share a grant share its receipt. Reviewing and accepting terms consumes no additional quota and creates no transfer event. The package stores its current version and whether agreement is required, so checking file access only needs an indexed receipt lookup. Historical text and counts are available one version at a time. [Consent and update transactions](../internal/storage/download_terms.go)

Use a private local file backend for the smallest site and an S3-compatible adapter for managed deployments. Go CDK supplies a portable blob API. Verify range semantics, metadata and signing for each supported backend. Direct presigned S3 URLs are reusable until expiry and bypass per-request application authorization. Offer them only for policies that explicitly permit that behavior. Use application streaming or an authorizing gateway for strict revocation and metered access. [Go CDK blobs](https://gocloud.dev/howto/blob/) · [S3 presigned URL behavior](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html) · [WordPress Download Manager access](https://www.wpdownloadmanager.com/doc/allow-access-access-control-option/)

## Outbox, schedules and workers

An outbox row is an immutable fact from a committed domain transaction. A schedule is mutable editorial intent to run a command at a due time. A delivery is one consumer's state for one event across all of its attempts. Keep all three identities separate so canceling a schedule cannot discard a committed publication event.

Publication and withdrawal return the committed outbox ID to the editor or CLI. Moving a published article to Trash returns its withdrawal ID. Completing a schedule returns the corresponding publication ID. The per-site event endpoint reads immutable metadata and pages through the current durable consumer rows by name. Authorization is checked on each page. Scheduling, worker retries and replay retain their existing concurrency rules. The inspection endpoint performs only reads. [Operator workflow](../README.md#follow-a-publication-into-the-worker)

1. The originating transaction inserts a stable event ID, event name and schema version, site, aggregate identity, aggregate generation, timestamp and minimal payload. `content.published` identifies the locale, exact revision and publication generation. `content.unpublished` carries the locale and the new generation. Store enough information to reconstruct authorized work without copying private content into the event stream.
2. A worker claims due work with a transaction or conditional update. A claim records a lease owner, expiry and attempt token. Use the database clock for leases. Run external work outside the claim transaction. Record success or renew the lease only while the token still matches.
3. Store completion per event and consumer. Retries use backoff and a bounded attempt policy. Surface exhausted deliveries and allow authorized replay. Index and cache consumers compare publication generations so an older event cannot reverse a later withdrawal. A third-party receiver sees the same event identity across retries.
4. On shutdown, stop claiming, finish bounded work and let uncompleted leases expire. A crash can occur after an external service acts but before the worker records success. Each transport needs a policy for that ambiguity. [Transactional outbox](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html)

Built-in schedules must run on quiet sites without visitor traffic. Record due instants in UTC, retain the selected display timezone, and show overdue, canceled and failed operations in the admin. Operators need the oldest pending work age and a way to inspect the reason a given publication failed.

## Mail and forms

The mail service accepts a message intent with an idempotency key, template version, destination, sender identity, locale and initiating action. Record only the message data required for delivery, with restricted access and expiry. SMTP connections and provider API credentials resolve from operator-managed secret references. Select transport using the sender route and default connection. Provide test/simulation mode, a redacted attempt history and a controlled resend operation. Full message content, when retained, requires separate permissions and retention.

The SMTP worker records the selected connection key when it leases an intent, before contacting the relay. One attempt opens one connection. A bare sender mailbox can select a dedicated connection. Unmatched senders use the default. When the default reports a retryable failure, the next due attempt uses its configured fallback. A dedicated connection can opt into the same fallback. A connection-specific From override changes the visible sender and can also set the bounce address. Each worker loads routes and credentials at startup. Restarting with a revised configuration changes future attempts. Historical attempts retain the keys they used. [Configure sender routing](../README.md#route-mail-by-sender)

| Transport outcome | State and follow-up |
| --- | --- |
| Confirmed acceptance by the transport | Record acceptance and provider ID if available. Provider events can later report delivery or a bounce. |
| Definite transient failure before acceptance | Retry with backoff or choose the configured fallback. Keep the original message identity. |
| Definite permanent rejection | Record the reason and expose a targeted operator action. Only reroute failures covered by the configured policy. |
| Connection lost after submission with uncertain acceptance | Record an unknown outcome. Consult provider status or idempotency support when available. An operator can explicitly resend with the potential duplicate visible. |

The **Mail** desk and CLI expose a site-scoped queue with keyset pagination. A message detail reads its status, up to 20 recent transport attempts and up to 20 operator decisions in one database snapshot. A desk reconciliation checks the reviewed attempt number under the same lock that records the decision. Unknown acceptance requires an explicit resolution. An acknowledged resend retains the original Message-ID. After a native restore, queued and leased deliveries from the snapshot stay on hold until individually reconciled. [Operator commands](../README.md#route-mail-by-sender)

The built-in generic SMTP transport uses Go's SMTP client, explicit TLS configuration and quoted-printable plain text. Provider API adapters and inbound delivery notifications are additional compatibility targets. Incoming provider events will need signature verification and durable deduplication. [FluentSMTP settings](https://docs.fluentsmtp.com/fluentsmtp-settings)

Public forms reference versioned field definitions, a constrained set of writable fields and named actions. On submit, enforce rate and size limits, validate on the server, and apply the form's declared authority. A public form that creates a submission must have no implicit authority to publish an article. Use a submission ID to prevent repeated execution after a browser retry. Store a submission and its action intents together, then send notifications through the outbox. [ACF Extended forms](https://www.acf-extended.com/features/modules/forms)

## Caching

The built-in layout and managed themes share a bounded, per-instance anonymous HTML cache. Every request checks SQL for the current route and publication state before a cached representation or a 304 can be returned. A warm anonymous request uses two indexed reads. A cold render pins its article revision and theme release, and concurrent requests for that representation share the render. Anonymous pages use `Cache-Control: no-cache` and a validator derived from the rendered bytes. Requests with a Cookie, Authorization header or query string bypass storage in the anonymous cache. The fixed development theme selected by `--theme-dir` renders each request directly.

A cache holds either a value that never changes under its key or output rendered from such values. Everything mutable is a pointer: the owner of a route, the published revision, visibility, grants, the active theme and the generations below. A request reads the pointers it needs from SQL every time and uses a cache entry only when the entry's key matches what it just read. That read is the gate. Keys embed generations, so the transaction that publishes, withdraws or revokes also makes the old entries unreachable. Eviction only recovers memory, and instances need no invalidation channel between them.

| Cached value | Key | Rule |
| --- | --- | --- |
| Compiled template set | Theme generation, entry layout | Immutable. Released when no request holds that generation. |
| Schema version and field definitions | Type ID, schema version | Immutable. |
| Decoded snapshot: article and field tree | `(content_id, revision)` | Immutable. Access is checked on every use, so a cached draft is no more visible than an uncached one. |
| Rendered anonymous HTML | Site, host, locale, normalized route, publication generation, the dependency generations the page read, theme generation, style generation, content encoding | Stored only for a response to a request without a principal. Served only after the gate. |
| Resolved roles and capabilities | Principal, site, `access` generation | Dropped by any role, grant or membership change. |
| Theme assets | Digest in the URL | Cached by browsers and CDNs as immutable. |
| Featured and inline article images | Placement, article and source version in the URL | Each request checks the selected revision and the operator's approval for that placement. The JPEG digest supplies the conditional validator. |

Every key and validator also starts with the installation's cache epoch and the build version. A release can change rendered output without changing any generation, and a restore can bring back counter values that browsers and CDNs already hold. The upgrade therefore changes the build version, and the restore rotates the epoch.

A **dependency generation** is a counter for an input that many pages share. The first release keeps a small fixed set in `dependency_generations`. Each one is advanced in the transaction that changes its input. A module can register further scopes under its own namespace.

| Scope | Advanced by | Read by |
| --- | --- | --- |
| `content`, per site and locale | A publish, withdrawal, visibility change or route change in that locale. Type-schema activation and a moved or disabled type archive advance all existing content counters for the site. | Archives, feeds, sitemaps, search pages, query blocks, related-content blocks and revisions with selected public article links |
| `alternates`, per translation group | A public-state or route change of any member | Language alternates on a detail page |
| `navigation`, per site, locale and menu key or theme location | A menu edit or deletion, a publication transition of an article or term referenced by that menu, or a change of the menu a location shows; a menu's change also moves the counter of every location that shows it | The article or archive template that declares that key. The article cache reads its generation alongside settings and alternates. |
| `taxonomy`, per site and locale | A change to a term's label, slug or hierarchy | Term archives and term lists |
| `settings`, per site | Site settings (General settings included), SEO defaults, host configuration and a moved or disabled type archive | Every page |
| `access`, per site | A role, grant or membership change | Cached capability sets |

A page keys on its own publication generation and on the scopes its blocks, helpers and module contributions declared. A revision with a theme-visible ordered article selection also reads `content` so changes to a target update the links in cached HTML. Other ordinary article revisions keep their own cache keys. Output that depends on an input nobody declared is not cacheable, and a block whose dependencies cannot be enumerated safely is served uncached. The scopes are deliberately coarse. One publication re-renders every listing in its locale, which is easy to prove correct. Track individual targets only when a measured hit ratio shows that a coarse scope costs too much.

The gate costs a small constant number of indexed reads: the route joined to `published_items`, and the active theme and style generations with the dependency generations for that site, locale and translation group. It does not grow with page size, and a warm hit runs no query per block or per row. Budget it and measure it. Pointers are never cached across requests.

| Response | `Cache-Control` | Contract |
| --- | --- | --- |
| Anonymous HTML, strict policy (default) | `no-cache` | Browsers and shared caches revalidate on every use. The `ETag` is a digest of the cache key, so a matching `If-None-Match` gets 304 after the gate and without rendering. |
| Anonymous HTML, bounded policy (operator opt-in) | `public, max-age=0, s-maxage=<bound>`, optionally `stale-while-revalidate` | The bound plus any stale window is the documented withdrawal delay. An outbox consumer purges the CDN by route. A page with protected or personalized content never uses it. |
| Theme assets | `public, max-age=31536000, immutable` | The URL changes with the bytes. |
| Public article images | `public, no-cache, must-revalidate` | Recheck the approved featured or inline selection before serving bytes or returning 304. Denials and private previews use `no-store`. |
| Preview, personalized pages, admin, authenticated REST, debug output | `private, no-store` | A request that carries a session bypasses the anonymous cache. Do not vary on `Cookie`. |
| Protected downloads | `private, no-store` | Every request passes the grant check, including HEAD and ranges. |
| Redirects, 404 and 410 | The policy of the HTML they stand in for, always stated explicitly | These statuses are heuristically cacheable. Without an explicit policy a client can keep an old redirect after the slug is reclaimed. |

Collapse concurrent misses for one key into a single render per instance and cap concurrent renders, so a theme activation or a deploy cannot stampede the database. Never store an error, a partial render or a response to a request that carried a principal. Store the compressed representation with the entry and send `Vary: Accept-Encoding`. Bound every cache by bytes with a per-entry limit. Report hits, misses, bypass reasons, evictions and gate latency, and let `Cache-Status` tell an operator which layer answered. An external shared cache stores the same keys and changes nothing about the gate. Public REST reads use the same gate and validators. Every acceptance scenario must also pass with each cache disabled, because a cache may change cost and never results. [HTTP caching](https://www.rfc-editor.org/rfc/rfc9111.html) · [Stale content extensions](https://www.rfc-editor.org/rfc/rfc5861.html) · [Immutable responses](https://www.rfc-editor.org/rfc/rfc8246.html) · [Cache-Status](https://www.rfc-editor.org/rfc/rfc9211.html) · [singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight)

## Search and diagnostics

Readers open the search form from a localized archive. Results link to current canonical articles on that host in that locale, newest publication first. A public article marked `noindex` is still eligible for the site's own search. Search pages send `noindex`, `no-store` and `no-referrer`. Search terms are excluded from the built-in public render traces. Editors search the current draft title and visible body text through the article list or navigation picker, using their existing site, locale and article grants.

All words in a query must match, in any order. Input accepts up to eight distinct words and 256 UTF-8 bytes. Case and canonically equivalent accents match, diacritics remain significant, and common Ukrainian apostrophe spellings match. For example, `ЄС` finds that two-letter word, and `café` matches its decomposed spelling. The words `school` and `schools` have different entries. Each audience keeps its ordinary keyset order. Public results show matching titles and canonical links.

The debug bar captures a bounded request timeline. A developer can inspect the route, selected revision, theme and template resolution, SQL fingerprints and timings, duplicate queries by caller, slow block or module hooks, each cache decision with its hit, miss or bypass reason, outbound calls and worker links. Instrument through request context so parallel requests cannot read each other's data. Admin and REST responses can reference a trace by ID. Fetching the trace independently checks diagnostics access and site scope. Use structured logs and OpenTelemetry spans for optional export. Keep capture sampling, payload limits, access controls and retention configurable. [Query Monitor panels](https://querymonitor.com/help/index/) · [Query diagnostics](https://querymonitor.com/wordpress-debugging/database-queries/) · [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/)

For SQL, the per-request capture retains the first 16 calls and groups the first 16 distinct pairs of operation name and parameterized query fingerprint. Subsequent executions of a retained pair still contribute to its count and cumulative duration. The operator can see the total instrumented call count and how many calls fell outside these groups. Calls with different arguments can share a fingerprint.

For public module blocks, timing starts after input validation and admission to an execution slot. It ends when the registry returns a result or cancellation to the caller. Each trace groups calls to the first 16 distinct compiled module, block and version combinations. Each group records failures, cumulative time and the longest invocation. Arguments, target identities and module error text stay out of the trace. Unavailable targets and unknown block versions contribute to the omitted-block count.

The operator desk retrieves compact summaries from `GET /api/v1/diagnostics?view=summary`. Expanding a record requests `GET /api/v1/diagnostics/{id}` and rechecks the current site-wide operator grant. The full list remains available at `GET /api/v1/diagnostics`. Each process has its own bounded store with configurable capacity and retrieval lifetime. [Server settings and trace fields](../README.md#inspect-request-diagnostics)

| Signal | Operational question |
| --- | --- |
| Readiness and migration state | Can this version serve requests against the active schema and package generation? |
| Oldest due job, active claims and exhausted deliveries | Is a scheduled publication, mail message or integration stuck? |
| SQL latency by operation, duplicate fingerprints and pool wait | Which subsystem made this request slow? |
| Cache hit ratio, gate latency, evictions and bypass reasons | Is each cache earning its memory, and why did this response skip it? |
| Blob failures and missing referenced versions | Can a reader retrieve the exact published attachment? |
| Audit trail | Who changed a role, published a revision, activated a package, or replayed a delivery? |

Use bounded labels for metrics. Put per-request, per-user and per-content identifiers only in restricted traces or audit records where justified. Keep audit records independently of disposable debug traces.

## Personal data

Signed-in users can download their own site account through `GET /api/v1/session/export` or **Export my account** in the desk. Version 1 includes the profile, current grant, effective capabilities, active session count and expiry range, and the user's attributed download package limits and usage. A repeatable-read transaction selects the subject from the presented session and reads its data consistently. The private JSON attachment has a fixed filename. [Account export](../internal/storage/account_export.go) · [HTTP contract](../internal/app/account_export_test.go)

During download the server streams quota rows in package order from that snapshot. Memory use stays bounded as the account acquires more packages. A metadata-only HEAD request skips the quota query. [Download handler](../internal/httpapi/account_export.go)

Private profile field groups have a separate export. The session selects the account for every catalog page and attachment. Only groups the site saved for this account appear, including a group the operator saved empty. Each attachment contains the group's definition and typed values. Account erasure removes the values and site-owned definitions remain available for other accounts. [Profile field export](../internal/httpapi/user_fields.go)

Sessions, form submissions, mail intents, download grants, traces and audit entries hold personal data. Give each a retention period, and support export and erasure for one person. Revisions, audit entries and events refer to a person only by principal ID. Erasure replaces that principal's profile with a tombstone and keeps the ID, so history stays intact without naming anyone.

Account erasure uses immutable site and user IDs. The local `user erase` command clears the login, password verifier, role, editorial scope and account-name sign-in counter. It deletes the user's sessions and their preview grants in the same transaction. The retained ID and erasure time support historical attribution and idempotent replay. A later account may reuse the login with a new identity. The operator must keep an active site administrator and transfer or complete pending withdrawals the subject owns. Otherwise a page could remain public after its approved end time. Restoring a backup taken before erasure requires replaying the site's subsequent erasures before reopening it. Visitor comments, form receipts and mail addresses require their own ownership checks. [Operator procedure](../README.md#erase-a-site-account) · [Storage contract](../internal/storage/account_erasure_test.go)

Personal data inside editorial content is removed by redaction. Redaction is an authorized, audited operation that blanks named fields in named revisions and records that it did so. It is the one sanctioned exception to revision immutability. Redacting a published revision advances its publication generation, so cached output and external indexes follow. [WordPress privacy tools](https://developer.wordpress.org/plugins/privacy/)

## Operator interface and configuration

The CLI exposes public serving, account administration, schema and content operations, theme releases, scheduling, per-consumer event processing and mail reconciliation. Local publishing commands use trusted operator access. HTTP requests to the publishing desk use revocable sessions and site-scoped grants. [Runnable examples](../README.md#try-the-prototype)

| Command | Purpose |
| --- | --- |
| `serve` | Serve published pages, the editorial REST API and embedded desk, plus private previews on a separate configured host. Health and readiness use the operations listener. |
| `worker` | Outbox deliveries, schedules and reconciliation, without HTTP. |
| `migrate` | Core and module schema migrations, resumable data upgrades and optional registration of a type definition. Safe to rerun. |
| `schema show`, `schema update` | Inspect a registered type and any pending update. Apply or resume a compatible field definition using its expected version. |
| `schema export`, `schema import` | Transfer one active content type between supported engines using the same JSON file as the publishing desk. Preview conflicts and apply against the destination's observed version. |
| `content create`, `save`, `publish`, `unpublish`, `status` | Write or inspect content through a local CLI. Writes take JSON files, and changes to an existing item require the current version. |
| `check` | Currently checks database connectivity, server version and schema readiness. File store and package validation are planned. |
| `healthcheck` | Probe a running instance, so a container needs no extra tool. |
| `theme` | Install and validate an immutable release, activate it for a site, inspect the current generation and roll back. |
| `schedule`, `outbox`, `mail` | Schedule a revision, replay a failed consumer, inspect a mail intent and reconcile uncertain SMTP acceptance. |
| `module` | Planned module lifecycle and compatibility management. |
| `backup`, `restore`, `restore finish` | Capture the whole database, private blobs, installed themes and compiled module inventory. A validated restore remains in maintenance until the operator reconciles external deliveries and finishes recovery. [Operator procedure](../README.md#back-up-and-restore-an-installation) |
| `import` | Inventory, map, materialize and validate a WordPress export, resumable from its checkpoint. |
| `user` | Create the first administrator and recover access when the admin is unreachable. |

Whatever the process needs before it can reach the database is configuration. Everything else is a setting. Configuration comes from flags with `PRESSPROUT_` environment sources or from one strict file, is validated at startup and rejects unknown keys. A secret is read from the file that a `*_FILE` option names and is never stored in SQL. Settings an administrator edits at runtime, such as hosts, mail routing and SEO defaults, are site-scoped rows in SQL, and a change advances the `settings` generation.

Health and readiness answer on the separate operations listener at `/healthz` and `/readyz`. The operations listener defaults to `127.0.0.1:8081` and can be set with `--ops-listen` or `PRESSPROUT_OPS_LISTEN`. `healthcheck` probes readiness and exits with an error if the endpoint fails. The planned `/metrics` endpoint also belongs on the operations listener.

## Deployment, upgrade and restore

- **Single instance.** Run behind HTTPS with a configured public origin, persistent database and private file location. The server can also run the background loop. Embedded admin assets are versioned with the binary. A schema-managing account can be used for installation and upgrades. Runtime requests use a narrower database account.
- **Multiple instances.** Share the SQL database, blob backend and immutable theme generations. Activate a package only after every serving instance can access that generation. Coordinate jobs with database leases. Each instance checks authoritative publication and access state before using local caches. Generation-keyed entries need no invalidation message between instances.
- **Upgrade.** Verify package/API compatibility and the target database line, back up, apply expand/backfill migrations with recorded progress, then activate new readers. Readiness reports incompatible schema or missing assets, and `serve` refuses to start against a schema behind or ahead of its build. Finish any outstanding data conversion before starting the new application. A previous binary can be restored only if the retained database and package contracts are compatible.
- **Back up.** Capture a consistent database snapshot and matching immutable blob versions, theme/module artifacts and manifest checksums. Keep operator secrets in their own managed backup path. Hold blob reclamation until backup inventory has completed.
- **Restore.** Start in maintenance mode with outbound delivery and schedules paused. Validate schema, retained package generation, file checksums, revision references and route ownership. Reconcile outbox delivery state before releasing mail and webhooks. A database snapshot may predate a message already accepted externally. The Pressprout restore command creates a fresh shared cache epoch before importing. An operator restoring a snapshot with external tools must rotate the epoch across all serving instances. Purge external caches and rebuild external indexes from the restored state. Re-enable workers and public serving after the operator verifies the recovered state.

Acceptance exercises include two callers competing for one download grant, an interrupted upload, a lost SMTP acknowledgment, revocation before a range request, a private document removed during index lag, and restoration onto a fresh installation. Cache exercises include a withdrawal committed while a second instance holds the page warm, a conditional request that presents the withdrawn page's validator, many concurrent misses for one route, a menu edit, a reclaimed slug behind an old redirect, and a restore that reuses earlier generation values. Record expected state at each boundary so recovery can be verified without consulting an external service's live data.
