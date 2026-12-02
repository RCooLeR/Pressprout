# Session-fenced saved drafts

The existing admin operations `article` (GET /api/v1/content/{id}, including HEAD) and `save` (PUT at that path) recheck their issuing browser session and current editorial grant inside native database transactions. Their paths, operation IDs and DTOs remain the same. [Admin operation catalog](api-operation-catalog.md) · [Publishing behavior](publishing.md)

## Current authority

The core prepares an explicit session credential with site, actor, session digest and restore epoch. An absent digest or unknown credential kind is refused; it never selects trusted local operator access. The transaction locks the live account and issuing session, derives its current role, capabilities and locale/article restrictions, and checks the native target within that site. A principal resolved earlier in HTTP middleware cannot supply the final field role or reference permissions.

The active type/schema is pinned shared before item/reference locks. The existing native save path still handles immutable revisions, expected-version CAS, protected-field merging, article/media references, reusable sections and retained opaque blocks. Hidden field values are projected using the locked current grant and field policy in both reads and successful save receipts. The article and offer publication behavior is unchanged.

Read transactions take a shared target lock. Account/session locks are also shared: independent readers and saves can coexist, while session deletion, credential rotation, grant changes and custom-role capability updates are ordered against the operation. These locks may wait behind an account or schema change. Reference saves retain the established UUID ordering across the writable source and referenced articles. SQL retries cover only rolled-back native conflicts; unknown commit outcomes are returned.

## Response release and conflicts

Private article JSON is prepared in a bounded buffer. Immediately before headers or body are written, a second transaction rechecks the session, expiry, complete grant, restore epoch, target availability and active projection schema. A changed policy or lost authority releases no prepared article or ETag. HEAD follows the same fence and has no response body. Private draft responses use `Cache-Control: private, no-store`; conditional request headers do not skip authorization.

The Desk retains its strong If-Match behavior: an authorized missing header receives 428, and an authorized stale version receives 412 with the current ETag. Error responses that disclose a current version use an authority-backed read and release fence; they do not use an unfenced status lookup. Layout preflight runs outside SQL, uses the already authorized saved snapshot for retained assignments, and fences any resulting failure before returning it.

The release fence checks immediately before writing. It cannot retract bytes once a network response starts. A save may commit successfully and then lose authority before its response is released. The committed save remains; a later retry uses the existing version CAS. This feature does not add request-ID receipts or claim native draft saves are generally idempotent. A successful save receipt always describes its exact committed revision/version, even if another authorized save follows it.

The HTTP read has a preparation transaction and release transaction. A normal HTTP save additionally performs authorized read/precondition preparation before its native write and final release. This adds bounded database round trips and shared lock work; it does not serialize all reads through an exclusive account or article lock. A session that expires while waiting is rejected before commit/release.

## Scope and operation

The initial session-only boundary is also reused by [personal integration keys](personal-integration-keys.md) for the two reviewed article operations. Keys use an explicit credential kind and exact allowlist, never a missing-session fallback. Opt-in [remote article MCP](remote-mcp.md) now uses a separate explicit OAuth authority for selected-article full read and versioned save, with the same live native field/reference/layout and response-release checks. Only the successfully saving grant advances to its own revision. The remaining admin operations and general MCP parity remain unsupported; this adds neither service accounts nor a generic bearer bypass. It does not migrate creation, translations, revision restore, publication commands, reference actions or other private readers/writers to the new session authority. Those retain their existing contracts and require separate reviews.

Trusted native CLI/importer primitives remain separate controlled entry points; a web adapter must not choose them by omitting session fields. Restore maintenance and epoch changes reject old prepared responses. Native restore's guarded account scrub invalidates copied browser sessions before serving resumes. The restore guard belongs to the installation and applies to every manually configured site retained in its database; a site session and target remain constrained to their own explicit site ID.

Run the focused disposable database contracts with `scripts/test-storage.ps1 -EditorialAuthorityOnly -Engine postgres -Line floor`. The default focused set includes native storage/concurrency, native dump/restore, HTTP release/errors and the existing editor-fields workflow. `-EditorialAuthorityPart storage` or `http` reruns only a changed/failed subset. The same new native and HTTP contracts are included in normal managed runs.
