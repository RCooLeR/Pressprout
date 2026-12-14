# Admin operation catalog

The admin [OpenAPI document](../internal/httpapi/openapi.json) describes 423 registered operations, including optional external editorial, remote article MCP and embedded security routes. Each operation has a stable existing operation ID and an explicit version-1 `x-pressprout-operation` classification. The document is available through the existing OpenAPI endpoint; the catalog itself does not authorize a credential. [Personal integration keys](personal-integration-keys.md) provide session-only lifecycle/operation-choice routes and bounded credential alternatives on explicitly supported article/history, analytics and discussion operations. Public reader API operations are documented separately in [Public content API](public-content-api.md).

## Current access and coverage

General admin operations use the existing authenticated cookie session. The OpenAPI `apiKey` security schemes refer to cookie names, not issued machine API keys. Authentication and federation ceremonies keep their existing protocol-specific checks. The limited external editorial bearer is scoped to a saved article connection; it is not a general admin bearer.

`article`, `save`, `listRevisions`, `getRevision` and the eleven analytics and six discussion operation IDs report `machine_http: personal_key`, with `credential: cookie_or_personal_key`, and `admin_mcp: remote_oauth`. Article/history metadata retains exact `editorial_mcp` shared-authority relationships. Analytics and discussion use a separate `admin_mcp_relation` with transport `remote_admin`, the exact existing operation ID as tool name and relation `shared_authority`. Exact ID/method/path/tool validation rejects an unrelated adapter claim. OAuth tokens are accepted only at the MCP transport, never as a REST credential alternative.

Other entries keep their existing unsupported machine/MCP readiness. Existing editorial bridge/related-domain relationships remain distinct. Operation readiness describes an implemented adapter; live owner grants, a personal key's capabilities and language or an MCP grant's exact approved IDs/versions, deployment availability and final response authority remain mandatory. Request preset labels and catalog group names never confer future permissions. [Remote MCP](remote-mcp.md) describes explicit article and site operation opt-ins.

This catalog covers registered admin HTTP operations, not every CLI or background-worker action. Module installation and activation remain operator CLI operations; backup HTTP access is status-oriented; job administration is specific to each implemented workflow. It adds neither missing admin routes nor public reader navigation, taxonomy, search or settings routes.

## Reading classifications

| Field | Meaning |
| --- | --- |
| `domain` / `scope` | Descriptive business grouping and the resource context currently handled. Scope is not a key constraint or permission grant; the [key reference](personal-integration-keys.md#what-a-key-may-do) lists the capability each machine operation needs. |
| `credential` / `interaction` | Existing credential path and whether the operation is business work, account self-service, human proof, a protocol ceremony, transfer, delegated editorial work, discovery or embedded application dispatch. |
| `effects` | Known direct/domain effects, including possible branches. These are not a whole-program guarantee that no other consequence can occur. |
| `preconditions` | Reviewed current mechanisms such as version CAS, saved revision, scoped grant or human secret. Existing schemas and services define the complete input and authority rules. |
| `replay` | Existing repeat behavior, distinguishing version conflicts, retained receipts, one-time protocols and operations without a general replay guarantee. |
| `module` | Optional. The [built-in module](../README.md#turn-built-in-modules-on-and-off) that owns the operation, such as `forms`. While that module is off, the route answers 404 `module_disabled` before authentication and its handler never runs. An operation without the member always runs, as the page tree, content and settings do. Settings › Modules (`listSiteModules`, `setSiteModule`) carries none. |
| `registration` | The configured registrar that adds the route. Registration is independent of runtime service availability. |
| `dispatch` | Known semantic multiplexing that a future adapter must address explicitly rather than granting every subaction together. |

Effects describe a successful eligible branch, not a promise that every request produces it. `external_effect` means known work can contact a provider or enqueue intended external delivery; a queued recovery message does not establish delivery. `job_control` covers explicit generation/job queue control. `embedded_dispatch` identifies delegation to an embedded application or trusted compiled callback; it neither proves a particular external effect nor claims a sandbox. Incidental infrastructure writes, rate-limit reservations, auditing and downstream notification policies are not exhaustively enumerated for every read or business operation.

A new account password is a newly created credential, not proof of the operator's identity. Resetting another account's authenticator requires the operator's password and a fresh authenticator code. Changing an account notification address conditionally requires a password; saving unchanged address preferences does not always require one.

`if_match` denotes a required reviewed header check. `conditional_if_match` identifies operation branches that require it, such as applying an existing schema or reference change. Body and query version checks are separate mechanisms. These labels do not claim that every storage write rechecks the HTTP session inside its transaction. The measurement settings operation now includes the structured required If-Match parameter for its already-enforced strong-header check.

A module management command has a request-ID receipt. A legacy module action instead invokes trusted compiled code against the specified published article revision, then records an audit entry; it has no general idempotency guarantee. Version CAS alone does not provide a request receipt. The schema import, syndication, schedule, reference, import-job, IP-rule, module and embedded-security dispatches require semantic subaction review before future machine or MCP exposure.

The saved-draft read and versioned save now use a [session-fenced native authority boundary](editorial-authority.md). The two reviewed article adapters additionally accept the explicit personal-key authority; the remaining browser routes retain their current contracts.

## Validation and adapter use

The CMS-specific `internal/operationcatalog` parser reads a bounded OpenAPI document, rejects duplicate JSON members, unknown closed classification fields, missing or duplicate operation IDs, invalid classification values and incompatible current security bindings. It verifies the actual cookie/bearer security scheme definitions as well as operation security requirements. Its lookup results are defensive copies. It is an internal core integration boundary; independent hosts do not import it as a public SDK. External tooling can consume the documented OpenAPI extension.

Admin initialization compares the actual configured route registrations with the catalog. Missing, unknown or duplicate registrations fail initialization. Tests exercise all combinations of the three optional registrars. A registered theme route may still report that its optional repository is unavailable; the catalog does not claim otherwise.

Metadata validation never authenticates, authorizes, dispatches a business operation or bypasses existing cookie, origin, grant, revision, publication, module or restore checks. Future machine credentials and full admin MCP adapters must reuse and, where needed, strengthen those domain authority boundaries before marking an operation supported.

## Discussion administration adapters

The six existing `listDiscussion`, `getDiscussionPolicy`, `setDiscussionPolicy`, `moderateDiscussion`, `getDiscussionSettings` and `setDiscussionSettings` IDs now have exact personal-key HTTP and general remote-admin MCP adapters. The four edition operations use actual per-call article authority; the two rate settings operations require a site-wide operator. `binding_kind: per_call` distinguishes these grants from selected-article `article`/`save`/`history` permissions. Readiness is tied to the exact route/method/tool registry and does not grant authority by itself.

`moderateDiscussion` includes both `state_write` and `publication_write`: approval can make a comment public when its parent is eligible. Its version-1 payload accepts only approved/pending/spam/trash. These operations share typed discussion results, native target/scope checks, CAS and native audit transactions across Desk, keys and MCP; private results fence issuing authority before delivery. The article OAuth formats and legacy external editorial bearer remain separate.

## HTML conversion adapter

`convertHTMLFragment` has exact personal-key HTTP and remote-admin MCP adapters; the tool has the operation's name. Its only effect is `proposal_compute`: it returns a native document and saves nothing, so the machine registry classifies it as a `content` read in editorial scope, and a credential language does not narrow it. Desk, keys and MCP share one conversion that checks the credential before the work and again before release. The draft creation or save that stores the result keeps its own authority checks.
