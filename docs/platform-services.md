# Platform services and operations

[Architecture overview](README.md)

This document specifies the services shared by publishing, themes, modules and the admin. The first installation may run them in one process. Their storage ownership, failure modes and access decisions remain explicit if background workers or blob storage later move elsewhere.

## Identity and request context

Resolve site and allowed host from configuration. Trust forwarding headers only from configured proxies. Establish the principal from a revocable session or a scoped API credential and attach site, actor, locale and request ID to application calls. A durable job carries an initiating actor or an explicit service identity and records which authority allows the operation. Recheck current privileges before a scheduled publish or protected delivery.

An initial local-account implementation should use an established password hashing implementation, server-side session storage, expiring single-use reset tokens and CSRF protection for cookie-authenticated writes. Rotate sessions at sign-in and privilege changes. Store API token verifiers, scopes and revocation state. Redact cookies, tokens, password-reset URLs, SMTP credentials and private form values from logs and traces. [Go Argon2](https://pkg.go.dev/golang.org/x/crypto/argon2) · [Go session management](https://github.com/alexedwards/scs)

Capability checks live at service entry points. A role can grant editing for one locale without granting publication, theme installation, file delivery, SMTP administration or diagnostics. Evaluate membership, ownership, object visibility and field access consistently across lists, counts, actions and background jobs. For a cookie-authenticated account with a revoked role, a still-valid session identifies the actor but cannot preserve a revoked grant. [WordPress object-specific capability resolution](https://developer.wordpress.org/reference/functions/map_meta_cap/)

## Files, media and protected downloads

Media owns a logical file and its immutable versions. A version records its opaque storage key, byte length, checksum, detected content type and processing state. An article revision refers to a specific file version. A download package associates one or more versions with a site, entitlement, optional expiry and quota policy. Object storage permissions and the HTTP delivery policy must agree.

| Operation | Required behavior |
| --- | --- |
| Upload | Authorize within the site and enforce size limits while streaming to private staging storage. Detect type independently of the display filename and verify the checksum. Make a file version available only after its blob is complete. Reconcile interrupted uploads and orphaned blobs using a grace period. |
| Attach or replace | Validate that the version is ready and the editor may use it. Store the reference in the draft revision. A later replacement leaves existing published and historical references intact. |
| Grant a download | Check current article/package eligibility, principal, expiry and quota. Reserve quota and record a grant in one data transaction. Bind it to the intended immutable file version, audience and policy generation. A repeated request with the same idempotency key can recover the same grant. |
| Deliver bytes | Authorize the grant before returning file bytes or metadata, including HEAD and range requests. A resumed transfer uses its existing grant. Agree on a grant as the unit counted toward quotas. A failed or partial transfer is a separate diagnostic fact. |
| Revoke or unpublish | Invalidate the relevant entitlement or publication generation synchronously. The next request, including a resumed range, checks current eligibility. Bytes already delivered to a client are outside the server's control. |
| Retain or purge | Track references from live and retained revisions. Reclaim only blobs with no surviving references after the configured retention window. A failed deletion is retryable and remains visible to operators. |

Use a private local file backend for the smallest site and an S3-compatible adapter for managed deployments. Go CDK supplies a portable blob API. Verify range semantics, metadata and signing for each supported backend. Direct presigned S3 URLs are reusable until expiry and bypass per-request application authorization. Offer them only for policies that explicitly permit that behavior. Use application streaming or an authorizing gateway for strict revocation and metered access. [Go CDK blobs](https://gocloud.dev/howto/blob/) · [S3 presigned URL behavior](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html) · [WordPress Download Manager access](https://www.wpdownloadmanager.com/doc/allow-access-access-control-option/)

## Outbox, schedules and workers

An outbox row is an immutable fact from a committed domain transaction. A schedule is mutable editorial intent to run a command at a due time. A delivery is one consumer's attempt to act on an event. Keep all three identities separate so canceling a schedule cannot discard a committed publication event.

1. The originating transaction inserts a stable event ID, event name and schema version, site, aggregate identity, aggregate generation, timestamp and minimal payload. Publication identifies the locale and exact revision. Store enough information to reconstruct authorized work without copying private content into the event stream.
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

## Search, cache and diagnostics

Start with a database-backed public search index or query over published records. Keep editorial search separately authorized. Projection consumers can trail the database after publication. Before returning a hit, snippet, count or facet, ensure it is eligible for that audience and generation. For an external search engine, over-fetch and authorize candidates as needed, and omit counts that cannot be computed with the same access policy. Rebuild indexes from authoritative published state and switch generations after validation.

Cache parsed templates independently of rendered HTML. Anonymous HTML may use a cached representation after checking current site, route, locale, theme generation, publication generation and access. Track dependencies such as related content, terms, menus and alternate-language links. Serve uncached when a block's dependencies cannot be enumerated safely. Preview, personalized HTML, protected downloads and privileged diagnostics use private delivery policies.

The debug bar captures a bounded request timeline. A developer can inspect the route, selected revision, theme and template resolution, SQL fingerprints and timings, duplicate queries by caller, slow block or module hooks, cache decisions, outbound calls and worker links. Instrument through request context so parallel requests cannot read each other's data. Admin and REST responses can reference a trace by ID. Fetching the trace independently checks diagnostics access and site scope. Use structured logs and OpenTelemetry spans for optional export. Keep capture sampling, payload limits, access controls and retention configurable. [Query Monitor panels](https://querymonitor.com/help/index/) · [Query diagnostics](https://querymonitor.com/wordpress-debugging/database-queries/) · [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/)

| Signal | Operational question |
| --- | --- |
| Readiness and migration state | Can this version serve requests against the active schema and package generation? |
| Oldest due job, active claims and exhausted deliveries | Is a scheduled publication, mail message or integration stuck? |
| SQL latency by operation, duplicate fingerprints and pool wait | Which subsystem made this request slow? |
| Blob failures and missing referenced versions | Can a reader retrieve the exact published attachment? |
| Audit trail | Who changed a role, published a revision, activated a package, or replayed a delivery? |

Use bounded labels for metrics. Put per-request, per-user and per-content identifiers only in restricted traces or audit records where justified. Keep audit records independently of disposable debug traces.

## Deployment, upgrade and restore

- **Single instance.** Run behind HTTPS with a configured public origin, persistent database and private file location. The server can also run the background loop. Embedded admin assets are versioned with the binary. A schema-managing account can be used for installation and upgrades. Runtime requests use a narrower database account.
- **Multiple instances.** Share the SQL database, blob backend and immutable theme generations. Activate a package only after every serving instance can access that generation. Coordinate jobs with database leases. Each instance checks authoritative publication and access state before using local caches.
- **Upgrade.** Verify package/API compatibility and the target database line, back up, apply expand/backfill migrations with recorded progress, then activate new readers. Readiness reports incompatible schema or missing assets. Resume incomplete provisioning before declaring the upgrade complete. A previous binary can be restored only if the retained database and package contracts are compatible.
- **Back up.** Capture a consistent database snapshot and matching immutable blob versions, theme/module artifacts and manifest checksums. Keep operator secrets in their own managed backup path. Hold blob reclamation until backup inventory has completed.
- **Restore.** Start in maintenance mode with outbound delivery and schedules paused. Validate schema, retained package generation, file checksums, revision references and route ownership. Reconcile outbox delivery state before releasing mail and webhooks. A database snapshot may predate a message already accepted externally. Re-enable workers and public serving after the operator verifies the recovered state.

Acceptance exercises include two callers competing for one download grant, an interrupted upload, a lost SMTP acknowledgment, revocation before a range request, a private document removed during index lag, and restoration onto a fresh installation. Record expected state at each boundary so recovery can be verified without consulting an external service's live data.
