# Admin operation catalog

The admin [OpenAPI document](../internal/httpapi/openapi.json) describes 338 registered operations, including optional external editorial, remote article MCP and embedded security routes. Each operation has a stable existing operation ID and an explicit version-1 `x-pressprout-operation` classification. The document is available through the existing OpenAPI endpoint; the catalog itself does not authorize a credential. [Personal integration keys](personal-integration-keys.md) add seven session-only lifecycle operations and a bounded credential alternative on two existing article operations. Public reader API operations are documented separately in [Public content API](public-content-api.md).

## Current access and coverage

General admin operations use the existing authenticated cookie session. The OpenAPI `apiKey` security schemes refer to cookie names, not issued machine API keys. Authentication and federation ceremonies keep their existing protocol-specific checks. The limited external editorial bearer is scoped to a saved article connection; it is not a general admin bearer.

Only `article` and `save` report `machine_http: personal_key`, with `credential: cookie_or_personal_key`; all other entries report machine HTTP unsupported. Only those same two operations report `admin_mcp: remote_oauth`, with `shared_authority` relationships to the opt-in `get_saved_article` and `save_draft` tools. This describes selected-article OAuth grants using the same native authority, not REST acceptance of OAuth tokens. All other entries report admin MCP unsupported. These fields describe reviewed machine access and full admin MCP parity. They do not remove the existing article MCP integrations: `editorial_mcp` distinguishes the local editorial tool's HTTP bridge from a related remote tool implemented directly against the article domain. Remote article MCP does not advertise proposal submission. Existing legacy read tools retain their original scoped projection; full read and save require fresh explicit consent and operator configuration described in [Remote MCP](remote-mcp.md).

This catalog covers registered admin HTTP operations, not every CLI or background-worker action. Module installation and activation remain operator CLI operations; backup HTTP access is status-oriented; job administration is specific to each implemented workflow. It adds neither missing admin routes nor public reader navigation, taxonomy, search or settings routes.

## Reading classifications

| Field | Meaning |
| --- | --- |
| `domain` / `scope` | Descriptive business grouping and the resource context currently handled. Scope is not a new key constraint or permission grant. |
| `credential` / `interaction` | Existing credential path and whether the operation is business work, account self-service, human proof, a protocol ceremony, transfer, delegated editorial work, discovery or embedded application dispatch. |
| `effects` | Known direct/domain effects, including possible branches. These are not a whole-program guarantee that no other consequence can occur. |
| `preconditions` | Reviewed current mechanisms such as version CAS, saved revision, scoped grant or human secret. Existing schemas and services define the complete input and authority rules. |
| `replay` | Existing repeat behavior, distinguishing version conflicts, retained receipts, one-time protocols and operations without a general replay guarantee. |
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
