# Implementation roadmap

[Architecture overview](README.md)

The other documents say what Pressprout must do. This one orders the work: what is built first, what evidence closes each stage and which decisions are due before a stage can start. It carries no dates. A stage ends at its gate.

## Ordering principle

The [editorial workflow requirements](editorial-workflows.md) add recovery and revision approval, a publication calendar with expiration, reusable sections, media rights, a content quality queue, selective promotion and cross-site syndication. Recovery and review can ship independently. Calendar actions reuse the worker and approval checks. Usage lookup underpins shared sections, media replacement and impact previews. Cross-site coordination builds on those local contracts.

Build first what is most expensive to change once people have themes, modules or content. The storage layout on three engines comes first, because every other part reads through it. The theme engine and the block format come second, because designers and imported content will depend on them. Only then does the first usable site assemble the remaining services. Extension and import contracts follow the site they extend. Parity work starts when the contracts it builds on are frozen.

Three rules hold in every stage.

- A change is merged only when the behavior suite passes on every certified engine. Engine-specific code lives only in the storage adapters.
- Work lands as vertical slices. A slice carries its service, its storage on all engines, its behavior tests and the correction of any document it proves wrong.
- A stage is finished when the exit condition of its gate has been demonstrated, never when its code exists.

## Stages

Gates are defined in [Release gates](compatibility.md#release-gates).

The first local release candidate includes the agreed scope through stage 5, including independent network sites and the visual theme editor accepted by the owner. Schema 218 passed the native suites, populated upgrades and 100,000-item recovery checks on six database versions. Theme and extension authors can target API `1.0.0`. [Release checks](compatibility.md#release-gates) · [Supported workflows](compatibility.md#feature-ledger)

| Stage | Delivers | Closes |
| --- | --- | --- |
| 0. Foundations | The [repository layout](guides/quickstart.md#1-build-or-inspect-the-binary), `serve`, `migrate` and `check`, configuration, logging, core migrations, the three-engine test harness, and one seeded page served through route, published item and template. | No gate. The empty behavior suite runs in CI on the floor line and the newest long-term line of each engine. |
| 1. Storage proof | Transactional type registration, shared revisions with JSON fields, public typed indexes, concurrent draft saves, atomic publication, cross-type archives, populated upgrades, backup and restore, and a 5/100-type benchmark. | Storage and recovery, and the first measurements for Operational fit. |
| 2. Theme and editor proof | Theme installation, validation, activation and rollback, parent and child selection, the presentation model and helpers, block documents with rich text, a minimal schema builder, preview on its own origin and template diagnostics. The same brief authored in Scriggo, and the Gutenberg import fixture compared. | Theme and editor. |
| 3. First usable site | Accounts, roles and sessions, translations and shared values, schedules and the outbox worker, the head composer with sitemap and redirects, protected downloads, SMTP mail, the caching contract, the debug bar and the admin screens the resource library needs. | Publishing and integrations. |
| 4. Developer release | Module registration with the sample module, forms and actions, the WordPress importer, schema export and import, the published OpenAPI document, upgrade and backup commands and operator documentation. | Extensibility and migration, and Operational fit. |
| 5. Parity expansion | One capability at a time from the broader column of the [capability map](compatibility.md#capability-map), each with its own fixture. | Its entry in the [feature ledger](compatibility.md#feature-ledger). |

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

1. Register the type and its retained schema in one transaction. Test interruption, retry and simultaneous registration.
2. Draft save: revision allocation, the full snapshot insert, validation of the metadata tree and the stale-write conflict.
3. Publication: route claim, `published_items`, generations, audit entry and outbox row in one transaction. Race two claims for one path.
4. The typed filter API with `sameRow`, nested scope and keyset pagination, and the cross-type archive that starts from `published_items`.
5. Backup and restore of the fixture onto a clean installation, including retained schemas and the public field index.
6. Benchmark the chosen layout at 5 and 100 types. Compare full publication costs for display-only and filterable repeaters.

### Stage 2: theme and editor proof

1. Package installation and validation, rooted file access, immutable releases, the activation snapshot and rollback.
2. Template selection across parent and child, one compiled set per entry layout, the helper set and diagnostics of the lookup chain.
3. The block document format with server-side validation, rich text inside blocks and a renderer registry with a fallback for unknown blocks.
4. A minimal admin: sign-in for one seeded operator, a schema builder for the resource type and an editor with a repeater and a flexible section.
5. Preview with a scoped credential on a shared or dedicated origin.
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
9. The optional [AI editorial assistant](#ai-editorial-assistant-mvp) for drafting, localized SEO and placing existing or generated images. Exercise local inference and an external MCP client through the publishing desk. A site can run the editorial workflow with all providers disabled.
10. The [first-site installer](guides/quickstart.md#option-1-install-your-first-local-site) creates the administrator and Post and Page types on an empty database. Exercise the first bilingual publications through the desk, keyword search with all AI services disabled, concurrent installation, restart and native recovery. [Acceptance results](compatibility.md#feature-ledger)
11. [Reading settings](guides/site-layouts.md#2-homepage--blog-layouts) give a fresh host a usable homepage, an optional separate posts page per language and a configurable archive size. Exercise the language layout (default at `/`, others at `/<tag>`), route changes, withdrawal, existing root redirects, a static home alongside paginated Posts, deselection, older API clients and native recovery. Publish an older pinned Post, follow the cursor into ordinary Posts, and check that the subscription keeps its chronological order. [Pin a Post](publishing.md#sticky-posts) · [Acceptance results](compatibility.md#feature-ledger)

    Name two language editions on one host, then rename and clear one. Check the main archive, public article metadata, RSS, Atom and a private theme preview. An older settings client must preserve both names. After native recovery the same public subscriptions must still identify the same articles. [Site identity contract](../internal/storage/reading_settings_test.go)
12. [RSS and Atom subscriptions](publishing.md#subscriptions-by-content-type) use the host's item count and content mode. Verify the actual subscriber representations after publication, withdrawal, a settings change and a native restore. Include a full-text response large enough to exceed the in-memory threshold.
13. [WordPress main-feed cutover](guides/wordpress-migration.md#4-preserving-wordpress-rss--atom-subscriptions) preserves the RSS GUID and permalink flag, Atom feed and entry IDs, and source main-feed URLs. Verify multilingual membership, public-only delivery, a changed canonical link, replay, restart and native restore. Record source-theme overrides and separately verify the membership and fields of any custom subscription.
14. [Authored article excerpts](publishing.md#subscriptions-by-content-type) travel with each localized revision. Import a WXR excerpt, edit or clear it, publish it, and verify the visible summary and full body independently in RSS and Atom. Exercise archives and themes. [Reader comparison](compatibility.md#feature-ledger)

### Stage 4: developer release

1. The module registry, manifest validation, module migrations and the [sample module](themes-and-modules.md#example-resource-tools-module), built only from documented contracts.
2. Forms and actions on the same validation and capability checks as the admin. For the bilingual resource library, configure a contribution form, submit it as a visitor and review its private receipt in the desk. A permitted editor must be able to create one draft from that receipt. Retrying after a lost response must return the same draft. Verify that a translator can edit the fields in their locale and that a publisher can preview one Flexible Content layout before publishing. Restore the site and check the receipt-to-draft link, fields and public revision. [ACF Extended post action](https://www.acf-extended.com/features/modules/forms/actions/post) · [Layout preview](https://www.acf-extended.com/features/fields/flexible-content/dynamic-render)
3. Inventory, mapping, checkpointed import and reconciliation. Editors can review retained Classic articles, map individual images to library versions, and save editable text, quotations and media. A site operator can also select prose that the original theme displayed from ACF, review its native blocks and publish it through the article workflow. [Classic article compatibility](compatibility.md#classic-articles-with-images-and-quotations) · [Selected ACF text](guides/wordpress-migration.md#3-importing-terms-content-uploads-menus--comments)
4. Schema export and import with a conflict report, and the published OpenAPI document.
5. An upgrade of a populated installation, including an interrupted data upgrade. The core schema starts from one baseline, so the upgrade rehearsal waits for the first release that follows it. Then use that distributed executable and its populated fixture.
6. Freezing `theme_api` 1.0 and `extension_api` 1.0.

The bilingual contribution workflow now covers private receipt review, a linked draft, scoped editing and a single-row preview. An administrator applied field roles to an existing schema. The translator saved an allowed change, and the administrator verified the protected values and row identities. The populated upgrade and restore checks cover all six supported database lines. [Compatibility results](compatibility.md#feature-ledger)

### Stage 5: broader CMS compatibility

The product scope includes the broader column of the [capability map](compatibility.md#capability-map), including network administration and visual site editing. The first distribution and completion of the broader product are separate milestones.

| Workflow | Acceptance scenario |
| --- | --- |
| Network administration | An explicitly granted network operator registers two independently recoverable installations, manages their public and desk domains and provisions a site. A shared account receives different roles on each site. A resumable coordinated upgrade reports the outcome per installation. Each site's publications, search results and private assets stay within its scope. |
| Visual site editing | A theme manager changes global styles with visual controls, previews an immutable design on a real article and activates or rolls it back. Extend the same authoring workflow to templates, reusable template parts and navigation. Both languages, public access decisions and editorial metadata survive a theme change and native recovery. |
| Editorial, field and SEO compatibility | Exercise each additional field, conditional workflow, block, source rule and localized SEO feature in the capability map through authoring, publication, import or recovery as applicable. Distinguish imported source data from fields an editor can change natively. |
| Platform services | Exercise the remaining mail providers and routing policies, download policies and storage adapters, and diagnostic collectors on their public or operator entry points. Keep recipient, file and trace access scoped to the installation. |

The network directory starts in an existing installation and points to separately initialized sites. A directory entry identifies a site, its publication host and its public and editorial origins. Per-site databases retain their existing installation, migration and recovery contracts. The visual editor produces ordinary immutable theme releases from typed design choices. The existing preview, activation, rollback and backup paths apply to those releases. Each workflow enters the feature ledger after its acceptance scenario passes.

Network provisioning, mapped HTTPS origins, shared sign-in with independent site roles, and per-installation upgrades have passed on local installations. The schema 196 exercises include two real sites behind Caddy and two generations of restored databases. Global styles and article and archive layout ordering have also passed preview, activation and rollback. [Feature ledger](compatibility.md#feature-ledger)

Through schema 211 the visual editor also handles a shared header, footer and bilingual navigation. Operators can manage localized site and taxonomy fields, private user fields, subtree redirects and News sitemaps. Readers can submit forms asynchronously and use account-limited download grants for individual files or ZIP bundles. Mail operators can route through Postmark and receive delivery failure alerts. Editor diagnostics show timed Ollama requests. The ledger identifies which checks used a packaged browser, native recovery, or a simulated provider. [Feature ledger](compatibility.md#feature-ledger)

The owner accepted the visual editor for the first release after reviewing its style controls, section ordering, shared bilingual header, footer and menus, and the resulting article on desktop and mobile. A theme manager can preview the design on a real article and roll back an activation. [Theme authoring](guides/site-layouts.md#5-theme-layouts--visual-design)

By schema 218, editors could import editable ACF Clone groups, place selected flexible-content rows on an article, expose eligible text from those rows to site search and review a Polish Desk interface. The optional public language picker takes a reader to the canonical published edition or a configured fallback. A two-site rehearsal with the frozen executable verified that a network operator can resume an upgrade after correcting a site's identity and retain its publication. [Feature ledger](compatibility.md#feature-ledger) · [Release checks](compatibility.md#release-gates)

### Password-protected articles

Publishers can share a private post, page or custom content type with readers by setting a password on its current edition. The native presentation contract verifies edition and rendition boundaries on all six supported database versions. The [feature ledger](compatibility.md#feature-ledger) records which reader and publisher actions passed. [Publishing workflow](publishing.md#password-protected-articles)

### AI editorial assistant MVP

The [AI feature list](guides/ai-and-mcp.md#1-zero-config-remote-mcp-mcp) links each supported task to its editor workflow. The integrations can be enabled independently. Local text generation uses Ollama, illustration generation uses a background worker, and external LLM clients call the CMS through MCP. The core article and publication APIs remain the authority for saving and releasing a revision.

1. The local Ollama adapter composes new articles, proposes paragraphs and headings at a chosen position in a saved article, and revises selected text. An editor can revise words inside a root rich-text block while retaining links and marks, or request changes to the title and localized search, Open Graph and Twitter metadata. The desk stages individual choices. New articles use the ordinary creation workflow, and saved articles use revision-checked saves. [Desk setup](editorial-workflows.md#ai-editorial-assistant)
2. The media library accepts a generation brief for the local image worker, tracks its status and previews the resulting private version. Operators control sharing and rendition approval. Editors can select a cover or insert an inline image with localized alt text and a caption. Saved articles also support recommendations from the eligible media library by filename or words from an operator's description. [Image workflow](editorial-workflows.md#ai-editorial-assistant)
3. The deterministic image generation HTTP and storage contracts passed on PostgreSQL 17 and 19, MySQL 8.4 and 9.7, and MariaDB 11.4 and 12.3. A native dump and restore on each line preserved the completed receipt and held queued work. Chrome exercised the configured Ollama text adapter and SDXS image adapter on a disposable PostgreSQL site. Repeat the [editorial acceptance scenario](editorial-workflows.md#ai-editorial-assistant) when adding a provider or extending its tools.
4. Operators can run the Media generation workflow from a saved article, continue editing and review the completed illustration for the cover or a chosen inline position. A changed revision, cover or insertion point requires a new placement decision. Recovering the completed job in the same browser tab reuses its private media version. The existing site allowance, rendition approvals and draft save apply. [In-article workflow](guides/ai-and-mcp.md#local-image-generation-image-generation-module)

5. Operators can maintain a writing guide for each exact language tag. An editor can review that guide and choose whether to share it when composing, inserting text or requesting writing and SEO edits. Each request pins the selected guide version. [Site writing guides](editorial-workflows.md#ai-editorial-assistant)

6. External LLM clients can connect over Model Context Protocol (MCP) to a saved article that an editor explicitly shares. A translator authorized for one Ukrainian article can accept a proposed paragraph and library cover, dismiss the search description and save one draft revision. A site operator can also grant artwork-only access and receive a proposed brief with a cover or inline placement. Dismissal uses zero allowance. Approving from two tabs queues one private image. Both workflows require a fresh review if another editor saves first. The public article keeps its previous revision until a publisher releases the change. [Client setup](remote-mcp.md#shared-article-grants) · [Workflow](editorial-workflows.md#ai-editorial-assistant)

7. Editors can enter the names, times or phrases they want to check when reviewing text from a local model or an external MCP client. The desk shows which exact phrases each suggestion retained. For the Ukrainian event fixture, an editor can check the venue and the event time separately in the paragraph and search description, then correct the wording or accept an intentional inflection. The comparison is local to the review. [Editor steps](editorial-workflows.md#ai-editorial-assistant) · [Matching contract](../admin/test/ai-phrase-values.mjs)

On a packaged build with PostgreSQL 17, Chrome and local Ollama, the operator described two files as the reading room and the entrance. An editor found `IMG_0142.jpg` by the words `reading room`, previewed its approved JPEG and saved it as the cover. Withdrawing cover approval blocked acceptance of the outstanding proposal and eliminated the match on a new search. [Editor steps](storage.md#image-discovery) · [Native contract](../internal/httpapi/ai_media_integration_test.go)

For imported rich text, accepting an AI wording change preserves the link destination, target and relationship values. On a schema 161 package with PostgreSQL 17, Chrome and local Granite 4.1 8B, an editor changed “Read this ferry timetable” to “Check the ferry timetable” and saved revision two. Revision one stayed live until a separate publisher released the change. The URL, query, fragment and authored relationships survived. Changing a target or relationship while a suggestion is pending also requires a new review. A mock Ollama endpoint checks that these link attributes stay out of the provider request. [Browser review](../admin/test/ai-rich-browser.mjs) · [Provider request contract](../internal/editorialai/rich_text_test.go)

A Chrome rehearsal on the schema 158 Linux build combined three local Ollama requests in one Ukrainian article. An editor reviewed a paragraph insertion, search metadata and an inline library image, then saved one draft revision. A second account published it and the reader's browser decoded the image. The `granite4.1:8b` output included misspellings and mixed characters in Ukrainian. Names, spelling and SEO copy still need an editor's review. The external MCP rehearsal used client-authored proposals and verified the same save and publication boundary. [Editorial review steps](editorial-workflows.md#ai-editorial-assistant) · [MCP client setup](remote-mcp.md#shared-article-grants)

On schema 159 the image worker generated a fresh 512 × 512 illustration with a local SDXS checkpoint. In a PostgreSQL 17.11 trial the CPU provider completed one brief in 12.6 seconds from submission. The operator reviewed the private preview, saved it inline and published revision two. The same image became the cover after publishing revision three. Chrome decoded both public JPEGs. The site retained the text edited while generation was running and the earlier revisions. [Image setup](guides/ai-and-mcp.md#local-image-generation-image-generation-module) · [AI editorial workflow](editorial-workflows.md#ai-editorial-assistant)

On schema 159, two local Ollama models used the external MCP client with the tool schemas returned by Pressprout. A translator shared writing and SEO for a Ukrainian event. Both models called `read_draft` and `submit_proposal` and produced a proposal for review. Qwen 3.5 9B retained the venue, day and time in both suggestions. Granite 4.1 8B retained the day and time but changed the venue name. The pending proposal left the saved draft and public URL unchanged. The external client's tool list and proposed fields follow the active grant. [Editor workflow](editorial-workflows.md#ai-editorial-assistant) · [Tool discovery tests](../internal/editorialmcp/server_test.go)

### Hybrid reader search

An operator can compare a site's keyword and ranked results against owner-supplied judgments with `pressprout search evaluate`. The report retains the public reader's default candidate window, scores its first five results and shows each language separately. Comparing the paired cases avoids giving either mode credit for the other mode's fallback results. Acceptance on an owner's collection requires the expected paths or an explicit no-answer judgment from a reviewer familiar with that site. [Judgment file and metrics](storage.md#search-fit-and-measurements)

In a ten-case synthetic English and Ukrainian rehearsal, the evaluator's result paths matched the public reader on PostgreSQL 17 with either pgvector or MariaDB vectors. Keyword-only comparisons also ran on MySQL 8.4 and MariaDB 11.4. With the local Qwen3 model and pgvector, increasing the maximum distance from 0.64 to 1.2 kept every expected answer in the first five but added eight unjudged results across the nine answerable queries. Returned precision dropped from 10/10 to 10/18, and the expected-empty query started returning articles. Indexing only English produced six paired comparisons and four Ukrainian keyword fallbacks. [Scoring definitions](../internal/semantic/evaluation.go) · [Public search](../internal/httpserver/search.go)

The public search form offers ranked results when an operator enables the local encoder and a separate PostgreSQL/pgvector or native MariaDB vector database. A reader can switch back to keyword pagination with the query intact. The CMS always resolves candidate editions through its primary database. [Enable ranked search](platform-services.md#search-and-diagnostics) · [Storage design](storage.md#optional-semantic-search)

Four synthetic English and Ukrainian queries targeted information present only in authored excerpts. For example, “як уберегти людей від перегріву” retrieved the article whose excerpt described shading sidewalks. With local Qwen3-Embedding-0.6B and 1,024-dimensional vectors, each query returned only its intended article on both pgvector and native MariaDB. Exact keyword search found none of the four paraphrases. A literal word from the excerpt still found its article when the model was offline or the new passage index had yet to be built. The next indexing pass reused all four unchanged articles. Two additional site-specific questions have since been evaluated against the owner's judgments on the EndNote and IPOne samples. [Site-specific results](compatibility.md#feature-ledger) · [Passage construction](../internal/semantic/passages.go) · [Fallback and reader eligibility](../internal/semantic/search.go)

The first query-distance calibration used six positive paraphrases per language over a small synthetic collection, plus four unrelated queries per language. At a maximum cosine distance of 0.55 the expected article ranked first for all six English questions and one Ukrainian question. At 0.64 the counts were six and five, with zero hits for the eight unrelated queries. Some positive queries also returned lower-ranked irrelevant articles. The default threshold of 0.64 is a starting point for this Qwen3 profile. Operator and editor acceptance should compare relevance in the first five results on the site's actual content, including names, identifiers and harder near-misses, and measure response p95 and indexing lag. [Embedding model](https://huggingface.co/Qwen/Qwen3-Embedding-0.6B) · [Reader workflow](platform-services.md#search-and-diagnostics)

With the default threshold, the packaged reader route returned the intended article first for the six original paraphrases (three English and three Ukrainian) on PostgreSQL 19, MySQL 8.4 and MariaDB 11.4. Word search returned no matches for those six. Both no-answer queries returned an empty page, and the exact title and article UUID ranked first. Across 30 sequential warm public HTTP requests per primary, the median/p95 times were 202/391 ms, 193/307 ms and 178/221 ms respectively. All three used the same separate pgvector server and local Qwen3 model. These are fixture measurements. The anonymized WordPress export preserves markup but replaces the original prose, so its import counts cannot measure reader relevance. [Public route](../internal/httpserver/search.go) · [Public visibility contracts](compatibility.md#feature-ledger)

On a single MariaDB 12.3.3 instance, separate content and vector databases served those six paraphrases with a local Qwen3 model and a read-only vector account. Each expected article ranked first. Across 30 warm HTTP requests per mode, hybrid search took 232 ms at the median and 347 ms at p95. Word search took 13 ms and 20 ms. Publishing a changed article invalidated its old vector immediately. The next English indexing pass embedded one article and reused two. A repeated pass reused all three. Both a missing index table and an unavailable model returned keyword results. After a native restore, the restored site required a fresh build for each language. [Index and recovery contract](../internal/semantic/mariadb_index_test.go) · [Reproducing the index measurement](storage.md#optional-semantic-search)

## Tests and measurements

The behavior suite is this specification in executable form. Its sources are the [required test contracts](storage.md#required-test-contracts), the [acceptance scenario](publishing.md#bilingual-resource-acceptance-scenario) and the acceptance exercises that close [platform services](platform-services.md#deployment-upgrade-and-restore). Each item there becomes a named test before the code that satisfies it is merged.

- **Engines.** One connection string per engine comes from the environment. An engine whose variable is unset is skipped, and CI sets all of them against disposable servers.
- **Determinism.** The clock and the ID source are injected. No test sleeps.
- **Interruption.** Named failure points interrupt registration, migrations, workers or transports at a chosen step.
- **Fakes.** SMTP, the webhook receiver and file store faults run in process.
- **Two instances.** A mode that runs two application instances on one database covers cache and lease behavior.
- **Rendering.** Output of the fixture theme is compared with golden HTML.
- **Upgrades.** Preserve the first distributed executable, its checksum and a populated fixture for each certified engine. Subsequent releases repeat the populated upgrade from the preceding distribution and retain fixtures for the next one.

The starting budgets are proposals that make a regression visible. Replace them with measured targets at the end of stage 1 and again at the end of stage 3. Query counts hold on any hardware. Times refer to the reference machine chosen in stage 0, with the data sets from [Search, fit and measurements](storage.md#search-fit-and-measurements).

| Operation | Starting budget |
| --- | --- |
| Warm cache hit | At most 3 indexed reads and no render |
| Uncached detail page | At most 12 queries, independent of the number of repeater rows |
| Cross-type archive page of 20 items | One listing query and one body query across all types. Type-specific filters also read the schema. |
| Saving a draft with 500 nested rows | One transaction, p95 under 500 ms |
| Publication | One transaction, p95 under 250 ms |
| Provisioning a type | Resumes after an interruption at any step without manual repair |
| Restoring the 100,000-item fixture | Completes unattended and passes verification |

## Decision schedule

Each decision has a default, so a missing answer never blocks the work. Evidence that changes one is recorded with the decision. The background is in [Decisions that need evidence](compatibility.md#decisions-that-need-evidence).

| Decision | Due | Default |
| --- | --- | --- |
| Certified database lines | Before stage 0 | PostgreSQL 17, MySQL 8.4 and MariaDB 11.4 as the floor, plus the newest long-term line of each |
| Revision storage | Stage 1 | One shared immutable revision table with versioned JSON field documents |
| Published-value projection for filters | Stage 1 | Project opted-in fields and their structural ancestors in the publication transaction |
| Theme language | End of stage 2 | `html/template` |
| Native block format or Gutenberg tooling | End of stage 2 | Native blocks with Tiptap |
| Message catalog format | End of stage 2 | go-i18n |
| Granularity of cache dependencies | End of stage 3 | The seven coarse scopes (`tree` joined with the page tree) |
| Offering the bounded CDN policy | End of stage 3 | Strict policy only |
| Module migration format | Start of stage 4 | One script per engine family |
| Theme and extension API names | End of stage 4 | Implemented consumer contracts frozen at `1.0.0` with an [additive-change and major-version policy](themes-and-modules.md#consumer-api-compatibility) |
| Downloadable executable modules, several sites per installation | After 1.0 | Not offered |
| Agent connection lifetime over remote MCP | Decided | A per-site setting from one hour to 30 days, eight hours by default. Signing out of the desk keeps agent connections; signing out everywhere ends them |

## Risks

| Risk | Signal | Response |
| --- | --- | --- |
| Large field documents slow writes and increase history size | Draft-save p95 or backup growth exceeds the deployment budget | Measure document sizes and edit frequency before choosing a retention policy |
| Indexing many nested fields slows publication | Publish p95 exceeds the budget as field counts increase | Measure the affected fields and index only those used by public queries |
| Behavior drifts between engines | The suite fails on one engine only | Fix it in the adapter or change the contract for all three. Never special-case in a service |
| Template inheritance forces duplicated layouts | The designer trial repeats the same workaround | Decide on Scriggo before the theme API is frozen |
| Imported WordPress content loses structure | The import fixture shows blocks that cannot be edited again | Trial the Gutenberg tooling and keep the sanitized static fallback |
| A cache serves something a commit withdrew | A two-instance test fails | Disable that cache until it is fixed. Every scenario passes without it |
| Parity work crowds out the contracts | A stage contains features from the broader column | Move them to stage 5 and the feature ledger |

## Releases

The schema 218 local candidate passed clean installation, recovery and a populated upgrade from a retained development binary on every certified line. The core migrations were later squashed into one baseline, and the populated-upgrade rehearsal returns after the first release that follows it. The first public distribution will establish the official baseline for its successor.

Releases remain pre-1.0 until stage 4 closes. Version 1.0 requires the stage 4 gates, frozen `theme_api` and `extension_api` versions and, following the first public pre-release, a populated upgrade from the preceding distribution on every certified engine. The product follows semantic versioning. The theme API, extension API, REST prefix, schema versions and event versions have independent versions. [Semantic Versioning](https://semver.org/)

## Not planned until a decision changes

Each of these would change the architecture, not extend it.

- Executing PHP plugins or themes.
- Hosting themes from authors the operator does not trust.
- Several tenants in one installation.
- A guarantee of lossless Gutenberg round trips.
- Compatibility with WordPress client APIs.
