# Publishing and editorial contracts

[Architecture overview](README.md)

This document defines the editorial contract for the first bilingual resource library. Admin screens, REST handlers, importers, CLI commands and scheduled workers call the same application services.

## Identity, revisions and composable state

A localized article has a stable `content_items` ID. Its translations share a `translation_group_id`, with at most one item per site, group and locale. Each type stores immutable snapshots in `ct_<type_id>_articles` and their field values in `ct_<type_id>_metadata`. The snapshot key is `(content_id, revision)`. Metadata references the complete key. Names, slugs and labels do not determine physical table names.

Do not represent the workflow with one mutually exclusive status. An item can simultaneously have a public revision, a newer draft and a scheduled revision. The following facts remain distinct.

| Fact | Meaning |
|---|---|
| Draft revision | The latest saved editorial snapshot. It may equal the published revision. |
| Published revision | The exact snapshot currently eligible for public delivery, or none. |
| Schedule | An intended revision, due instant, schedule generation and creator. It can be canceled independently. |
| Visibility | Public, private or another explicitly supported access policy. |
| Trash state | Removed from ordinary editorial use. Retained for authorized restoration. |
| Publication generation | A durable monotonic `publication_generation` on `content_items`, advanced for every public-state change and retained through withdrawals. |
| Concurrency version | A monotonically changing token for mutable item state, including publication and schedule changes. |

Saving a draft creates a complete immutable revision after authorization and schema validation. It never mutates the published snapshot. The only operation that alters a stored revision is the audited redaction of [personal data](platform-services.md#personal-data). Autosaves can use retained draft snapshots with an explicit retention policy. They cannot replace another editor's accepted changes. Writes carry an expected concurrency version. A stale write fails with the current version and enough authorized information to reconcile. It does not silently overwrite data.

Restoring historical content creates a new draft revision from that snapshot. It retains provenance and must validate against its retained schema or pass a documented migration. Publishing that restored draft is a separate authorized action. Restoring from trash does not automatically republish or reactivate an old schedule.

## Schema-driven fields and editing

The core owns the block and field schema contracts. Native structured blocks have stable IDs, a namespaced block type, a schema version, validated attributes and children. Tiptap stores rich text inside appropriate blocks. Its document is validated at the server boundary. Browser editor state and pre-rendered HTML are not the authoritative content format. The public renderer supports the retained schema versions or an explicit migration path. Unknown extension blocks preserve their payload and produce an editorial diagnostic rather than losing content.

ACF-style definitions cover typed fields, field groups, location rules, conditional presentation, relationships, files, galleries, nested ordered repeaters, flexible layouts, clone/reuse, options and field-backed blocks. Each field, repeater row and layout instance has a stable identity. Renaming a label or API key must not disconnect stored values. Row order is explicit. Nested rows retain their parent identity.

Definitions are versioned. Every content revision pins its schema version. A schema edit produces a reviewed successor. Deleting a field from a form does not erase historical values. Type changes and newly required fields need conversion or defaults with a migration policy. Import/export preserves stable IDs and reports conflicts before activation. Labels and ordinary conditional rules should not require table DDL. Fields promised as filterable use typed indexed storage with defined null, precision and comparison semantics.

Conditional visibility controls the editing experience. Read and write authorization separately controls which values a user can receive or change. Hidden submitted values are still validated. ACFE-style defaults, frontend forms, layout previews and actions use the same field validation and capability checks as admin writes. An action declares its allowed effects. Retries use a durable idempotency key where repeated effects matter. A public form cannot select arbitrary privileged service actions.

Field and editor references include [ACF Local JSON](https://www.advancedcustomfields.com/resources/local-json/), [ACF Pro fields](https://www.advancedcustomfields.com/pro/), [ACFE forms](https://www.acf-extended.com/features/modules/forms), [ACFE flexible content](https://www.acf-extended.com/features/fields/flexible-content), [Tiptap persistence](https://tiptap.dev/docs/editor/core-concepts/persistence).

## Localized and shared values

Each field declares whether values are translated independently, shared, copied once, or excluded from translation. Copying once creates an editable initial value. It does not establish future synchronization. Shared values have immutable versions referenced by each article snapshot. Changing a shared file or product identifier in an English draft cannot change the already published Ukrainian page. Adopting a new shared version creates an editorial change in every affected locale. Each locale publishes independently unless an explicitly requested multi-item transaction publishes them together.

Localized slugs, taxonomy labels, menus and SEO overrides are explicit records. UI and theme message catalogs are separate from editorial translations. Public language fallback is a site policy. A missing translation must not accidentally become an indexable URL containing another language's draft or fallback text. See [WPML field translation policies](https://wpml.org/documentation/getting-started-guide/translating-custom-fields/).

## Atomic publication and scheduling

Publication accepts an exact revision and expected item version. The service completes the following steps in one database transaction.

1. Locks or conditionally updates the relevant item and schedule state, rechecks authorization and validates the retained schema and required references.
2. Claims the normalized canonical path in `routes`, whose uniqueness scope includes the site and host. A conflicting claim aborts the entire operation.
3. Advances `content_items.publication_generation`, switches the published revision in `published_items`, and updates canonical route ownership, relevant redirects, public taxonomy facts and the [dependency generations](platform-services.md#caching) the change affects.
4. Records the audit entry and inserts a versioned `content.published` event in the transaction outbox, identifying the content, locale, revision, visibility, publication generation and event ID.

No public reader may combine the new article with old metadata, listing facts or canonical route state. Public reads join `published_items` for the committed revision and generation, and related field queries join `(content_id, revision)`. Multi-statement reads use a consistent snapshot, or capture the revision and generation and verify the current generation and access policy before serving the assembled response. A changed generation requires a retry or withdrawal response. Route changes check alias conflicts and redirect loops. They never overwrite another item's route.

A schedule names its exact revision and a UTC due instant, while the editor displays the selected timezone and resolves daylight-saving ambiguity explicitly. Editing a later draft does not change the scheduled payload. Rescheduling or canceling advances the schedule generation. A leased worker verifies the generation, current state and applicable authorization policy inside the publish transaction. A revoked publisher or invalidated revision leaves a visible failed schedule requiring intervention. Concurrent workers and retries produce one committed transition. An already completed schedule returns its recorded outcome.

Outbox consumers handle cache invalidation, search indexing, mail and webhooks after commit. Delivery can repeat, so consumers deduplicate by event ID and retain retry state. Local projections apply events idempotently. External effects can still repeat after an ambiguous acknowledgment unless the remote system enforces the same idempotency key. Record that ambiguity rather than promising exactly-once delivery. No external integration calls occur inside the publication transaction. SQL traffic may use a network connection. See the [transactional outbox pattern](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html).

Unpublish atomically advances the durable publication generation and the affected dependency generations, removes public eligibility, listing membership and canonical delivery, records the audit transition and inserts a `content.unpublished` event that carries the new generation. It retains revisions and file versions. The site must define whether an old URL returns 404, 410 or an explicitly configured redirect. It must not continue delivering stale protected content while waiting for a worker. Trash performs the same public withdrawal and cancels schedules as part of its transition.

A visibility change keeps the published revision, advances the generation and emits `content.published` again with the new `visibility`. A consumer that serves anonymous readers treats any visibility other than public as a withdrawal. Every public-state transition therefore produces exactly one of the two events, and no consumer has to infer a transition from a missing one.

## Authorization and private preview

Roles group namespaced capabilities. Each service action evaluates site, content type, owner, locale, field permissions and workflow state. Editing, publishing, scheduling, reading private content and downloading protected files are separate capabilities. Background operations do not bypass these rules because they run without a browser.

List authorization and object action authorization are separate requirements. Search, counts, archives, relationship pickers and pagination apply visibility predicates before producing results. The action service then rechecks the specific target and transition. Hiding an admin button is insufficient. Permission changes invalidate relevant authorization state promptly, including active sessions and previews.

A preview authorizes an exact content revision, locale and theme generation. Use a short-lived, revocable credential scoped to that preview. Do not put the editor's general session token in a URL. Render through the public presentation path with private, non-cacheable responses and no search indexing. Preview assets use the same scoped authorization. If a theme contains scripts, a separate preview origin and constrained embedding prevent it from inheriting admin-origin privileges. Preview access does not grant a protected file download unless its policy explicitly permits it.

### Example site roles

The prototype should exercise the following policy assignments. A person can hold several roles, scoped to a site. Templates, module registrations and public forms can request operations only with the caller's effective authority or an explicitly declared, restricted service identity.

| Principal | Example grant | Acceptance boundary |
| --- | --- | --- |
| Visitor | Read a published public page | A private file on that page still requires a download entitlement. |
| Translator | Read and update assigned English editorial content, preview its drafts | A request to publish or change the Ukrainian version fails even through a direct API call. |
| Publisher | Publish, schedule, withdraw and restore assigned content | Installing an executable module requires a separate operator grant. |
| Designer | Edit allowed styling tokens and preview an operator-installed theme | Activating a package or altering the theme source requires a separate grant. |
| Developer | Inspect diagnostics for the assigned site | Trace access confers no right to private field values or secrets. |

## REST outcomes

The API exposes the same transitions and invariants as the editor. Exact endpoint spelling is an API-design task. These outcomes are required. Use a documented conditional-write token such as an ETag with `If-Match`, and never reinterpret a failed condition as an unconditional write.

Endpoints live under a versioned prefix such as `/api/v1` and are described by one OpenAPI document. Contract tests and the admin's typed client are checked against that document, and a breaking change needs a new prefix. Lists use keyset cursors with a clamped page size. Errors are problem details with a stable `type` and, for validation, the field and row paths. [OpenAPI](https://spec.openapis.org/oas/latest.html) · [Problem details, RFC 9457](https://www.rfc-editor.org/rfc/rfc9457.html)

| Operation or failure | Required outcome |
|---|---|
| Create or save draft | Return content ID, new revision, schema version and current concurrency token. Creation returns 201, an accepted synchronous update 200. |
| Invalid fields or block structure | 422 with stable field/row paths and machine-readable errors. Commit no partial revision. |
| Missing required write condition | 428 when the endpoint requires a precondition. |
| Stale `If-Match` | 412 with the current authorized token. Clients preserve their unsaved work for reconciliation. |
| Route or workflow conflict | 409 with a stable reason and authorized conflict details. |
| Publish, unpublish or restore | Return the committed resulting state and revision references. Do not claim success before commit. |
| Create schedule | Return the schedule identity, generation, exact revision and due instant. Distinguish registration from completed publication. |
| Anonymous or invalid credentials | 401 where authentication is required. |
| Authenticated but forbidden | 403, or consistently concealed 404 for objects whose existence must remain private. |
| Rate or size limit exceeded | 429 with `Retry-After`, or 413 for an oversized body. The limit applies before any work is done. |
| Public content lookup | Return only published eligible snapshots. Missing or withdrawn content follows the configured 404/410/redirect policy. |
| Conditional public read | 304 only after the visibility gate, against a validator derived from the current generations. A withdrawn item gets its configured 404/410/redirect and never 304. |

Responses never serialize forbidden fields. Collection counts and error details must not disclose private object existence. Mutating cookie-authenticated requests require CSRF protection. Publish retries use a documented request identifier or conditional transition result, so a lost response can be reconciled without publishing an unintended later draft. HTTP semantics follow [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110.html). The required-precondition response is defined in [RFC 6585](https://www.rfc-editor.org/rfc/rfc6585.html).

## Routes, SEO and cache correctness

Generate permalink segments from a declared site/locale policy and keep display titles independent. Use the same path validator at publish, import and request resolution. Decode and validate path segments once, normalize Unicode to NFC, preserve the canonical spelling and compare normalized keys by byte value. Give generated slugs a deterministic casing policy. Reject ambiguous separators, invalid encodings and reserved admin/asset paths before writing routes. The v1 reference site uses a locale prefix, omits trailing slashes except at the site root, and registers previous paths explicitly when slugs change. A move of a hierarchical page must either reserve affected descendant paths together or fail with a visible conflict.

`routes` resolves the site, locale and content identity. A join to `published_items` supplies the public revision and generation. `published_items` supplies public archive and feed facts without scanning every type table. Public search and relationship resolution independently verify each target's visibility.

A single head composer owns the canonical link, robots directive, social metadata and the identity of each node in the connected JSON-LD graph, which includes breadcrumbs once that feature ships. It applies site defaults, content-type defaults and then the explicit localized overrides of the published snapshot. Modules register contributions by a stable key, and a contribution that conflicts with a reserved key fails validation. A theme places the composed head in its base layout. Template validation and the theme fixtures check that it is present exactly once.

Sitemaps exclude drafts, private and noindex items. Language alternates contain only eligible published translations, with reciprocal and self references where applicable. Publishing or withdrawing one locale advances the `alternates` generation of its translation group, so sibling pages stop matching their cached output. See [Google localized URL guidance](https://developers.google.com/search/docs/specialty/international/localized-versions).

Publication is what moves the cache. The transaction that changes public state advances the item's publication generation and the dependency generations for the listings, alternates and menus it affects, so every cached page that read them stops matching at commit. Every delivery path reads the current generations and access policy before it serves a cache hit. Withdrawn content is therefore never exposed while an invalidation worker is delayed. Authenticated, personalized, private, preview and debug output never enters the anonymous cache, and protected files are never cached as public assets. An external CDN serves public HTML only under the strict revalidating policy or under a bounded delay the operator has accepted. Keys, the gate, dependency scopes and HTTP policy are specified in [Caching](platform-services.md#caching).

## Bilingual resource acceptance scenario

Create a resource type with title, native body blocks, an ordered related-resources repeater, translated summary, shared document identity and a protected PDF attachment. English and Ukrainian items share a `translation_group_id` and initially publish revision 3. The PDF is an immutable private file version, served through an authorized download service. Knowing its storage path grants no access.

The initial public paths are `/en/resources/field-guide` and `/uk/resources/polovyi-posibnyk`. An English translator saves revision 4 with a new title, slug and PDF version while Ukrainian remains at revision 3. A publisher previews English revision 4 and schedules that exact revision. The translator then saves revision 5. At the scheduled instant, revision 4 publishes at `/en/resources/revised-field-guide`. Its new canonical route, public listing, SEO and file reference become visible together. Revision 5 remains a draft. The old English path redirects according to the route-change policy. The Ukrainian path remains unchanged. Restoring revision 3 creates revision 6 as a draft before a publisher chooses to publish it.

Acceptance requires the following evidence.

- Before the schedule fires, English public detail, archives, search, SEO and downloads all resolve revision 3. Private preview alone renders revision 4.
- A second editor's stale save fails without data loss. An unauthorized translator can neither publish nor discover unassigned private items through counts, search or relationship pickers.
- Reordering nested rows, renaming a field and loading a historical schema preserve values and row identities. Client and server validation agree, including frontend form submissions.
- A shared-field draft change leaves both published locales unchanged. Independent publication adopts only the selected shared version.
- Two simultaneous route claims produce one success and one conflict with no partial listing or redirect changes. A canceled or superseded schedule cannot publish.
- A worker restart after commit can repeat outbox delivery without repeating local projection effects. External integrations demonstrate deduplication where supported and expose ambiguous delivery where it is not. No response mixes article and metadata revisions.
- A draft, preview or unauthorized file URL never enters public cache, sitemap or language alternates. File range requests recheck or reuse an authorized bounded grant according to the download policy.
- Unpublish and permission revocation block delivery despite delayed cache/index workers. Restoring history neither resurrects a schedule nor bypasses current access policy.
- A second instance that holds the page warm stops serving it on the first request after withdrawal, and a conditional request with the old validator does not receive 304. A menu edit and a sibling-locale publication each change the cached pages that declared that scope. A page that declared neither keeps its entry.
- The same behavior holds on each supported database engine. These are release acceptance criteria, not recorded test results.
