# Pressprout architecture

Pressprout is a self-hosted publishing system in development, written in Go. A site owner defines content types and custom fields, an editor publishes independently in each language, and a designer installs a theme without rebuilding the server. A single installation runs against MySQL, MariaDB, or PostgreSQL. All types share immutable revisions with versioned JSON fields. Fields declared filterable are indexed for the current public selection.

For task-oriented guides, start with the [release documentation index](site/README.md). It links the authored chapters, an [illustrated article workflow](site/illustrations.md), and copyable examples for development, operations and ordinary documentation imports.

The architecture documents below include implemented contracts and design targets. The first release target is one site per installation. Treat a design target as available only when its implementation and acceptance criteria are complete; a documentation draft is not a release approval.

## Design documents

| Document | Question it answers |
| --- | --- |
| [Storage architecture](storage.md) | Where does each value live, how do cross-type queries work, and how does a failed schema change resume? |
| [Publishing and editorial contracts](publishing.md) | What happens to content, fields, permissions, routes and translations from draft through publication? |
| [Editorial workflows](editorial-workflows.md) | How do editors recover changes, review revisions, schedule campaigns, manage shared sections and media rights, and coordinate changes across sites? |
| [AI editorial assistant](editorial-workflows.md#ai-editorial-assistant) | How do editors use local models or share a saved article with an external MCP client, review text and SEO proposals, and place existing or generated images? |
| [Themes and modules](themes-and-modules.md) | What can a designer install, what can a module extend, and who is trusted to do each? |
| [Platform services and operations](platform-services.md) | How are downloads, mail, jobs, caching, request diagnostics, updates and recovery delivered? |
| [Upgrades and deployment](upgrades-and-deployment.md) | How does the read-only candidate preflight lead into a rehearsed maintenance-window upgrade and recovery? |
| [Outbound HTTP](outbound-http.md) | What bounds and delivery guarantees apply to provider calls? |
| [WordPress compatibility and release scope](compatibility.md) | Which capabilities belong in the product, which data can be imported, and what proves the first release works? |
| [Implementation roadmap](roadmap.md) | In which order is it built, what closes each stage, and which decisions are due when? |
| [Release documentation bundles](release-documentation.md) | How are independently authored language editions packaged, verified and reconciled with native drafts? |

## Deployment and request flow

A small site needs the Pressprout process, one supported SQL server and a private directory for file objects. The process serves HTML and a versioned REST API, embeds the built admin application and can run a background worker. Uploaded media, installed themes and operator configuration live on persistent storage. The admin build uses Node at development or release time. A site operator can install the resulting binary without a JavaScript runtime.

The browser loads the publishing workspace after the server confirms an editor's session. In the schema 218 candidate suite, sign-in and password reset each fetched 256,152 uncompressed JavaScript body bytes across three modules on a cold Chrome load. The earlier unsplit workspace required 698,726 bytes. The AI panels and writing guides add 204,438 bytes when requested. An editor without these tools can open and edit a draft without fetching that code. Changing interface language reuses the loaded code. [Browser regression](../admin/test/workspace-chunk-browser.mjs)

```mermaid
flowchart LR
    Visitor[Visitor] --> Public[Public HTTP]
    Editor[Editor] --> Admin[Admin and REST]
    Operator[Operator CLI] --> Services
    Client[External LLM client] -->|MCP over stdio| Bridge[Pressprout MCP command]
    Bridge -->|Article-scoped token| Admin
    Admin --> Services[Go application services]
    Services -->|Selected text or an editorial brief| AI[Optional local Ollama model]
    Public --> Read[Published content and access policy]
    Services --> DB[(One SQL database)]
    Read --> DB
    Read --> Theme[Theme renderer]
    Theme --> HTML[HTML response]
    Public --> Files[Authorized file delivery]
    Files --> Storage[(Private file store)]
    DB --> Worker[Outbox worker]
    Worker --> Services
    Worker --> Mail[Mail and webhook providers]
    DB --> ImageWorker[Image generation worker]
    ImageWorker -->|Generation brief| ImageProvider[Optional local stable-diffusion.cpp server]
    ImageWorker -->|Private image version| Storage
```

An HTTP request to a public article first resolves the configured site and normalized path. Publishing supplies the visible revision. The access service evaluates the principal and resource before a cached response can be used. The renderer receives that revision's presentation data, theme generation and locale. The route, publication decision and selected template are available to a developer inspecting the request.

An external AI client starts the MCP command on the client's machine. The command calls the site's editorial API using a short-lived grant for one saved article. The site checks the shared fields, revision and current editor permissions. A submitted proposal waits in the publishing desk for review. The operator can approve an artwork brief through the same image worker used for a manually requested illustration. [AI feature list](../README.md#ai-integration) · [Client setup](../README.md#connect-an-external-ai-client-to-a-saved-article)

An editor saving a change uses the same application services as the CLI and importer. Saving a draft creates a revision. Publishing moves the public pointer and updates routes, listings, audit and outbox in one database transaction. A worker performs durable side effects after commit. A timeout at an external service cannot undo the publication or certify that the service accepted a message.

## Package and ownership boundaries

Use one Go module and one executable named `pressprout`. Keep the initial implementation a modular monolith. Publication requires one transaction across several related tables, and a single deployment keeps theme assets, editor contracts and renderers compatible. The following package map is proposed. It describes ownership and permitted dependencies without requiring an empty directory for every row.

| Owner | Responsibilities and contract |
| --- | --- |
| `cmd/pressprout`, `internal/app`, `internal/config` | Commands and signals, validated configuration, dependency construction, module registration, HTTP and worker lifecycle. Only this composition layer selects a database driver, storage backend or mail transport. |
| `internal/content` | Content types, versioned field schemas, immutable article revisions, block documents, taxonomy and relationships. Returns typed values with explicit absence and validation errors. |
| `internal/publishing` | Schedules, public revision selection, canonical routes and redirects, publication transactions and visible listing projections. Calls the access policy and content services. |
| `internal/access` | Principals, sessions, roles, capabilities, site grants and ownership rules. Supplies both single-object decisions and equivalent restrictions for list queries. |
| `internal/rendering` | Theme loading, template lookup, presentation models, asset generations and page rendering. Owns the compiled template sets and the anonymous HTML cache. Consumes authorized content in batches. |
| `internal/media`, `internal/downloads` | Media owns blobs, versions and variants. Downloads owns packages, delivery grants and quotas. Other packages reference stable IDs. |
| `internal/editorialai`, `internal/editorialmcp`, `internal/imagegen` | The local text adapter validates writing, SEO and media proposals. The MCP command exposes the saved-draft, eligible-cover and proposal tools to an external client. The image worker submits durable jobs to the configured provider and imports completed images as private media. |
| `internal/jobs`, `internal/mail`, `internal/diagnostics` | Durable work, transport routing and request instrumentation. Each has an independent retention policy and permission boundary. |
| `internal/i18n`, `admin/src/desk-language.tsx` | Go resolves content languages and theme messages. The desk selects a browser preference and supplies typed interface catalogs to its React components. |
| `internal/builtinmodules` | The registry of built-in modules: IDs, titles, defaults, dependencies, the serve settings each needs and the per-request module set that routes, templates and commands read. A leaf package with no other internal imports. Module state lives in `module_states`. |
| `internal/importer` | Maps external exports through the content and publishing services and owns its identity map and checkpoints. |
| `internal/seo`, `internal/forms` | Bundled product modules. SEO composes metadata from published routes and content. Forms validate declared fields and invoke named, authorized actions. |
| `internal/storage`, `internal/httpapi` | Storage implements repository and transaction interfaces with SQL. HTTP translates requests, sessions and domain results into responses. Transport handlers must go through the application services. |

Consumer packages own small interfaces for the operations they need. Keep the connection pool, dialect selection and SQL inside storage. The publish service coordinates work against a single transaction supplied by storage. A module contributes through host registration or versioned events. Explicit registration at startup makes module order and failures visible. Expose a public SDK package only when its types and compatibility rules are ready for third-party builds.

Dependencies point inward. Transport code (HTTP handlers, commands, workers) calls application services, services call domain packages, and only the storage and integration adapters touch SQL, the file store or the network. Time, ID generation, the file store and every outbound transport are injected interfaces. Named failure points sit at the steps the acceptance scenarios interrupt: between provisioning steps, after an outbox claim and after an external send. The behavior suite can therefore stop the clock, end a worker at a chosen step and drop an SMTP acknowledgment without a real outage.

### Repository and build

```text
cmd/pressprout/                  commands, signals, one call into internal/app
internal/                        the packages in the table above, plus buildinfo
internal/storage/migrations/     embedded .up.sql and .down.sql core migrations (one squashed baseline, then one file per change), one set per engine family
admin/                           React and TypeScript admin as its own npm package; dist/ is embedded
themes/starter/                  reference parent theme with its validation fixtures
testdata/                        the bilingual resource library and WordPress import samples
docs/                            this specification
```

A Linux distribution build bundles the admin application and compiles the Go executable with `CGO_ENABLED=0`. The `version` command reads the embedded Go module and VCS metadata and reports the supported schema and API versions. `version --sha256` also identifies the exact executable. Containers can use the same binary and its `healthcheck` command. [Build and run Pressprout](../README.md#try-the-prototype)

## Technology decisions

| Decision | Choice and rationale | Reconsider when |
| --- | --- | --- |
| HTTP and distribution | Supported Go toolchain, standard HTTP handlers and embedded assets. Use chi for grouped routes and middleware. Start with a single process and allow a worker-only role for installations that need it. [chi](https://github.com/go-chi/chi) | Worker load, availability or scaling measurements justify independent process instances. |
| Persistence | Use `database/sql`, pgx's standard-library adapter for PostgreSQL, and go-sql-driver/mysql for MySQL and MariaDB. Use golang-migrate for versioned application migrations: embedded `.up.sql` and `.down.sql` files, one history table for the core and one per module. Register site-defined types transactionally as data. Use separate resumable backfills for upgrades. Explicit SQL lets reviewers inspect query plans on all three engines. [Go database access](https://go.dev/doc/database/) · [pgx](https://github.com/jackc/pgx) · [MySQL driver](https://github.com/go-sql-driver/mysql) · [golang-migrate](https://github.com/golang-migrate/migrate) | A subset of fixed queries becomes repetitive enough to justify code generation. Keep type registration independent of schema DDL. |
| Public themes | Use Go `html/template` with a CMS-defined hierarchy for operator-installed packages. Templates can load at runtime and the engine escapes substitutions for their output context. [Go HTML templates](https://pkg.go.dev/html/template) | The designer trial demonstrates that native inheritance or macros materially reduce duplicated layouts. Compare Scriggo on the same theme. |
| Admin and document format | Use React and TypeScript for the admin. A native versioned block tree describes page composition. Use Tiptap for rich text within a block. Validate and render supported nodes in Go. [Tiptap persistence](https://tiptap.dev/docs/editor/core-concepts/persistence) | Lossless editing of specific Gutenberg blocks becomes a release requirement. Trial the standalone WordPress editor against the same import fixtures. [WordPress custom editor](https://developer.wordpress.org/block-editor/how-to-guides/platform/custom-block-editor/) |
| Extensions | Installable declarative packages for schemas and themes, explicit compiled Go registration for trusted behavior. Capability-scoped WebAssembly is a future option. Go shared plugins couple the build environments of the host and plugin. [Go plugin constraints](https://pkg.go.dev/plugin) · [wazero](https://wazero.io/docs/) | A named feature needs third-party executable installation independently of a host build. |
| Process and telemetry | urfave/cli commands with environment sources feed one validated configuration, and secrets come from `*_FILE` options. zerolog writes structured logs, Prometheus metrics use a dedicated registry and OpenTelemetry spans are an optional export. [Operator interface](platform-services.md#operator-interface-and-configuration) · [urfave/cli](https://github.com/urfave/cli) · [zerolog](https://github.com/rs/zerolog) · [Prometheus client](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus) | An operator needs to change at runtime something that is configuration today. It then becomes a setting in SQL. |
| API contract | Versioned REST described by one OpenAPI document, with problem-details errors. The admin is its first client and gets no private endpoints. [REST outcomes](publishing.md#rest-outcomes) | A consumer needs a query shape REST cannot serve within its declared bounds. |
| Editorial AI | Ollama produces structured writing and SEO suggestions. MCP gives an external model client tools scoped to one saved revision. Image generation uses a durable job and imports the result into the private media library. Editors select the changes and use the existing save and publication workflows. [AI capabilities](../README.md#ai-integration) | A second built-in text or image provider is needed. Verify which fields leave the site, how the editor reviews a stale suggestion and how the worker avoids submitting an image job twice after a lost response. [Acceptance scenarios](roadmap.md#ai-editorial-assistant-mvp) |
| Languages | Every built-in text is English in code and translated by catalog files per BCP 47 tag, so a language is added by adding files: the desk's `admin/src/locales`, the host's public texts in `internal/i18n/locales`, mail built-ins in `internal/mail/templates/locales`, the built-in theme in `internal/rendering/locales` and the visual design in `internal/themes/visual`. The Go theme renderer validates package catalogs and uses `x/text` for language matching and plurals. The React desk keeps English texts in typed catalogs, loads one language's catalog file from `admin/src/locales` at a time and uses browser `Intl` rules to present counts, numbers and times. Editorial translations are content items in SQL. [Theme catalog loader](../internal/i18n/theme.go) · [Desk language provider](../admin/src/desk-language.tsx) | Review tooling and shared terminology when adding a desk language or exposing a module's own interface catalog. |
| State and integrations | SQL is authoritative for editorial and delivery decisions. File bytes belong in private storage. Start with database-backed search and a SQL outbox. | A measured workload needs external search, multiple worker processes or object storage. Each adapter must preserve visibility and recovery semantics. |
| Caching | In-process, byte-bounded caches keyed by immutable identity and generation. Every hit is checked against SQL first, so a commit takes effect without an invalidation message. `singleflight` collapses concurrent misses. [Caching contract](platform-services.md#caching) · [singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight) | Measured re-rendering across instances justifies a shared cache, or a measured hit ratio justifies tracking individual dependencies. |

## System-wide invariants

1. A **content type** owns its versioned field definitions. A **content item** is one localized object. A **translation group** links items in different locales. A **revision** is an immutable snapshot addressed by `(content_id, revision)` in the shared table. A field or type can retain its ID across label changes.
2. Drafts may coexist with a published revision. Public lists, feeds, search, sitemaps, protected downloads and page rendering all use an authorized published view. Preview resolves an explicitly authorized revision and theme generation.
3. Every shared resource has a site scope. A domain is resolved from configured site settings before constructing absolute URLs. The initial deployment supports one site. Network-wide administration and tenant isolation require their own release criteria.
4. Values accepted through the admin, REST, a form, a worker or an import receive the same schema validation and access checks. Role names group capabilities. The action, site, object, locale and workflow state determine effective access.
5. An operation that sends mail, invokes an external integration or rebuilds an external index records durable intent inside the originating transaction. Each consumer handles retries. An audit record, an outbox message and a debug trace have different readers and retention requirements.
6. The product may serve from its cache only after checking current access and visibility. Cache keys embed publication and dependency generations, so the transaction that changes public state also retires the entries that depended on it. Public caches outside Pressprout require a purge or bounded-staleness contract. Deploy paths that promise immediate revocation behind an authorization-aware origin or gateway.
7. Each supported database must pass the same behavioral contract. Identical query text, native ranking, locale-specific sort orders and query plans are separate backend concerns.
8. A secret is referenced and never stored. Configuration and SQL hold the name or path of a credential. Logs, traces, events, exports and the content backup never contain its value.

## Trust boundaries

Each party is trusted for one thing. The last column names what holds the line, and the linked documents give the details.

| Party | Trusted to | Not trusted to | Held by |
| --- | --- | --- | --- |
| Visitor | Read published public content | See a draft, a private item or a file without a grant | The published view, the access gate, download grants |
| Form submitter | Create a submission through declared fields | Run a privileged action or publish | The form's declared authority, rate and size limits |
| Editor, translator, publisher | Act within granted capabilities, locale and workflow state | Exceed them through REST, a command or a worker | Capability checks at service entry points |
| Theme manager | Change a theme's design tokens and visual design, preview and activate the result (`themes`) | Install a package or add scripts | Typed, validated tokens saved as a generated child release |
| Theme author | Decide the HTML, CSS and scripts visitors receive | Query SQL, reach the network or read beyond the presentation model | Operator-only installation, reviewed helpers, script-free previews, optional dedicated desk hostname |
| Declarative package | Register schemas, layouts and catalogs | Execute server code | Validation at installation |
| Compiled Go module | Run in process with the application's privileges | Nothing can be withheld, since native code cannot be sandboxed | The operator's custom build; declared capabilities make its use reviewable |
| Operator | Install, configure, migrate and restore | Act without a record | Host access and the audit trail |
| Identity provider | Prove that a browser controls one exact issuer and subject | Choose which local account that opens, grant a role, or link an identity by its email address | A link made by a local operator or by the password-confirmed account holder, pinned to that account's credential and session; site-local grants |
| External editorial AI client | Read selected saved fields, or the full saved article and retained history when explicitly consented; save a native draft only with save consent | Switch to an unapproved article, publish, exceed the owner's current capabilities or select new private media | A short-lived revision-bound MCP grant, explicit operation consent, current permission checks and conditional native writes; publication remains a separate editorial action |
| AI agent over remote MCP | Act for one consenting user with that user's current role, limited to the granted capability scopes and the user's language; save drafts, upload media and request publication | Connect without the site switch, the user's agents capability and an allowed client; outlive the site's connection lifetime (eight hours by default, at most 30 days), signing out everywhere or revocation; publish, unpublish, schedule or trash without a person's approval unless a user manager allowed it for the connection | OAuth 2.1 with S256 PKCE, exact or native-loopback redirects, allowlisted client ID metadata documents, rotating refresh tokens with reuse revocation, a per-call role and scope intersection, and the desk approval inbox. A personal key over MCP gets reads and draft-only writes and lives at most 30 days. [Remote MCP](remote-mcp.md#agent-connections) |
| External provider | Receive the minimum data its job needs | Decide publication or access, or be assumed to have accepted a message | The outbox, idempotency keys and signature checks |
| Imported content | Be stored as data | Execute as shortcodes, PHP or scripts | The sanitizer, mapped renderers and quarantine of unresolved data |

## First end-to-end site

Build toward a bilingual resource library. An operator installs a parent theme and a child override for resource pages. An editor creates a resource with a repeatable field and a protected PDF. A translator edits the English title and file while the Ukrainian and English publications remain live. A publisher schedules that exact English revision. Visitors get the correct localized page, canonical link and permitted file. A developer can see the chosen template and the queries that loaded its model.

The same fixture must survive two simultaneous edits, a worker restart, an interrupted type migration, a theme rollback and a backup restore on every target database. This makes the first site exercise the commitments most expensive to change after people have built themes or imported content.
