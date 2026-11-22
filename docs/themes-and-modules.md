# Themes and modules

[Architecture overview](README.md)

Pressprout should support installable runtime themes and an explicit extension contract. Public themes use Go `html/template`. The administration interface uses React and TypeScript. A site operator can install a theme without rebuilding Go. Executable Go extensions enter through a custom application build in v1. Declarative packages can be installed at runtime.

The manifests, helper names, APIs and paths in this document illustrate the proposed contracts for a single self-hosted site. Freeze their public names after the first theme and module pass the compatibility scenarios.

## Runtime theme packages

Use a versioned manifest, ordinary template files, translation catalogs and static assets. Package installation validates paths, size limits, checksums, compatibility and declared dependencies before making a package available. Reject absolute paths, traversal, escaping symlinks and archive collisions. Read an installed release through a directory-rooted handle such as Go's `os.Root`, so a template or asset lookup cannot resolve outside it. An installed release is immutable. A change creates a new release and generation. [Go `os.Root`](https://pkg.go.dev/os#Root)

```text
themes/
  studio.fieldnotes/1.2.0/
    theme.json
    layouts/base.html
    templates/index.html
    templates/single.html
    templates/single-resource.html
    templates/archive.html
    templates/archive-resource.html
    templates/404.html
    partials/navigation.html
    partials/resource-card.html
    blocks/core-rich-text.html
    locales/en.json
    locales/uk.json
    assets/site.css
  studio.fieldnotes-child/1.0.0/
    theme.json
    templates/single-resource.html
    assets/overrides.css
```

```json
{
  "id": "studio.fieldnotes-child",
  "version": "1.0.0",
  "theme_api": "^1.0.0",
  "parent": { "id": "studio.fieldnotes", "version": "1.2.0" },
  "entrypoints": ["single", "archive", "index", "404"],
  "assets": { "overrides": "assets/overrides.css" },
  "styles": {
    "accent": { "type": "color", "default": "#246447" },
    "content_width": { "type": "enum", "values": ["compact", "wide"], "default": "compact" }
  }
}
```

Resolve the parent to an exact installed release and record it in the activation snapshot. Disallow cycles and use a small documented maximum inheritance depth. Package identity and filesystem location are mapped by the installer, which restricts references to installed releases.

### Deterministic selection and inheritance

Generate candidates from validated route context. For a single entry the specificity order is explicit permitted layout assignment, stable content-ID override, type override, generic single, then index. For an archive it is explicit permitted layout assignment, taxonomy-and-term where relevant, taxonomy, type archive, generic archive, then index. A 404 has its own entry followed by index. Document the complete route-family table when the theme API is frozen. The resolution order must be stable across installations.

For each specificity candidate, search child first and then its parents before considering the next, less-specific candidate. Thus a parent `single-resource.html` beats a child `single.html`. A child `single-resource.html` beats the parent file of the same name. This rule preserves specific layouts while allowing predictable overrides. An explicit layout is selected from a registered allowlist of logical names. Locale-specific variants, if supported, precede the neutral variant within the same specificity and inheritance tier. Locale fallback is explicit and appears in diagnostics.

Resolve partials and block renderers by their logical names using the same child-to-parent chain. Missing required partials fail validation. A theme may deliberately call a separately named parent partial, but implicit recursive fallback must not depend on parse order.

Compile a separate template set for each resolved entry layout and theme generation. Compose its selected base, shared partials, block renderers and entry overrides in a specified order. Reject duplicate definitions within a tier. Allow replacement only through declared override rules. Parsing every page into one global set would let common block names overwrite unrelated pages, so it is unsuitable here. Register the allowed function map before parsing, validate representative executions, and publish immutable compiled sets atomically. Concurrent requests retain the generation they started with and use that set read-only. Go documents these execution and escaping rules. [`html/template` reference](https://pkg.go.dev/html/template).

### Presentation data and helpers

Templates receive a versioned presentation model containing only values and reviewed rendering helpers. For a resource page it includes the configured site display name, locale `uk`, canonical route, content identity, published revision, typed public fields, prepared navigation, pagination and already authorized related content. The identity `(content_id, revision)` selects a complete immutable snapshot. Draft values never merge into a published snapshot.

| Surface | Contract |
|---|---|
| `Content.Title`, `Content.Fields` | Typed, schema-validated public values from the selected revision. Absent and null remain distinguishable where meaningful. |
| `url`, `mediaURL`, `asset` | Resolve authorized identifiers or declared assets and enforce URL policy and locale rules. Protected downloads use their authorization service. |
| `t` | Namespaced translation key, arguments and plural information with deterministic locale fallback. |
| `renderBlocks`, `renderField` | Invoke registered, versioned renderers after validation and visibility checks. Only reviewed sanitization/rendering boundaries return trusted HTML. |
| Prepared menus and query blocks | Bounded results loaded before template execution, with stable pagination and declared dependency information. |

A resource template can render the prepared title and block tree directly.

```gotemplate
{{define "content"}}
  <article lang="{{.Locale}}">
    <h1>{{.Content.Title}}</h1>
    {{renderBlocks .Content.Body}}
  </article>
{{end}}
```

Keep helpers small and deterministic. Do not expose arbitrary SQL, unrestricted network calls, filesystem access or unbounded content queries. Declarative query blocks specify type, filters, ordering, maximum results and relationships. Application services authorize and batch them before rendering. Rendering a repeater must not cause one query per row. Helper errors carry template name and source location without exposing secrets or private field values.

The engine escapes ordinary values contextually. Do not offer a general `safeHTML` escape hatch to content editors. Imported HTML goes through a reviewed sanitizer, and URL attributes follow an explicit scheme policy. Installing a theme grants its author control over the literal HTML and scripts delivered to visitors. Go assumes this author is trusted. [template security model](https://pkg.go.dev/html/template#hdr-Security_Model) and [bluemonday sanitizer](https://github.com/microcosm-cc/bluemonday).

### Assets, styles and editor workflow

The asset resolver returns a URL containing an immutable package digest or generation and a validated relative path. A configured CDN prefix can change the origin without changing template source. Asset lookup follows declared package ownership, including inherited assets. Require an explicit override to replace an identically named file. Supply MIME types, integrity metadata when applicable and long-lived immutable caching. Keep old assets available while cached HTML can reference them. Media IDs and protected file grants are separate from theme assets.

Styles use schema-defined tokens and finite choices for colors, spacing presets, typography references and layout widths. Validate settings server-side, version them, and emit generated CSS variables/classes through a reviewed serializer. Reject arbitrary CSS, JavaScript and unvalidated URL values in editor controls. Resolve theme defaults first, then authorized site settings, then explicitly allowed page-level overrides. An override can change only tokens the theme and site policy permit at that scope. A style generation participates in render/cache identity. Full editable templates and unrestricted custom CSS are separate product features.

Installing or activating a theme requires a dedicated operator capability. Editing permitted site styles and page styles uses separate capabilities with their respective scopes. An editor allowed to choose an accent color cannot install templates, change the active theme or upload executable assets.

A designer can take a theme from local edits to activation in five steps.

1. Copy the starter package, edit templates/CSS and declare its API compatibility. Local watch mode reports parse errors and the resolved entry without activating broken output.
2. Install a candidate immutable release and validate all declared entries, partials, translation references and asset paths. Include fixtures for a `resource` in `uk`, an empty archive, pagination and missing optional fields.
3. Preview an authorized `(content_id, revision)` using the candidate theme and style generation. Review responsive output and accessibility with real content.
4. Activate the validated snapshot atomically. The operator can inspect the release, parent, dependencies and settings before activation.
5. Roll back the activation pointer to a retained compatible snapshot if needed. Retain the failed release for diagnosis under its original version.

Preview uses the same public renderer with a scoped, expiring authorization grant. Bind the grant to the permitted revision, locale, theme generation and audience. Responses are private and non-cacheable, and draft assets remain protected. Render unactivated themes on a separate preview origin without admin cookies and constrain framing and communication to the intended editor. Theme installation still requires operator trust.

### Caching, failure and provenance

Theme generation and style generation are part of every rendered-HTML cache key. Activating or rolling back a theme changes the key of every page at once, and the previous entries stop matching. Compiled template sets are cached per theme generation and entry layout. A helper, query block or module contribution declares the dependency scope it reads. Include any other real output dimension in the key, or exclude that response from caching. Preview, personalized, private and debug responses bypass the anonymous cache.

Activation leaves the HTML cache cold. Miss collapsing and the render cap bound that load. Because the key includes the theme generation, an operator can also render the most requested routes with the candidate generation before switching. The full key, the gate that precedes every hit and the HTTP policy are specified in [Caching](platform-services.md#caching).

Activation validation failure leaves the current generation active. Render into a bounded buffer before sending success headers so execution failures can return a complete error response. Never fall back from a private or missing revision to another visible revision as an error-recovery shortcut. A known-good theme rollback is an operator action and must not silently change publication state.

An authorized debug panel records candidate order, each package searched, selected entry/base/partials, override sources, locale fallback, generation, content revision, renderer and helper timing, query ownership and cache decisions. Attach request/trace IDs and redact values. Debug output must never enter a public cache. The panel follows the same lookup decisions a designer makes when writing an override. [WordPress hierarchy](https://developer.wordpress.org/themes/classic-themes/basics/template-hierarchy/) · [Query Monitor panels](https://querymonitor.com/help/index/) · [Hugo lookup order](https://gohugo.io/templates/lookup-order/)

## Extension packages and ownership

The host recognizes two extension classes in v1.

- Declarative packages register schema definitions, field groups, layouts, translation catalogs and validated configuration. They cannot execute arbitrary server code. Embedded executable browser assets change their trust classification.
- Trusted Go modules register through an explicit function in a custom build. They share the application's process and privileges. Capability declarations make service use reviewable, but cannot sandbox malicious native code.

The host owns content identity, publication transactions, physical identifier allocation, routing, permissions, HTML head composition and credential references. Modules own their registered names, migration history and declared data. They must use host services for content, media, downloads and mail rather than bypassing their invariants. Module-owned tables use a host-allocated prefix and retain a registered owner. A module migration has to run on every certified engine and reach its tables through that prefix, so one raw SQL file is not enough. Each module's history lives in its own migrations table. Settle the format with the first module: one script per engine family, or a schema description the host turns into DDL. Core's SEO, forms and mail features should use the same public registration surfaces to reveal gaps before promising external stability.

### Versions, registration and dependencies

Keep package version, host extension API version, schema version and event payload version distinct. A manifest declares supported host API range, exact package identity, dependency ranges, required capabilities, owned schema and migration sequence. Resolve dependencies to exact releases in an activation plan. Topologically order dependency startup. Use explicit numeric order and stable namespaced ID as a tie-breaker within a dependency tier. Reject cycles, missing dependencies, incompatible ranges, duplicate IDs, route conflicts and incompatible field/block contracts before enabling anything.

Names such as `library.reading-time` belong to the registered `library` namespace. Reserve `core` and enforce each package owner's namespace. Labels can change without changing durable identity. Ownership transfer and published-name changes require an explicit migration, not a new display label. Admin bundles, permissions, routes, translation keys, jobs and event consumers all have namespaced identities.

The manifest is the only declaration. A compiled module embeds it and binds Go handlers to the IDs it declares. The host rejects a declared consumer, renderer or validator that has no handler, and a handler that has no declaration. This example illustrates the registration interface.

```go
//go:embed module.json schema locales migrations admin
var files embed.FS

func Register(r Registry) error {
    // The host starts workers after it accepts the registry and applies migrations.
    return r.Module(files, Handlers{
        Consumers: map[string]Consumer{"library.resource-tools.project": projectPublished},
        Renderers: map[string]BlockRenderer{"library.resource-summary": renderSummary},
    })
}
```

Registration collects declarations and validates the graph. It must not create side effects merely because a package was imported. Host-issued scoped services carry actor/site context for user actions and an explicit system identity for jobs. A module's declared permission does not grant an editor that permission.

### Hooks and durable events

Synchronous validation and transformation hooks run in a deterministic order with cancellation, input/output limits and a documented error contract. Validation may return field errors. Infrastructure failures abort the action. Transformations must be deterministic and repeatable across transaction retries. Do not perform mail, webhooks or other irreversible effects in a pre-commit hook. The host owns transaction boundaries and validates transformed output again.

`content.published` is an after-commit event. Store its outbox record in the same transaction as the publication pointer, canonical route and public listing. Consumers can only observe it after commit. The following example identifies the precise public transition.

```json
{
  "event_id": "0199ab31-42c0-7000-8000-000000000001",
  "name": "content.published",
  "version": 1,
  "site_id": "0199ab31-42c0-7000-8000-000000000002",
  "content_id": "0199ab31-42c0-7000-8000-000000000003",
  "revision": 7,
  "publication_generation": 12,
  "type": "resource",
  "locale": "uk",
  "visibility": "public",
  "occurred_at": "2026-03-14T09:30:00.000000Z"
}
```

Identifiers in the payload are illustrative application-generated UUIDs. `publication_generation` is the monotonic per-item counter stored on `content_items`. Increment it in every committed public-state transition, including publish, republish, rollback publication and unpublish. A revision identifies content bytes, while this counter orders public-state changes even when an older revision becomes public again. An unpublish event carries the new generation and an explicit unpublished state rather than inventing a new article revision. A visibility change arrives as `content.published` with the same revision, a higher generation and the new `visibility`.

Delivery is at least once. A consumer deduplicates by site, its stable namespaced consumer ID and event ID, and loads the named `(content_id, revision)` rather than whichever revision is newest. Keep consumer identity stable across compatible package upgrades so retries retain their completion history. Version an incompatible consumer contract explicitly and define its replay plan. Jobs carry the original event and correlation ID. Lease expiration, retry with backoff, bounded attempts, a visible failed queue and authorized replay are host responsibilities.

Consumers have no global delivery-order guarantee. A projection consumer updates its per-content public pointer only when the event's publication generation exceeds its recorded generation, using an atomic compare-and-update. Record unpublish generations as tombstones so a delayed publish cannot restore removed public output. Equal generations are duplicate/no-op transitions. Independent consumers do not imply execution order. A workflow that needs ordered dependent steps must declare that workflow explicitly. Preserve sufficient event and revision data for the supported replay window.

For an external effect, storing local completion cannot make a remote request exactly once. Use provider idempotency keys where supported. Otherwise record ambiguous delivery and apply the service's reconciliation policy. A failed subscriber cannot roll back a committed publication. See the [transactional outbox pattern](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html).

### Field and block contracts

A field registration defines a durable ID, value schema/version, serialization, validation, defaults, localization policy, access rules, admin widget, public formatter, import/export mapping and migrations. Conditional editor visibility is separate from read/write authorization. Repeater rows and blocks retain stable IDs when reordered. Queryable fields declare their supported filter and sort semantics. The host decides portable physical indexes.

A block stores namespaced type, schema version, stable instance ID, validated attributes and ordered children. Declare allowed nesting, limits, editor component, public renderer and migrations. Rich text is structured content inside a block. A renderer receives prepared authorized data and cannot run arbitrary queries from templates. Unknown or disabled blocks preserve their original payload and appear as editable diagnostic placeholders in admin. Public rendering uses a declared safe fallback or omits the unavailable block with an internal diagnostic. Preserve the original payload for authorized export. Required layout failures may instead fail activation or publishing under explicit schema policy.

When loading old revisions, retain a compatible renderer/schema decoder or migrate a copy through a tested conversion. Never silently rewrite historical snapshots on read. Unsupported imports remain identifiable and exportable. The [WordPress static/dynamic block distinction](https://developer.wordpress.org/block-editor/getting-started/fundamentals/static-dynamic-rendering/) explains why importing saved markup alone cannot reproduce every executable block.

### Admin UI trust

Prefer schema-defined widgets, settings panels and actions served by the host. A trusted module can ship a versioned JavaScript bundle with declared entrypoints and host API compatibility. JavaScript on the admin origin has the current user's browser privileges, including an administrator's. Trust is required for every same-origin bundle. Reserve same-origin bundles for operator-trusted packages, or place less-trusted panels on a separate origin with a narrow, validated message protocol and scoped server API. Server authorization applies regardless of whether the action comes from a panel, REST, CLI or a worker. CSP helps constrain browser behavior but does not provide module isolation inside a shared origin.

### Lifecycle and recovery

| Stage | Required behavior |
|---|---|
| Install | Verify integrity and provenance, unpack safely, and retain the immutable release. Activation enables handlers separately. A valid signature identifies the signer. |
| Validate | Resolve the complete dependency plan, capabilities, routes and schema compatibility and present actionable conflicts. |
| Migrate | Run ordered, journaled migrations under a host lock. Design resumable steps for database engines whose DDL implicitly commits. Record partial progress and keep dependent features unavailable. |
| Enable | Atomically publish a compatible registry after migrations pass and start workers against that registry. Drain older handlers where necessary. |
| Disable | Stop new handlers/jobs and drain active work and retain data and block payloads. Refuse or explicitly plan disabling enabled dependents. |
| Upgrade/rollback | Keep the last working release. Prefer expand/backfill/switch migrations. A code rollback requires a compatible resulting schema. Otherwise require forward repair or a coordinated backup restore. |
| Uninstall/purge | Offer export before removing registration. Retain data by default. Destructive data removal is a separate explicit operator decision with dependency checks. |

Handle panics at host boundaries for diagnostics and controlled failure. Native modules share the host process and can terminate it or exhaust its resources. Cancel and bound ordinary extension calls, expose health and migration state, and attribute failures to module/version. A failed startup or activation must retain the prior compatible registry rather than expose half the new one.

## Example resource tools module

`library.resource-tools` adds reading time and a resource summary block for the bilingual resource library. This example exercises the public extension contract without owning publication or download authorization.

```text
library.resource-tools/
  module.json
  schema/reading-time.json
  schema/resource-summary.json
  locales/en.json
  locales/uk.json
  admin/resource-summary.js
  migrations/001-create-projection/
  register.go
  published.go
```

This is a trusted Go module built into the application. The admin bundle also requires operator trust. A declarative-only edition could supply the schemas and host widgets, but could not include the Go consumer.

```json
{
  "id": "library.resource-tools",
  "version": "1.0.0",
  "extension_api": "^1.0.0",
  "kind": "trusted-go",
  "dependencies": { "core.content": "^1.0.0" },
  "capabilities": ["content.read-published", "module.storage"],
  "fields": ["library.reading-time"],
  "blocks": ["library.resource-summary"],
  "consumers": [{ "id": "library.resource-tools.project", "events": ["content.published", "content.unpublished"], "version": 1 }],
  "migrations": ["001-create-projection"]
}
```

The reading-time field is a bounded positive integer with a localized label and per-locale value. The resource-summary block stores a resource content ID plus display choices. Its renderer loads only public, authorized presentation data. The host supplies a link to any protected download, whose grant still passes through the download service. Field and block versions remain independent of module version.

On `content.published`, consumer `library.resource-tools.project` ignores non-`resource` types, treats a visibility other than public as a withdrawal, reads the exact revision and derives a text summary and reading-time estimate using a versioned algorithm. It writes a module-owned projection keyed by site, content ID, revision and algorithm version. In the same local transaction it records completion and conditionally advances its public pointer using `publication_generation`. The projection caches derived information and never mutates the immutable article revision. For locale `uk`, it uses the Ukrainian text of that revision. An explicit editor override stored in the revision wins over the estimate.

The presentation loader joins the projection for the requested revision. If it is pending or failed, omit the estimate or compute a bounded deterministic fallback. Never show another revision's number. The module registers a dependency scope for its projection and advances it when a projection completes, so the pages that show the estimate stop matching their cached output. A duplicate event reuses the completion record. Failed projection work is retryable and visible in diagnostics. Publication remains committed.

The same consumer subscribes to unpublish transitions and records their generation without exposing a projection. If publication generation 12 selects revision 7 and unpublish generation 13 arrives first, delayed generation 12 cannot restore the public pointer. If generation 14 republishes revision 7, the worker may reuse its existing revision-7 projection. Restoring a historical snapshot into a new draft gives it a new revision number and requires a new projection when published. Every public read still checks current effective publication and read authorization, including before a cache hit, while asynchronous projections catch up.

If the referenced resource is unpublished or inaccessible, the summary renderer omits its protected details. Disabling the module preserves stored fields and block attributes, disables the consumer, and applies the declared unavailable-block fallback. Re-enabling can replay or rebuild projections for current published revisions. Upgrading the estimate algorithm creates new projection versions and switches after backfill. Purging projections is recoverable from content. Purging editor field values is a separate destructive operation.

## Executable modules after v1

Do not make downloadable native Go plugins the extension model. Go's [`plugin` documentation](https://pkg.go.dev/plugin) describes platform/build constraints and the inability to close loaded plugins. The custom-build approach is simpler and explicit about trust.

Evaluate WASM only after one real extension, such as a field validator, establishes the required host calls. A [wazero](https://wazero.io/docs/) prototype should use an explicit ABI, scoped storage, no ambient filesystem/network access, input/output and memory limits, cancellation/deadlines, fuel or equivalent execution budgeting where available, and quotas on every host call. Runtime limits alone do not authorize a host operation. Check actor, site and capability at every host call. See [wazero runtime controls](https://pkg.go.dev/github.com/tetratelabs/wazero#RuntimeConfig). Version ABI and persistent state separately and define termination/retry behavior before installation is advertised as safe.

An operator-managed RPC process or signed webhook can suit integrations that need an independent crash boundary or vendor SDK. It adds authentication, process permissions, deadlines, compatibility and delivery semantics to the operator's deployment. [HashiCorp go-plugin](https://github.com/hashicorp/go-plugin) is a relevant subprocess/RPC reference. None of these later choices changes the v1 requirement that extensions respect publication, revision, authorization and ownership contracts.
