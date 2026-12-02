# Personal integration keys

Personal integration keys are an owner-managed server-to-server credential for saved-article operations: read a private draft with GET (or HEAD) /api/v1/content/{id}, save its versioned draft with PUT on the same path, or explicitly read retained history with GET (or HEAD) /api/v1/content/{id}/revisions and /api/v1/content/{id}/revisions/{revision}. They do not publish articles, create drafts, browse the content registry, read/select private media, manage keys, or authorize MCP tools. Other admin operations continue to use their existing credential paths. The operation catalog records this limited support; its metadata does not authorize requests.

## Issue and manage

In Desk, open your profile's integration keys section. Only the owner can create, rotate or reduce a key. An operator may inspect bounded key metadata and revoke another owner's key from that user's detail; an operator cannot mint or rotate a credential for someone else. Existing session and CSRF requirements protect these lifecycle operations, and native storage rechecks the actual session, current actor grant, owner credential generation and restore epoch.

Choose an explicit expiry no later than 90 days ahead. There are fixed limits of 25 unrevoked keys per owner and 1,000 per site, plus retained-row limits of 250 per owner and 10,000 per site. Transactional site admission enforces these limits across processes. Expired or generation-invalid keys may occupy admission capacity until bounded maintenance retires them; issuance also performs bounded cleanup. Revoked rows remain available for 90 days after retirement before bounded maintenance removes them. History cleanup is gradual, rather than a promise that every row disappears at its exact deadline.

The credential is shown once after a successful create or rotation. Store it in the integrating service's secret manager; do not put it in browser code, URLs, source control, screenshots or logs. Listing keys never returns credentials or digests. The canonical credential format is ppk1_<UUID>_<43-character base64url secret>; the random secret has 32 bytes of entropy. Storage retains its SHA-256 verifier, never the credential. The UUID identifies a candidate row and grants no authority by itself.

Rotation atomically replaces the verifier under the same key identity and increments its version, with no overlap between the old and new secret. It preserves the scope and expiry. Reduction may remove write access, narrow selectors or shorten expiry; it cannot widen an existing policy. A key invalidated by owner changes, expiry or restore cannot be revived through rotation. Any unrevoked metadata row can be explicitly revoked, including an expired row. Mutations require the listed strong If-Match version. A 412 requires a fresh list and an intentional retry. A 5xx or lost response may follow a committed change: reload successfully before another lifecycle change; a lost one-time secret cannot be retrieved.

## Exact article authority

Choose article, history, or both; save additionally requires article. History is independent: existing article/save keys gain no history permission, and a history-only key cannot read or save through the current-article endpoint. The latest retained revision can contain the current body, so history is still private-body access. Locale, type and article selectors are optional and conjunctive. They narrow, rather than replace, the live owner's role and resource grants. A particular article must match every supplied selector. Hidden field projection and editable field rules use the current role and active schema. Current grant changes invalidate older credentials through the owner's credential version, including custom-role capability changes affecting holders.

History lists use an optional positive before revision and limit from 1 to 100 (default 20). They return native summaries newest first and an exclusive next cursor. Detail decodes the retained schema and applies today's live private field permissions. Responses remain private, no-store and carry no current-draft ETag; HEAD returns no body. Missing revisions and buffered results pass the same final authority fence. History grants no revision restore, private-media delivery or referenced-article read operation.

Single-session logout does not revoke an independent integration key. Recovery-address changes and adding a federation login do not automatically revoke keys either. Explicit key revocation, relevant credential-generation changes, expiry and restore disarming do. Always revoke a suspected exposed key directly.

Read, save and buffered response release recheck native authority, key revision/verifier, exact scope, current grant, active schema and restore epoch. Native CAS remains authoritative: a successful save returns the committed revision's receipt; an authorized stale save receives 412 and the current version. Revoked or invalid credentials do not receive draft bodies or current ETags on error or HEAD.

Keys cannot select a new private-media version merely because the owner is a site operator. Retained unchanged references preserve the existing native draft rules. New article and reusable-section references are constrained by the key's locale/article/type selectors as applicable; a type-scoped key therefore cannot add cross-type reusable-section references. No private-media read or picker operation is granted by this first slice.

## Transport and requests

Send Authorization: Bearer <credential> without a browser Origin header or a Desk session cookie. Ambiguous cookie-plus-key requests and every Origin-bearing key request are refused. The configured admin origin must be HTTPS, with the existing explicit localhost or loopback HTTP development exception. Reverse-proxy TLS is supported through the configured origin rather than the backend socket's TLS state. An insecure nonloopback Desk still works with its normal sessions, but key creation, rotation and use are unavailable; metadata, reduction and revocation remain available.

Use the existing article JSON representation and strong If-Match header for PUT. Caller-supplied identity headers, role names and operation-catalog labels are not credentials. Request size, field validation, layout rules and native version checks remain in force.

Each API instance admits four concurrent key operations and 32 waiting requests, with a 30-second request deadline. Process-local bounded rate limiters allow 120 requests per candidate key per minute and 1,200 per API instance per minute. These rate limits are not a cluster-wide quota. Durable issuance quotas are separate.

## Audit, maintenance and restore

Key-specific events contain closed metadata: bare site/key/actor/owner identities, action, operation, outcome, version, target, correlation and time. They do not contain secrets, verifiers, key labels, article bodies or raw request/error details. Lifecycle and request events have separate fixed pools of 2,000 and 8,000 rows per site, so request flooding cannot evict lifecycle history. Each pool removes expired events in bounded batches and evicts its oldest rows when full; saturated drop counters record capacity evictions. Ninety-day history is a retention ceiling targeted by bounded recurring worker maintenance and activity cleanup, not a minimum guaranteed retention under pool pressure. This slice does not provide a Desk event-history viewer.

A prepared read, committed save and authorized response release are distinct event outcomes. Release authorization records the immediate native fence, not proof that a remote client received network bytes. Last-used time is observational, updated at most about once per minute after response output, and conditional on the same live key revision. It cannot extend lifetime or reactivate a rotated/revoked key.

Native backup verification checks bounded key, allowlist, admission and event pages before credentials are scrubbed. Past key metadata (created, updated, revoked and last-used) and event times must fit the portable UTC year range 1000–9999 and cannot exceed the verification host clock by more than five minutes. Malformed restored times are rejected without rewriting them; ordinary future expiry remains permitted within the key lifetime. Restore explicitly clears copied verifiers for every retained site and uses the fresh global restore epoch; a separately configured secondary site is not exempt. Copied keys remain disarmed even when account credential versions happen to match. Account erasure clears key labels and verifiers while retaining bare identity receipts. Restoring old credential material is not a supported way to reactivate a key: sign in with a fresh session and issue a new key after restore verification.

## Lifecycle HTTP routes

- GET /api/v1/session/integration-keys: owner metadata and fixed limits.
- POST /api/v1/session/integration-keys: create an owner key with name, operations, scope and expires_at.
- PUT /api/v1/session/integration-keys/{key}/policy: reduce the complete policy.
- POST /api/v1/session/integration-keys/{key}/rotate: atomically rotate, with an empty JSON object.
- DELETE /api/v1/session/integration-keys/{key}: revoke an owner key.
- GET /api/v1/users/{id}/integration-keys: operator metadata inspection.
- DELETE /api/v1/users/{id}/integration-keys/{key}: operator revocation.

These seven lifecycle operations require Desk sessions and never accept integration keys. Lists use bounded UUID keyset pagination (after and limit, maximum 100). The OpenAPI document preserves the existing cookie and external-editorial bearer schemes while adding the personal integration bearer alternative only to the two supported article operations. This is a personal article-authoring slice, not complete admin-machine or MCP parity.
