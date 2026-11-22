# Implementation roadmap

[Architecture overview](README.md)

The other documents say what Pressprout must do. This one orders the work: what is built first, what evidence closes each stage and which decisions are due before a stage can start. It carries no dates. A stage ends at its gate.

## Ordering principle

Build first what is most expensive to change once people have themes, modules or content. The storage layout on three engines comes first, because every other part reads through it. The theme engine and the block format come second, because designers and imported content will depend on them. Only then does the first usable site assemble the remaining services. Extension and import contracts follow the site they extend. Parity work starts when the contracts it builds on are frozen.

Three rules hold in every stage.

- A change is merged only when the behavior suite passes on every certified engine. Engine-specific code lives only in the storage adapters.
- Work lands as vertical slices. A slice carries its service, its storage on all engines, its behavior tests and the correction of any document it proves wrong.
- A stage is finished when the exit condition of its gate has been demonstrated, never when its code exists.

## Stages

Gates are defined in [Release gates](compatibility.md#release-gates).

| Stage | Delivers | Closes |
| --- | --- | --- |
| 0. Foundations | The [repository layout](README.md#repository-and-build), `serve`, `migrate` and `check`, configuration, logging, core migrations, the three-engine test harness, and one seeded page served through route, published item and template. | No gate. The empty behavior suite runs in CI on the floor line and the newest long-term line of each engine. |
| 1. Storage proof | Type registry and resumable provisioner, the article and metadata pair, draft save with concurrency versions, publication with routes and generations, typed filters, the cross-type archive, backup and restore of the fixture, the shared-table control and the first benchmark. | Storage and recovery, and the first measurements for Operational fit. |
| 2. Theme and editor proof | Theme installation, validation, activation and rollback, parent and child selection, the presentation model and helpers, block documents with rich text, a minimal schema builder, preview on its own origin and template diagnostics. The same brief authored in Scriggo, and the Gutenberg import fixture compared. | Theme and editor. |
| 3. First usable site | Accounts, roles and sessions, translations and shared values, schedules and the outbox worker, the head composer with sitemap and redirects, protected downloads, SMTP mail, the caching contract, the debug bar and the admin screens the resource library needs. | Publishing and integrations. |
| 4. Developer release | Module registration with the sample module, forms and actions, the WordPress importer, schema export and import, the published OpenAPI document, upgrade and backup commands and operator documentation. | Extensibility and migration, and Operational fit. |
| 5. Parity expansion | One capability at a time from the broader column of the [capability map](compatibility.md#capability-map), each with its own fixture. | Its entry in the feature ledger. |

The feature ledger is the per-feature record the capability map asks for: upstream product and edition, user action, required data, acceptance fixture and observed result.

## Slices

The order inside a stage matters where a later slice needs the evidence of an earlier one.

### Stage 0: foundations

1. Repository, module and `internal/app` wiring, with `check`, `healthcheck` and configuration that reads secrets from `*_FILE` options.
2. Storage adapters for both driver families: pooling, error normalization, explicit isolation levels and core migrations.
3. The test harness described under [Tests and measurements](#tests-and-measurements).
4. A walking skeleton: seed one published item with SQL, resolve its route, load it and render it with one template on every engine.
5. A builder for the bilingual resource library fixture, which every later stage reuses.

### Stage 1: storage proof

1. Type registry, physical naming and the provisioner with its journal and session lock. Interrupt it at every step.
2. Draft save: revision allocation, the full snapshot insert, validation of the metadata tree and the stale-write conflict.
3. Publication: route claim, `published_items`, generations, audit entry and outbox row in one transaction. Race two claims for one path.
4. The typed filter API with `sameRow`, nested scope and keyset pagination, and the cross-type archive that starts from `published_items`.
5. Backup and restore of the fixture onto a clean installation, including provisioning state.
6. The shared-table control and the benchmark at 5 and 100 types, recorded against the starting budgets below.

### Stage 2: theme and editor proof

1. Package installation and validation, rooted file access, immutable releases, the activation snapshot and rollback.
2. Template selection across parent and child, one compiled set per entry layout, the helper set and diagnostics of the lookup chain.
3. The block document format with server-side validation, rich text inside blocks and a renderer registry with a fallback for unknown blocks.
4. A minimal admin: sign-in for one seeded operator, a schema builder for the resource type and an editor with a repeater and a flexible section.
5. Preview on a separate origin with a scoped credential.
6. The two trials: the same brief in Scriggo, and the Gutenberg import fixture. Record both outcomes as decisions.

### Stage 3: first usable site

1. Accounts, sessions, roles, capability checks at service entry points, list predicates and the `access` generation.
2. Translation groups, the translation policy per field, shared value versions and a translator restricted to one locale.
3. Schedules and the outbox worker with leases, retries and authorized replay.
4. The head composer, canonical links and alternates, the sitemap and redirects on a slug change.
5. Media versions, download packages, grants and range delivery.
6. Mail intents, the SMTP transport, the ambiguous-outcome state and test mode.
7. The [caching contract](platform-services.md#caching) with its two-instance tests, then the debug bar.
8. The [acceptance scenario](publishing.md#bilingual-resource-acceptance-scenario) from end to end, and a restore.

### Stage 4: developer release

1. The module registry, manifest validation, module migrations and the [sample module](themes-and-modules.md#example-resource-tools-module), built only from documented contracts.
2. Forms and actions on the same validation and capability checks as the admin.
3. The importer: inventory, mapping, checkpointed materialization and the reconciliation report.
4. Schema export and import with a conflict report, and the published OpenAPI document.
5. An upgrade from the stage 3 release with populated fixtures, including a partially provisioned type.
6. Freezing `theme_api` 1.0 and `extension_api` 1.0.

## Tests and measurements

The behavior suite is this specification in executable form. Its sources are the [required test contracts](storage.md#required-test-contracts), the [acceptance scenario](publishing.md#bilingual-resource-acceptance-scenario) and the acceptance exercises that close [platform services](platform-services.md#deployment-upgrade-and-restore). Each item there becomes a named test before the code that satisfies it is merged.

- **Engines.** One connection string per engine comes from the environment. An engine whose variable is unset is skipped, and CI sets all of them against disposable servers.
- **Determinism.** The clock and the ID source are injected. No test sleeps.
- **Interruption.** Named failure points end a provisioner, a worker or a transport at a chosen step.
- **Fakes.** SMTP, the webhook receiver and file store faults run in process.
- **Two instances.** A mode that runs two application instances on one database covers cache and lease behavior.
- **Rendering.** Output of the fixture theme is compared with golden HTML.
- **Upgrades.** From the stage 3 release on, every release leaves a populated database fixture that later upgrade tests start from.

The starting budgets are proposals that make a regression visible. Replace them with measured targets at the end of stage 1 and again at the end of stage 3. Query counts hold on any hardware. Times refer to the reference machine chosen in stage 0, with the data sets from [Search, fit and measurements](storage.md#search-fit-and-measurements).

| Operation | Starting budget |
| --- | --- |
| Warm cache hit | At most 3 indexed reads and no render |
| Uncached detail page | At most 12 queries, independent of the number of repeater rows |
| Cross-type archive page of 20 items | At most 2 queries plus one batch per type on the page |
| Saving a draft with 500 nested rows | One transaction, p95 under 500 ms |
| Publication | One transaction, p95 under 250 ms |
| Provisioning a type | Resumes after an interruption at any step without manual repair |
| Restoring the 100,000-item fixture | Completes unattended and passes verification |

## Decision schedule

Each decision has a default, so a missing answer never blocks the work. Evidence that changes one is recorded with the decision. The background is in [Decisions that need evidence](compatibility.md#decisions-that-need-evidence).

| Decision | Due | Default |
| --- | --- | --- |
| Certified database lines | Before stage 0 | PostgreSQL 17, MySQL 8.4 and MariaDB 11.4 as the floor, plus the newest long-term line of each |
| Keep the table pair per type | End of stage 1 | Keep it, unless provisioning, upgrade or restore misses its budget at 100 types |
| Published-value projection for filters | End of stage 1 | Not added |
| Theme language | End of stage 2 | `html/template` |
| Native block format or Gutenberg tooling | End of stage 2 | Native blocks with Tiptap |
| Message catalog format | End of stage 2 | go-i18n |
| Granularity of cache dependencies | End of stage 3 | The six coarse scopes |
| Offering the bounded CDN policy | End of stage 3 | Strict policy only |
| Module migration format | Start of stage 4 | One script per engine family |
| Theme and extension API names | End of stage 4 | Frozen as 1.0 |
| Downloadable executable modules, several sites per installation | After 1.0 | Not offered |

## Risks

| Risk | Signal | Response |
| --- | --- | --- |
| Table count grows with types and slows provisioning, upgrades and backups | The 100-type benchmark misses a budget | Batch DDL and backfills, promote fewer fields to typed indexes, and revisit the layout before stage 2 depends on it |
| A public filter slows as revisions accumulate | Filter cost rises with retained revisions | Add the published-value projection |
| Behavior drifts between engines | The suite fails on one engine only | Fix it in the adapter or change the contract for all three. Never special-case in a service |
| Template inheritance forces duplicated layouts | The designer trial repeats the same workaround | Decide on Scriggo before the theme API is frozen |
| Imported WordPress content loses structure | The import fixture shows blocks that cannot be edited again | Trial the Gutenberg tooling and keep the sanitized static fallback |
| A cache serves something a commit withdrew | A two-instance test fails | Disable that cache until it is fixed. Every scenario passes without it |
| Parity work crowds out the contracts | A stage contains features from the broader column | Move them to stage 5 and the feature ledger |

## Releases

Releases are pre-1.0 until stage 4 closes. The first public pre-release follows stage 3. Version 1.0 requires the stage 4 gates, frozen `theme_api` and `extension_api` versions, and an upgrade from the previous release demonstrated with a populated fixture on every certified engine. The product follows semantic versioning. The theme API, the extension API, the REST prefix, schema versions and event versions are each versioned on their own. [Semantic Versioning](https://semver.org/)

## Not planned until a decision changes

Each of these would change the architecture, not extend it.

- Executing PHP plugins or themes.
- Hosting themes from authors the operator does not trust.
- Several tenants in one installation.
- A guarantee of lossless Gutenberg round trips.
- Compatibility with WordPress client APIs.
