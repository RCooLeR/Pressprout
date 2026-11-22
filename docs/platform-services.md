# Platform services and operations

[Architecture overview](README.md)

This document specifies the services shared by publishing, themes, modules and the admin. The first installation may run them in one process. Their storage ownership, failure modes and access decisions remain explicit if background workers or blob storage later move elsewhere.

## Identity and request context

Resolve site and allowed host from configuration. Trust forwarding headers only from configured proxies. Establish the principal from a revocable session or a scoped API credential and attach site, actor, locale and request ID to application calls. A durable job carries an initiating actor or an explicit service identity and records which authority allows the operation. Recheck current privileges before a scheduled publish or protected delivery.

An initial local-account implementation should use an established password hashing implementation, server-side session storage, expiring single-use reset tokens and CSRF protection for cookie-authenticated writes. Rotate sessions at sign-in and privilege changes. Store API token verifiers, scopes and revocation state. Redact cookies, tokens, password-reset URLs, SMTP credentials and private form values from logs and traces. [Go Argon2](https://pkg.go.dev/golang.org/x/crypto/argon2) · [Go session management](https://github.com/alexedwards/scs) · [Go cross-origin protection](https://pkg.go.dev/net/http#CrossOriginProtection)

Capability checks live at service entry points. A role can grant editing for one locale without granting publication, theme installation, file delivery, SMTP administration or diagnostics. Evaluate membership, ownership, object visibility and field access consistently across lists, counts, actions and background jobs. For a cookie-authenticated account with a revoked role, a still-valid session identifies the actor but cannot preserve a revoked grant. Resolved capability sets are cached only under the site's `access` generation, which every role, grant or membership change advances. [WordPress object-specific capability resolution](https://developer.wordpress.org/reference/functions/map_meta_cap/)

## Request hardening and outbound calls

Servers set header, read, write and idle timeouts and cap the request body per route. Rate-limit sign-in, password reset, form submission and download-grant requests per client and per account, and answer 429 with `Retry-After`. Keep those counters in SQL when several instances serve, because a per-instance counter multiplies the limit by the instance count. The admin sends a strict Content-Security-Policy that allows only scripts the host serves and forbids framing.

An outbound request is a privilege. Webhooks, provider APIs, remote media fetches and import downloads go through one client. It allows only configured schemes and ports, resolves the host, refuses loopback, link-local and private ranges unless the operator has allowed them, and connects to the address it checked. It limits redirects, total time and response size, and never forwards credentials across a redirect. A module reaches the network only through that client and only with a declared capability. [SSRF prevention](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)

## Files, media and protected downloads

Media owns a logical file and its immutable versions. A version records its opaque storage key, byte length, checksum, detected content type and processing state. An article revision refers to a specific file version. A download package associates one or more versions with a site, entitlement, optional expiry and quota policy. Object storage permissions and the HTTP delivery policy must agree.

| Operation | Required behavior |
| --- | --- |
| Upload | Authorize within the site and enforce size limits while streaming to private staging storage. Detect type independently of the display filename and verify the checksum. Make a file version available only after its blob is complete. Reconcile interrupted uploads and orphaned blobs using a grace period. |
| Attach or replace | Validate that the version is ready and the editor may use it. Store the reference in the draft revision. A later replacement leaves existing published and historical references intact. |
| Grant a download | Check current article/package eligibility, principal, expiry and quota. Reserve quota and record a grant in one database transaction. Bind it to the intended immutable file version, audience and policy generation. A repeated request with the same idempotency key can recover the same grant. |
| Deliver bytes | Authorize the grant before returning file bytes or metadata, including HEAD and range requests. A resumed transfer uses its existing grant. The grant is the unit counted toward quotas. A failed or partial transfer is a separate diagnostic fact. Responses are `private, no-store`, and the version checksum is the validator a resumed range presents in `If-Range`. |
| Revoke or unpublish | Invalidate the relevant entitlement or publication generation synchronously. The next request, including a resumed range, checks current eligibility. Bytes already delivered to a client are outside the server's control. |
| Retain or purge | Track references from live and retained revisions. Reclaim only blobs with no surviving references after the configured retention window. A failed deletion is retryable and remains visible to operators. |

An uploaded file never executes on the site's origin. Serve media with `X-Content-Type-Options: nosniff` and the detected type, and deliver anything a browser could run, such as HTML or SVG, as an attachment or from a separate origin without cookies.

Use a private local file backend for the smallest site and an S3-compatible adapter for managed deployments. Go CDK supplies a portable blob API. Verify range semantics, metadata and signing for each supported backend. Direct presigned S3 URLs are reusable until expiry and bypass per-request application authorization. Offer them only for policies that explicitly permit that behavior. Use application streaming or an authorizing gateway for strict revocation and metered access. [Go CDK blobs](https://gocloud.dev/howto/blob/) · [S3 presigned URL behavior](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html) · [WordPress Download Manager access](https://www.wpdownloadmanager.com/doc/allow-access-access-control-option/)

## Outbox, schedules and workers

An outbox row is an immutable fact from a committed domain transaction. A schedule is mutable editorial intent to run a command at a due time. A delivery is one consumer's state for one event across all of its attempts. Keep all three identities separate so canceling a schedule cannot discard a committed publication event.

1. The originating transaction inserts a stable event ID, event name and schema version, site, aggregate identity, aggregate generation, timestamp and minimal payload. `content.published` identifies the locale, exact revision and publication generation. `content.unpublished` carries the locale and the new generation. Store enough information to reconstruct authorized work without copying private content into the event stream.
2. A worker claims due work with a transaction or conditional update. A claim records a lease owner, expiry and attempt token. Use the database clock for leases. Run external work outside the claim transaction. Record success or renew the lease only while the token still matches.
3. Store completion per event and consumer. Retries use backoff and a bounded attempt policy. Surface exhausted deliveries and allow authorized replay. Index and cache consumers compare publication generations so an older event cannot reverse a later withdrawal. A third-party receiver sees the same event identity across retries.
4. On shutdown, stop claiming, finish bounded work and let uncompleted leases expire. A crash can occur after an external service acts but before the worker records success. Each transport needs a policy for that ambiguity. [Transactional outbox](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html)

Built-in schedules must run on quiet sites without visitor traffic. Record due instants in UTC, retain the selected display timezone, and show overdue, canceled and failed operations in the admin. Operators need the oldest pending work age and a way to inspect the reason a given publication failed.

## Mail and forms

The mail service accepts a message intent with an idempotency key, template version, destination, sender identity, locale and initiating action. Record only the message data required for delivery, with restricted access and expiry. SMTP connections and provider API credentials resolve from operator-managed secret references. Select transport using the sender route and default connection. Provide test/simulation mode, a redacted attempt history and a controlled resend operation. Full message content, when retained, requires separate permissions and retention.

| Transport outcome | State and follow-up |
| --- | --- |
| Confirmed acceptance by the transport | Record acceptance and provider ID if available. Provider events can later report delivery or a bounce. |
| Definite transient failure before acceptance | Retry with backoff or choose the configured fallback. Keep the original message identity. |
| Definite permanent rejection | Record the reason and expose a targeted operator action. Only reroute failures covered by the configured policy. |
| Connection lost after submission with uncertain acceptance | Record an unknown outcome. Consult provider status or idempotency support when available. An operator can explicitly resend with the potential duplicate visible. |

Verify signatures on inbound provider notifications and deduplicate provider event IDs. Keep security-sensitive messages out of message-body logs. For SMTP and MIME, go-mail provides message composition and transport support. Provider APIs are separate adapters with explicitly declared delivery-status capabilities. [FluentSMTP settings](https://docs.fluentsmtp.com/fluentsmtp-settings) · [go-mail](https://github.com/wneessen/go-mail)

Public forms reference versioned field definitions, a constrained set of writable fields and named actions. On submit, enforce rate and size limits, validate on the server, and apply the form's declared authority. A public form that creates a submission must have no implicit authority to publish an article. Use a submission ID to prevent repeated execution after a browser retry. Store a submission and its action intents together, then send notifications through the outbox. [ACF Extended forms](https://www.acf-extended.com/features/modules/forms)

## Caching

A cache holds either a value that never changes under its key or output rendered from such values. Everything mutable is a pointer: the owner of a route, the published revision, visibility, grants, the active theme and the generations below. A request reads the pointers it needs from SQL every time and uses a cache entry only when the entry's key matches what it just read. That read is the gate. Keys embed generations, so the transaction that publishes, withdraws or revokes also makes the old entries unreachable. Eviction only recovers memory, and instances need no invalidation channel between them.

| Cached value | Key | Rule |
| --- | --- | --- |
| Compiled template set | Theme generation, entry layout | Immutable. Released when no request holds that generation. |
| Schema version and field definitions | Type ID, schema version | Immutable. |
| Decoded snapshot: article and field tree | `(content_id, revision)` | Immutable. Access is checked on every use, so a cached draft is no more visible than an uncached one. |
| Rendered anonymous HTML | Site, host, locale, normalized route, publication generation, the dependency generations the page read, theme generation, style generation, content encoding | Stored only for a response to a request without a principal. Served only after the gate. |
| Resolved roles and capabilities | Principal, site, `access` generation | Dropped by any role, grant or membership change. |
| Theme assets and public media versions | Digest or version in the URL | Cached by browsers and CDNs as immutable. |

Every key and validator also starts with the installation's cache epoch and the build version. A release can change rendered output without changing any generation, and a restore can bring back counter values that browsers and CDNs already hold. The upgrade therefore changes the build version, and the restore rotates the epoch.

A **dependency generation** is a counter for an input that many pages share. The first release keeps a small fixed set in `dependency_generations`. Each one is advanced in the transaction that changes its input. A module can register further scopes under its own namespace.

| Scope | Advanced by | Read by |
| --- | --- | --- |
| `content`, per site and locale | A publish, withdrawal, visibility change or route change in that locale | Archives, feeds, sitemaps, search pages, query blocks and related-content blocks |
| `alternates`, per translation group | A public-state or route change of any member | Language alternates on a detail page |
| `navigation`, per site and locale | A menu edit, or a public-state or route change of an item a menu links to | Pages that render that menu |
| `taxonomy`, per site and locale | A change to a term's label, slug or hierarchy | Term archives and term lists |
| `settings`, per site | Site settings, SEO defaults and host configuration | Every page |
| `access`, per site | A role, grant or membership change | Cached capability sets |

A page keys on its own publication generation and on the scopes its blocks, helpers and module contributions declared. A plain article with no listing or related-content block does not read `content`. Output that depends on an input nobody declared is not cacheable, and a block whose dependencies cannot be enumerated safely is served uncached. The scopes are deliberately coarse. One publication re-renders every listing in its locale, which is easy to prove correct. Track individual targets only when a measured hit ratio shows that a coarse scope costs too much.

The gate costs a small constant number of indexed reads: the route joined to `published_items`, and the active theme and style generations with the dependency generations for that site, locale and translation group. It does not grow with page size, and a warm hit runs no query per block or per row. Budget it and measure it. Pointers are never cached across requests.

| Response | `Cache-Control` | Contract |
| --- | --- | --- |
| Anonymous HTML, strict policy (default) | `no-cache` | Browsers and shared caches revalidate on every use. The `ETag` is a digest of the cache key, so a matching `If-None-Match` gets 304 after the gate and without rendering. |
| Anonymous HTML, bounded policy (operator opt-in) | `public, max-age=0, s-maxage=<bound>`, optionally `stale-while-revalidate` | The bound plus any stale window is the documented withdrawal delay. An outbox consumer purges the CDN by route. A page with protected or personalized content never uses it. |
| Theme assets and public media versions | `public, max-age=31536000, immutable` | The URL changes with the bytes. |
| Preview, personalized pages, admin, authenticated REST, debug output | `private, no-store` | A request that carries a session bypasses the anonymous cache. Do not vary on `Cookie`. |
| Protected downloads | `private, no-store` | Every request passes the grant check, including HEAD and ranges. |
| Redirects, 404 and 410 | The policy of the HTML they stand in for, always stated explicitly | These statuses are heuristically cacheable. Without an explicit policy a client can keep an old redirect after the slug is reclaimed. |

Collapse concurrent misses for one key into a single render per instance and cap concurrent renders, so a theme activation or a deploy cannot stampede the database. Never store an error, a partial render or a response to a request that carried a principal. Store the compressed representation with the entry and send `Vary: Accept-Encoding`. Bound every cache by bytes with a per-entry limit. Report hits, misses, bypass reasons, evictions and gate latency, and let `Cache-Status` tell an operator which layer answered. An external shared cache stores the same keys and changes nothing about the gate. Public REST reads use the same gate and validators. Every acceptance scenario must also pass with each cache disabled, because a cache may change cost and never results. [HTTP caching](https://www.rfc-editor.org/rfc/rfc9111.html) · [Stale content extensions](https://www.rfc-editor.org/rfc/rfc5861.html) · [Immutable responses](https://www.rfc-editor.org/rfc/rfc8246.html) · [Cache-Status](https://www.rfc-editor.org/rfc/rfc9211.html) · [singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight)

## Search and diagnostics

Start with a database-backed public search index or query over published records. Keep editorial search separately authorized. Projection consumers can trail the database after publication. Before returning a hit, snippet, count or facet, ensure it is eligible for that audience and generation. For an external search engine, over-fetch and authorize candidates as needed, and omit counts that cannot be computed with the same access policy. Rebuild indexes from authoritative published state and switch generations after validation.

The debug bar captures a bounded request timeline. A developer can inspect the route, selected revision, theme and template resolution, SQL fingerprints and timings, duplicate queries by caller, slow block or module hooks, each cache decision with its hit, miss or bypass reason, outbound calls and worker links. Instrument through request context so parallel requests cannot read each other's data. Admin and REST responses can reference a trace by ID. Fetching the trace independently checks diagnostics access and site scope. Use structured logs and OpenTelemetry spans for optional export. Keep capture sampling, payload limits, access controls and retention configurable. [Query Monitor panels](https://querymonitor.com/help/index/) · [Query diagnostics](https://querymonitor.com/wordpress-debugging/database-queries/) · [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/)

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

Sessions, form submissions, mail intents, download grants, traces and audit entries hold personal data. Give each a retention period, and support export and erasure for one person. Revisions, audit entries and events refer to a person only by principal ID. Erasure replaces that principal's profile with a tombstone and keeps the ID, so history stays intact without naming anyone.

Personal data inside editorial content is removed by redaction. Redaction is an authorized, audited operation that blanks named fields in named revisions and records that it did so. It is the one sanctioned exception to revision immutability. Redacting a published revision advances its publication generation, so cached output and external indexes follow. [WordPress privacy tools](https://developer.wordpress.org/plugins/privacy/)

## Operator interface and configuration

One executable carries every role. The command names are proposals until the first release freezes them. Every command goes through the same application services, permissions and audit as the admin.

| Command | Purpose |
| --- | --- |
| `serve` | Public site, admin and REST. Also runs the worker loop unless a worker-only instance exists. |
| `worker` | Outbox deliveries, schedules and reconciliation, without HTTP. |
| `migrate` | Core and module migrations, then pending type provisioning and backfills. Safe to rerun. |
| `check` | Validate configuration, database line, schema state including a failed migration, file store access and package generations without serving. |
| `healthcheck` | Probe a running instance, so a container needs no extra tool. |
| `theme`, `module` | Install, validate, activate and roll back packages. |
| `backup`, `restore` | Produce and verify the backup set described below. Restore starts in maintenance mode. |
| `import` | Inventory, map, materialize and validate a WordPress export, resumable from its checkpoint. |
| `user` | Create the first administrator and recover access when the admin is unreachable. |

Whatever the process needs before it can reach the database is configuration. Everything else is a setting. Configuration comes from flags with `PRESSPROUT_` environment sources or from one strict file, is validated at startup and rejects unknown keys. A secret is read from the file that a `*_FILE` option names and is never stored in SQL. Settings an administrator edits at runtime, such as hosts, mail routing and SEO defaults, are site-scoped rows in SQL, and a change advances the `settings` generation.

Health, readiness and metrics answer on a separate operations address as `/healthz`, `/readyz` and `/metrics`, so they neither collide with content routes nor reach visitors. Readiness is the first signal in the table above.

## Deployment, upgrade and restore

- **Single instance.** Run behind HTTPS with a configured public origin, persistent database and private file location. The server can also run the background loop. Embedded admin assets are versioned with the binary. A schema-managing account can be used for installation and upgrades. Runtime requests use a narrower database account.
- **Multiple instances.** Share the SQL database, blob backend and immutable theme generations. Activate a package only after every serving instance can access that generation. Coordinate jobs with database leases. Each instance checks authoritative publication and access state before using local caches. Generation-keyed entries need no invalidation message between instances.
- **Upgrade.** Verify package/API compatibility and the target database line, back up, apply expand/backfill migrations with recorded progress, then activate new readers. Readiness reports incompatible schema or missing assets, and `serve` refuses to start against a schema behind or ahead of its build. Resume incomplete provisioning before declaring the upgrade complete. A previous binary can be restored only if the retained database and package contracts are compatible.
- **Back up.** Capture a consistent database snapshot and matching immutable blob versions, theme/module artifacts and manifest checksums. Keep operator secrets in their own managed backup path. Hold blob reclamation until backup inventory has completed.
- **Restore.** Start in maintenance mode with outbound delivery and schedules paused. Validate schema, retained package generation, file checksums, revision references and route ownership. Reconcile outbox delivery state before releasing mail and webhooks. A database snapshot may predate a message already accepted externally. Restored generation counters can repeat values that browsers, CDNs and external indexes already hold, so rotate the cache epoch, purge external caches and rebuild external indexes from the restored state. Re-enable workers and public serving after the operator verifies the recovered state.

Acceptance exercises include two callers competing for one download grant, an interrupted upload, a lost SMTP acknowledgment, revocation before a range request, a private document removed during index lag, and restoration onto a fresh installation. Cache exercises include a withdrawal committed while a second instance holds the page warm, a conditional request that presents the withdrawn page's validator, many concurrent misses for one route, a menu edit, a reclaimed slug behind an old redirect, and a restore that reuses earlier generation values. Record expected state at each boundary so recovery can be verified without consulting an external service's live data.
