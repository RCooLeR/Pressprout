# Pressprout architecture

Pressprout is a proposed self-hosted publishing system written in Go. A site owner defines content types and custom fields, an editor publishes independently in each language, and a designer installs a theme without rebuilding the server. A single installation runs against MySQL, MariaDB, or PostgreSQL. Each post type owns two physical tables for its article revisions and metadata.

This specification defines the intended behavior before implementation. The first release target is one site per installation. Database versions, package formats and interfaces described here are design targets until their acceptance scenarios pass.

## Design documents

| Document | Question it answers |
| --- | --- |
| [Storage and database portability](storage.md) | Where does each value live, how do cross-type queries work, and how does a failed schema change resume? |
| [Authoring and publishing](publishing.md) | What happens to content, fields, permissions, routes and translations from draft through publication? |
| [Custom themes and modules](themes-and-modules.md) | What can a designer install, what can a module extend, and who is trusted to do each? |
| [Platform services and operations](platform-services.md) | How are downloads, mail, jobs, request diagnostics, updates and recovery delivered? |
| [WordPress compatibility and delivery](compatibility.md) | Which capabilities belong in the product, which data can be imported, and what proves the first release works? |

## Deployment and request flow

A small site needs the Pressprout process, one supported SQL server and a private directory for file objects. The process serves HTML and a versioned REST API, embeds the built admin application and can run a background worker. Uploaded media, installed themes and operator configuration live on persistent storage. The admin build uses Node at development or release time. A site operator can install the resulting binary without a JavaScript runtime.

```mermaid
flowchart LR
    Visitor[Visitor] --> Public[Public HTTP]
    Editor[Editor] --> Admin[Admin and REST]
    Operator[Operator CLI] --> Services
    Admin --> Services[Go application services]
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
```

An HTTP request to a public article first resolves the configured site and normalized path. Publishing supplies the visible revision. The access service evaluates the principal and resource before a cached response can be used. The renderer receives that revision's presentation data, theme generation and locale. The route, publication decision and selected template are available to a developer inspecting the request.

An editor saving a change uses the same application services as the CLI and importer. Saving a draft creates a revision. Publishing moves the public pointer and updates routes, listings, audit and outbox in one database transaction. A worker performs durable side effects after commit. A timeout at an external service cannot undo the publication or certify that the service accepted a message.

## Package and ownership boundaries

Use one Go module and one executable named `pressprout`. Keep the initial implementation a modular monolith. Publication requires one transaction across several related tables, and a single deployment keeps theme assets, editor contracts and renderers compatible. The following package map is proposed. It describes ownership and permitted dependencies without requiring an empty directory for every row.

| Owner | Responsibilities and contract |
| --- | --- |
| `cmd/pressprout`, `internal/app` | Configuration, dependency construction, module registration, HTTP and worker lifecycle. Only this composition layer selects a database driver, storage backend or mail transport. |
| `internal/content` | Content types, versioned field schemas, immutable article revisions, block documents, taxonomy and relationships. Returns typed values with explicit absence and validation errors. |
| `internal/publishing` | Schedules, public revision selection, canonical routes and redirects, publication transactions and visible listing projections. Calls the access policy and content services. |
| `internal/access` | Principals, sessions, roles, capabilities, site grants and ownership rules. Supplies both single-object decisions and equivalent restrictions for list queries. |
| `internal/rendering` | Theme loading, template lookup, presentation models, asset generations and page rendering. Consumes authorized content in batches. |
| `internal/media`, `internal/downloads` | Media owns blobs, versions and variants. Downloads owns packages, delivery grants and quotas. Other packages reference stable IDs. |
| `internal/jobs`, `internal/mail`, `internal/diagnostics` | Durable work, transport routing and request instrumentation. Each has an independent retention policy and permission boundary. |
| `internal/seo`, `internal/forms` | Bundled product modules. SEO composes metadata from published routes and content. Forms validate declared fields and invoke named, authorized actions. |
| `internal/storage`, `internal/httpapi` | Storage implements repository and transaction interfaces with SQL. HTTP translates requests, sessions and domain results into responses. Transport handlers must go through the application services. |

Consumer packages own small interfaces for the operations they need. Keep the connection pool, dialect selection and SQL inside storage. The publish service coordinates work against a single transaction supplied by storage. A module contributes through host registration or versioned events. Explicit registration at startup makes module order and failures visible. Expose a public SDK package only when its types and compatibility rules are ready for third-party builds.

## Technology decisions

| Decision | Choice and rationale | Reconsider when |
| --- | --- | --- |
| HTTP and distribution | Supported Go toolchain, standard HTTP handlers and embedded assets. Use chi for grouped routes and middleware. Start with a single process and allow a worker-only role for installations that need it. [chi](https://github.com/go-chi/chi) | Worker load, availability or scaling measurements justify independent process instances. |
| Persistence | Use `database/sql`, pgx's standard-library adapter for PostgreSQL, and go-sql-driver/mysql for MySQL and MariaDB. Use Goose for versioned application migrations. Site-defined types require a separate resumable provisioner. Explicit SQL lets reviewers inspect query plans on all three engines. [Go database access](https://go.dev/doc/database/) · [pgx](https://github.com/jackc/pgx) · [MySQL driver](https://github.com/go-sql-driver/mysql) · [Goose](https://github.com/pressly/goose) | A subset of fixed queries becomes repetitive enough to justify code generation. Keep the runtime type provisioner independent. |
| Public themes | Use Go `html/template` with a CMS-defined hierarchy for operator-installed packages. Templates can load at runtime and the engine escapes substitutions for their output context. [Go HTML templates](https://pkg.go.dev/html/template) | The designer trial demonstrates that native inheritance or macros materially reduce duplicated layouts. Compare Scriggo on the same theme. |
| Admin and document format | Use React and TypeScript for the admin. A native versioned block tree describes page composition. Use Tiptap for rich text within a block. Validate and render supported nodes in Go. [Tiptap persistence](https://tiptap.dev/docs/editor/core-concepts/persistence) | Lossless editing of specific Gutenberg blocks becomes a release requirement. Trial the standalone WordPress editor against the same import fixtures. [WordPress custom editor](https://developer.wordpress.org/block-editor/how-to-guides/platform/custom-block-editor/) |
| Extensions | Installable declarative packages for schemas and themes, explicit compiled Go registration for trusted behavior. Capability-scoped WebAssembly is a future option. Go shared plugins couple the build environments of the host and plugin. [Go plugin constraints](https://pkg.go.dev/plugin) · [wazero](https://wazero.io/docs/) | A named feature needs third-party executable installation independently of a host build. |
| State and integrations | SQL is authoritative for editorial and delivery decisions. File bytes belong in private storage. Start with database-backed search, a SQL outbox and an optional local render cache. | A measured workload needs external search, multiple worker processes, object storage, or a shared cache. Each adapter must preserve visibility and recovery semantics. |

## System-wide invariants

1. A **content type** is the schema and owns the article/metadata pair. A **content item** is one localized object. A **translation group** links items in different locales. A **revision** is an immutable snapshot addressed by `(content_id, revision)`. A field or type can retain its ID across label changes.
2. Drafts may coexist with a published revision. Public lists, feeds, search, sitemaps, protected downloads and page rendering all use an authorized published view. Preview resolves an explicitly authorized revision and theme generation.
3. Every shared resource has a site scope. A domain is resolved from configured site settings before constructing absolute URLs. The initial deployment supports one site. Network-wide administration and tenant isolation require their own release criteria.
4. Values accepted through the admin, REST, a form, a worker or an import receive the same schema validation and access checks. Role names group capabilities. The action, site, object, locale and workflow state determine effective access.
5. An operation that sends mail, invokes an external integration or rebuilds an external index records durable intent inside the originating transaction. Each consumer handles retries. An audit record, an outbox message and a debug trace have different readers and retention requirements.
6. The product may serve from its cache only after checking current access and visibility. Public caches outside Pressprout require a purge or bounded-staleness contract. Deploy paths that promise immediate revocation behind an authorization-aware origin or gateway.
7. Each supported database must pass the same behavioral contract. Identical query text, native ranking, locale-specific sort orders and query plans are separate backend concerns.

## First end-to-end site

Build toward a bilingual resource library. An operator installs a parent theme and a child override for resource pages. An editor creates a resource with a repeatable field and a protected PDF. A translator edits the English title and file while the Ukrainian and English publications remain live. A publisher schedules that exact English revision. Visitors get the correct localized page, canonical link and permitted file. A developer can see the chosen template and the queries that loaded its model.

The same fixture must survive two simultaneous edits, a worker restart, an interrupted type migration, a theme rollback and a backup restore on every target database. This makes the first site exercise the commitments most expensive to change after people have built themes or imported content.
