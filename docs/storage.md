# Storage architecture

[Architecture overview](README.md)

Pressprout uses one SQL database and private immutable file storage per installation. Every content type owns an article/metadata table pair. Global identities and public projections support routes and queries across types. This document defines the proposed storage contract. Engine certification, performance and recovery claims require the acceptance tests below.

## Identity and logical schema

The diagram follows one content type. Adding a type creates another article and metadata pair. Its items join the same global identity, publication and routing tables.

```mermaid
erDiagram
    CONTENT_TYPES ||--o{ CONTENT_ITEMS : classifies
    CONTENT_ITEMS ||--o{ TYPE_ARTICLES : has_revisions
    TYPE_ARTICLES ||--o{ TYPE_METADATA : has_field_values
    CONTENT_ITEMS ||--o| PUBLISHED_ITEMS : has_public_selection
    CONTENT_ITEMS ||--o{ ROUTES : owns_content_routes
    CONTENT_ITEMS ||--o{ CONTENT_RELATIONS : supplies_target_identity
```

Identifiers are application-generated UUIDs, represented by PostgreSQL `uuid` and MySQL/MariaDB `BINARY(16)` with one canonical byte order. Revisions and concurrency versions are positive signed 64-bit integers. Persist timestamps as UTC with microsecond precision. Use bounded strings, explicit UTF-8 encoding (`utf8mb4` on the MySQL family), and application-defined exact comparison for identifiers and normalized paths. Human sorting is a separate concern from key equality.

| Table or family | Keys and required facts | Constraints |
|---|---|---|
| `content_types` | `type_id`, namespace/API key, label, active schema version, provisioning state | Immutable internal ID. Unique namespace/key. Pending types cannot accept content. Physical identifiers come only from the registry. |
| `schema_versions`, `field_groups`, `field_definitions` | Type, schema version, stable field IDs, value kinds, nesting/layout definitions, localization and indexing policy | Retain definitions referenced by historical revisions. Labels and API keys can change under an explicit compatibility policy. Field IDs do not. |
| `content_items` | `content_id`, `site_id`, `type_id`, `locale`, `translation_group_id`, owner, latest draft revision, concurrency version, `publication_generation`, lifecycle state | One localized identity per `(site_id, translation_group_id, locale)`. Unique `(content_id, type_id)` for type-constrained references. A translation group belongs to one site and type. |
| `ct_<type_id>_articles` | Primary key `(content_id, revision)`. Fixed `type_id`, schema version, title, desired slug, versioned body blocks, editor, creation time | Composite foreign key `(content_id, type_id)` to `content_items`. Check fixed type discriminator. Schema version must belong to this type. Snapshots are immutable. |
| `ct_<type_id>_metadata` | Primary key `(content_id, revision, value_id)`. Field ID, parent_value_id, row identity/order, value state/kind and typed payload | Composite foreign key to article snapshot. Scalar occurrence uniqueness and parent/field compatibility follow the referenced schema. No values can cross revision boundaries. |
| `published_items` | Primary key `content_id`. Site, type, locale, published revision, public title, publication/sort time, visibility policy and generation | Authoritative current public revision and listing projection. Registry membership is foreign-key constrained. The publishing service validates the type-specific snapshot in the same transaction. |
| `routes` | Route ID, site/host scope, normalized path, kind, content ID for canonical content routes, or redirect destination | Unique `(site_id, host_id, normalized_path)` under exact comparison. A route has exactly one valid target form. Resolve its current revision from `published_items`. |
| `term_assignments`, `content_relations` | Source `(content_id, revision)`, target term/content ID, relation kind, order | Source assignments belong to a snapshot. Target identities remain stable. Target visibility is checked when reading. |
| `outbox`, `outbox_deliveries`, `audit_entries` | Event ID/type/version, aggregate ID/revision, payload, timestamps. Consumer state/lease. Actor/action | Unique `(event_id, consumer_id)` delivery state. Bounded retries and durable audit. Publication event name is `content.published`. |

SQL cannot express a foreign key whose target table depends on `type_id`. Public references therefore use global content identities and service-validated revision pointers. Each type's article and metadata pair retains ordinary composite foreign keys. Centralize these checks in the content/publishing services, including imports and CLI operations. Do not expose unrestricted table writes to modules.

Other shared owners include users/roles, taxonomies/terms, menus, media/file versions, download packages/grants, settings and jobs. References to media versions and outgoing relations are revision-scoped so a draft cannot replace a public attachment. Options, user fields and term fields use separately owned schema-bound value scopes rather than a fabricated article. Shared translation fields reference an immutable value version. Changing a draft shared value must not change another locale's published snapshot.

Encode `type_id` as exactly 32 lowercase hexadecimal UUID digits without hyphens. Physical names are `ct_<32hex>_articles` and `ct_<32hex>_metadata`, each 44 ASCII characters. Labels, API keys and user input never become physical identifiers. Registry validation accepts only this encoding and the two fixed suffixes.

## Field values and nested queries

Store integers in signed `BIGINT`, exact decimal values within the common `DECIMAL(38,12)` envelope, booleans as logical booleans, dates as calendar dates, instants as UTC timestamps, and reference values as validated IDs. Validate decimal precision/range before storage. Prices carry a separate currency code. Text bounds are schema-defined. Preserve missing, explicit null and an empty value as distinct states. Define canonical JSON serialization and reject duplicate object keys and non-finite numbers at the application boundary.

Metadata rows use a stable `value_id`. Container rows additionally identify a stable `row_id`, layout kind and ordinal. Every child carries `parent_value_id`, which references `(content_id, revision, value_id)` through the complete composite key. Root values have a null parent. This self-foreign-key has a unique target and prevents cross-snapshot nesting. Validation requires every referenced parent to be a container and enforces a tree, allowed child fields, bounded depth and unique sibling order. Reordering creates a new revision with the same logical row IDs and new ordinals. Cloning a row creates new IDs.

Each row declares exactly one state from `null`, `container` or `scalar`. A null row has no typed payload, row identity or children. A container has row identity and layout information with every scalar payload null. A scalar has exactly one non-null payload matching its declared kind, with no container attributes or children. A missing field has no row. An empty string or empty container remains distinct from null. Enforce structural constraints with SQL checks where expressible and validate the complete tree before committing. Index filterable scalar values with `(field_id, <typed_value>, content_id, revision)` and add row identity where repeated-field predicates need it. Unqueried compound values may remain versioned JSON. A schema change that makes a JSON field filterable requires a verified backfill before exposing that filter. Engine JSON storage/indexing differs, so portable filters use typed columns. [PostgreSQL JSON types](https://www.postgresql.org/docs/17/datatype-json.html), [MySQL JSON indexes](https://dev.mysql.com/doc/refman/8.4/en/create-table-secondary-indexes.html), [MariaDB JSON representation](https://mariadb.com/docs/server/reference/data-types/string-data-types/json)

The query API accepts a typed expression tree with declared fields and operators. It rejects unknown fields, incompatible comparisons and unsupported sorts before SQL generation. An integer comparison never casts arbitrary text. Null checks are explicit. Missing fields do not satisfy equality or range predicates. A repeated-field filter declares `any`, `all` or `none`. `all` over an empty set is true and callers require a separate existence predicate when needed. `sameRow(year >= 2020, price < 100)` binds both predicates to one row ID. Independent `any` predicates may match different rows. Nested filters name their parent scope. Joins must not silently change that meaning.

Cross-type archives start from `published_items`, applying site, locale, visibility and shared taxonomy predicates before fetching details in batches grouped by type. Type-specific filters compile into bounded `EXISTS` branches for the requested compatible types, joined on the published `(content_id, revision)`. Requests have explicit type, depth, predicate and page-size limits. Never enumerate every article table for an ordinary cross-type archive. Use keyset pagination with an explicit null order and `(sort_value, content_id)` tie-breaker. Repeatable exports require a snapshot/generation policy rather than assuming a live cursor freezes publication.

## Drafts, publication and concurrency

Saving a draft locks or conditionally updates its `content_items` row using the expected concurrency version. Allocate the next revision while holding that serialization point, validate against a specific retained schema version, and insert the entire article/metadata/relation snapshot in one transaction. Advance the draft pointer and version only after all inserts succeed. A stale editor receives a conflict. Autosaves use the same isolation rules and have an explicit retention policy.

Publishing names an immutable revision. In one transaction, lock the content identity, recheck authorization and workflow, verify the snapshot, claim the canonical route and update old-route redirects. Advance the publication generation, switch `published_items`, write audit and enqueue `content.published`. The unique route constraint resolves competing path claims. A collision rolls back the complete publication.

The per-item `publication_generation` lives on `content_items`, starts at zero and increases on every publish, unpublish or public visibility change. It survives withdrawal of the `published_items` row. Copy its new value into public projections and outbox events. Public readers follow a canonical route to its content ID and resolve its authoritative revision from `published_items`. A new draft leaves that selection intact. Withdrawal removes public eligibility in the transaction, including for cached response paths. Restoring a retained snapshot creates a new draft revision, which can be published through the ordinary workflow.

A scheduled job records content ID, intended revision and schedule generation. At execution it locks the identity and checks the schedule is still current. Use a consistent lock order for multi-object operations and bounded retry for normalized deadlock/serialization failures. Retries must preserve idempotency keys and cannot duplicate a revision or audit action.

The outbox worker leases committed events, renews leases for bounded work and retries with backoff. Completion is recorded per consumer/event ID. Cache invalidation, external search indexing, email and webhooks run after commit. Delivery is at least once. A crash after an external action but before recording completion may duplicate that action. Consumers deduplicate and reject obsolete publication generations. Email delivery ambiguity remains observable. [Transactional outbox pattern](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html)

## Database adapters and schema lifecycle

Initial certification targets are patched PostgreSQL 17, MySQL 8.4 LTS and MariaDB 11.4 LTS, using InnoDB on the MySQL family. Certify each server line after its behavior, upgrade and restore checks pass. Use `database/sql`, pgx's stdlib adapter and go-sql-driver/mysql. Keep placeholders, identifier quoting, UUID/time/JSON codecs, upserts, locking, error normalization and engine-specific DDL in adapters. Bind user values. Derive all physical identifiers from bounded internal IDs. [Go SQL parameters](https://go.dev/doc/database/sql-injection) · [pgx](https://github.com/jackc/pgx) · [MySQL/MariaDB driver](https://github.com/go-sql-driver/mysql)

| Concern | Portable behavior |
|---|---|
| Transactions | Explicit transactions and isolation for each operation. Compare results rather than relying on engine default isolation. Use row locks or version predicates for shared mutable pointers. |
| Uniqueness | Application-normalized URL keys with exact database comparison and a bounded byte length that all target indexes accept. Test Unicode normalization, case, accents and hierarchical paths. |
| Time and values | UTC microseconds, shared numeric envelope, explicit nulls, consistent UUID encoding. Adapters reject out-of-range input instead of accepting engine coercions. |
| DDL | Versioned embedded core migrations plus a journaled, resumable per-type provisioner. Separate runtime DML credentials from operator/schema-management credentials where required. |

Reserve a type as `pending`, acquire a database-scoped provisioning lock, journal intended schema/checksum and completed steps, create both tables and indexes, inspect actual definitions, then mark it `active`. Pending and failed types remain unavailable to writers. A second provisioner resumes or observes the first. Checking only object names is insufficient. MySQL/MariaDB DDL can commit implicitly, and PostgreSQL concurrent index creation has special transaction/recovery behavior. Therefore provisioning cannot depend on a single portable rollback of DDL. [MySQL atomic DDL](https://dev.mysql.com/doc/refman/8.4/en/atomic-ddl.html), [MariaDB implicit commits](https://mariadb.com/docs/server/reference/sql-statements/transactions/sql-statements-that-cause-an-implicit-commit), [PostgreSQL index creation](https://www.postgresql.org/docs/17/sql-createindex.html)

Upgrades expand structures first, backfill with resumable cursors, verify counts/checksums/invariants, then switch readers. Record progress per type and expose partial upgrades to the operator. Field-label changes and ordinary unindexed fields change definitions without DDL. Adding indexes or changing storage kinds requires a migration plan. Preserve immutable historical values with their original schema. A new schema creates converted successor revisions or an explicitly versioned compatible read adapter. Never reinterpret old values silently. Retiring a type retains data and export access. Destructive purge is a separate operator operation.

Backups capture a transactionally consistent database, matching immutable file versions/checksums, schema/migration journals and installed theme/module inventory. Restore to a clean installation, reconcile provisioning state, verify route/publication and asset references, then resume workers after confirming consumer replay policy. An application rollback may require a compatible expanded schema or full restore. Do not promise automatic reversal of destructive migrations.

## Search, fit and measurements

Start with a visibility-aware search interface over current published documents. Admin search has an independently authorized draft scope. Database-native ranking/tokenization can vary by adapter. PostgreSQL text-search indexes and MySQL-family full-text behavior are capabilities to test with English/Ukrainian fixtures, short words and diacritics. Identical relevance scores across engines are not a contract. Recheck current publication/visibility before returning indexed results so delayed indexing cannot expose an obsolete draft or restricted item. [PostgreSQL text-search indexes](https://www.postgresql.org/docs/17/textsearch-indexes.html), [MySQL full-text configuration](https://dev.mysql.com/doc/refman/8.4/en/fulltext-fine-tuning.html)

The table-pair design favors clear type ownership and typed field indexes, at the cost of catalog size and per-type migration work. One hundred types means two hundred content tables before shared tables and indexes. Compare it against a shared-table control before freezing operational limits. No throughput or latency improvement is assumed.

Benchmark identical data/hardware with 5 and 100 types, 100,000 total localized items, two locales, mixed revision counts and nested/multivalued fields. Measure detail rendering, cross-type archives, taxonomy joins, numeric/date filters, admin/public search and publishing, plus provisioning, upgrade lock duration, backup and clean restore. Record cold/warm p50/p95, query counts/plans, rows transferred, disk/index size and migration duration. Agree deployment-specific budgets before accepting results. Query counts growing with repeater row count or archives scanning every type table require redesign.

## Required test contracts

Run the same behavioral suite on all three certified lines, including populated upgrade fixtures. This document specifies future checks. No implementation or measured results are implied.

- Identity and fields must reject wrong-type snapshots and cross-revision parents. Preserve renamed field IDs, row order, decimal precision, null/missing distinctions and schema-bound historical rendering.
- Query coverage includes same-row versus independent-row predicates, empty `all`, nested parent scope, stable keyset ordering, mixed-type field compatibility and bounded batched detail loading.
- Publication checks prove draft title/file changes leave public data unchanged. Conflicting edits/paths fail atomically. Translation publication remains independent. Stale schedules and outbox deliveries cannot restore obsolete visibility.
- Concurrency checks exercise simultaneous saves, publication, job leases and final download-quota reservations. Verify the specified winner/conflict without duplicate grants or lost updates.
- Provisioning and upgrade checks interrupt after each DDL/backfill step, race two provisioners, inspect constraints/indexes, recover failed indexes and keep partial types hidden.
- Recovery and access checks restore database plus media onto a clean installation. Verify asset checksums, revision references, retained schemas, outbox replay and private-search/download boundaries.
- Engine semantics checks verify Unicode/path uniqueness, UTC precision, numeric limits, JSON validation, isolation/deadlock handling and multilingual search behavior against their declared contracts.
