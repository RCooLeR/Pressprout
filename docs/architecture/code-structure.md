# Code Structure & Request Lifecycle

Pressprout is structured as a **single-module Go modular monolith** (`github.com/RCooLeR/Pressprout`) paired with an **embedded React + TypeScript Publishing Desk** (`admin/`). One compiled binary serves public HTML, versioned REST APIs, private previews, Remote MCP, an operations/metrics endpoint, and a durable background worker pool.

---

## 1. High-Level Runtime Architecture

```mermaid
flowchart TB
    subgraph Clients
        Visitor[Public Visitor / Crawler]
        Staff[Logged-in Staff Browser]
        AIAgent[External AI Agent / IDE]
        OpsCLI[Operator CLI / Prometheus]
    end

    subgraph PublicListener["Public Listener (:8080)"]
        Gate[Aegrail Gate & IP Access]
        PublicHTTP[Public Router + HTML Cache + Admin/Debug Bar]
        PublicAPI[Public Content API & /llms.txt]
        AdminUI[Embedded Desk SPA /admin/*]
        AdminAPI[Admin REST API /api/v1/*]
        Preview[Script-Free Preview /preview/*]
        RemoteMCP[Remote MCP /mcp + OAuth 2.1 + DCR]
    end

    subgraph OpsListener["Ops Listener (127.0.0.1:8081)"]
        Health[/healthz & /readyz]
        Metrics[/metrics Prometheus]
    end

    subgraph Core["Go Application Services & Domain"]
        Services[Editorial, Publishing, Access, SEO, Media, Forms, Diagnostics]
        Renderer[Theme Renderer html/template + Visual Tokens]
        ExtReg[Compiled Module Registry pkg/extension 1.4.0]
    end

    subgraph Workers["Background Processing"]
        JobPool[Durable SQL Job Queue + Goroutine Worker Pool]
        Scheduler[Recurring Schedules & Publication Windows]
        Outbox[Outbox, Webhooks, Mail, Image Gen, Semantic Index]
    end

    subgraph Persistence
        SQL[(PostgreSQL / MySQL / MariaDB<br/>Schema 385)]
        Files[(Private Files & Themes Dir)]
        LocalAI[Optional Local Ollama / SD.cpp]
    end

    Visitor --> Gate --> PublicHTTP
    Visitor --> PublicAPI
    Staff --> AdminUI
    Staff --> AdminAPI
    Staff --> Preview
    AIAgent --> RemoteMCP
    OpsCLI --> Health
    OpsCLI --> Metrics

    PublicHTTP --> Services
    PublicHTTP --> Renderer
    AdminAPI --> Services
    RemoteMCP --> Services
    RemoteMCP --> ExtReg
    Services --> SQL
    Services --> Files
    Services --> LocalAI
    Services --> ExtReg

    JobPool --> SQL
    JobPool --> ExtReg
    Scheduler --> SQL
    Outbox --> SQL
    Outbox --> LocalAI
```

### Dependency Direction Rule

Dependencies strictly point **inward**:
1. **Transport layer** (`internal/httpserver`, `internal/httpapi`, `internal/remotemcp`, `internal/app`) decodes HTTP/CLI/MCP requests, resolves sessions/grants, and calls application services.
2. **Application service layer** (`internal/*service`) enforces capability/locale/workflow authorization, coordinates transactions, and emits audit entries, outbox intents, and background jobs.
3. **Domain & engine packages** (`internal/content`, `internal/access`, `internal/rendering`, `internal/themes`, `internal/jobs`, `internal/diagnostics`, `internal/seo`, `internal/forms`, `internal/analytics`, `internal/quality`) implement pure contracts and bounded processing.
4. **Storage & integration adapters** (`internal/storage`, `internal/mail`, `internal/editorialai`, `internal/imagegen`, `internal/semantic`, `internal/geoip`) own all SQL dialect code, private file I/O, and outbound HTTP calls.

---

## 2. Go Package Map

### Public Entrypoints & SDK

| Package | Role |
| --- | --- |
| `cmd/pressprout` | Stock CLI binary entrypoint. Invokes `pkg/host` with default embedded Desk bundle and no extra compiled modules. |
| `pkg/host` | Public entry point for **custom-host builds**. Call `host.Run(ctx, args, out, myModule.Register)` to compile your own Go modules into a Pressprout binary. |
| `pkg/extension` | Public Go SDK (**Extension API `1.4.0`**): `Manifest`, `Builder`, `Registry`, `JobSpec` (with `MCPExpose`), `ScheduleSpec`, `BlockSpec`, `ActionSpec`, `ConsumerSpec`, `PublicAggregateBinding`, `ManagementSpec`, `AdminModuleBinding`, and `ModuleMigration`. |
| `admin` (`bundle.go`, `assets.go`) | Embeds `admin/dist/` via `go:embed` and validates compiled module Admin Extension bundles against the registry. |

### `internal/` Packages by Layer

| Layer | Packages | Responsibilities |
| --- | --- | --- |
| **CLI & Composition** | `internal/app`, `internal/apiversion`, `internal/builtinmodules` | `urfave/cli/v3` command tree (`serve`, `worker`, `site`, `backup`, `restore`, `migrate`, `import`, `theme`, `module`, `mcp`, etc.), flag/env wiring, `--auto-migrate`, and the leaf registry of 20 built-in modules. |
| **HTTP & Transport** | `internal/httpserver`, `internal/httpapi`, `internal/operationcatalog`, `internal/machineops`, `internal/origin`, `internal/preview`, `internal/ipaccess`, `internal/networkroutes` | `net/http.ServeMux` routing, host/origin validation, Admin Bar (`admin_bar_assets/`), Debug Bar injection, live theme-watch SSE, script-free previews, REST OpenAPI/operation catalog, IP allow/deny rules, and multisite routing. |
| **AI & MCP** | `internal/remotemcp`, `internal/editorialmcp`, `internal/editorialai`, `internal/aiorigin`, `internal/imagegen`, `internal/semantic` | Zero-config Remote MCP (`/mcp`, OAuth 2.1 + PKCE, 180+ tools, 8 resources, 5 prompts, profiles, Approval Inbox, opt-in loopback DCR, compiled module MCP bridge), stdio article MCP bridge, Ollama writing/SEO assistant, `stable-diffusion.cpp` image worker, and hybrid vector search. |
| **Application Services** | `internal/contentservice`, `internal/editorialservice`, `internal/mediaservice`, `internal/navigationservice`, `internal/layoutservice`, `internal/schemaservice`, `internal/readingservice`, `internal/redirectservice`, `internal/reviewservice`, `internal/roleservice`, `internal/scheduleservice`, `internal/seoreadservice`, `internal/seowriteservice`, `internal/translationservice`, `internal/discussionservice`, `internal/formservice`, `internal/analyticsservice`, `internal/consentservice`, `internal/measurementservice`, `internal/generalsettingsservice`, `internal/searchsettingsservice`, `internal/diagnosticsservice` | Capability-checked business workflows shared identically across the Desk REST API, Remote MCP, CLI commands, and background workers. |
| **Content, Rendering & Themes** | `internal/content`, `internal/blockrender`, `internal/rendering`, `internal/themes`, `internal/themes/visual`, `internal/i18n`, `internal/seo`, `internal/forms`, `internal/presence`, `internal/quality` | Versioned block documents (`pressprout.blocks`), Tiptap HTML validation & rendering, Go `html/template` compiler, byte-bounded `singleflight` HTML cache, responsive image renditions, Visual Theme Designer token compiler, 30-locale catalogs, live editing presence/locks, and content quality analyzers. |
| **Security & Identity** | `internal/access`, `internal/password`, `internal/federation`, `internal/federationidentity`, `internal/geoip` | Principal/session evaluation, PBKDF2-SHA256 password hashing, TOTP 2FA, OpenID Connect SSO linking, and offline MaxMind/DB-IP MMDB geolocation (for Aegrail Gate & regional consent). |
| **Background Work, Mail & Ops** | `internal/jobs`, `internal/diagnostics`, `internal/mail`, `internal/downloads`, `internal/analytics`, `internal/backup`, `internal/backupjob`, `internal/modules`, `internal/modules/resourcetools` | Durable SQL job queue + goroutine worker pool + recurring schedules + heartbeats, Telescope request trace recorder + `slog` warning/error ring buffer + Prometheus metrics, outbound mail routing & Postmark events, public and protected downloads + S3 mirror, first-party analytics, consistent backups, and compiled module runtime. |
| **Import, Export & Docs** | `internal/importer`, `internal/importjob`, `internal/exporter`, `internal/docbundle`, `internal/docpackages`, `internal/documentation` | WordPress WXR/ACF/uploads/terms/menus/feeds importers, native content package promotion, and offline documentation bundle packaging/verification. |
| **Persistence** | `internal/storage` | Single repository implementation supporting **PostgreSQL**, **MySQL**, and **MariaDB** via `database/sql` (`pgx/v5/stdlib` + `go-sql-driver/mysql`) and `golang-migrate` embedded SQL migrations. |

---

## 3. Public Request Lifecycle

```mermaid
sequenceDiagram
    participant B as Visitor / Staff Browser
    participant G as Aegrail Gate & IP Access
    participant H as Public Router (httpserver)
    participant A as Access & Session Check
    participant C as HTML Cache (singleflight)
    participant S as SQL Storage
    participant R as Theme Renderer (html/template)
    participant D as Diagnostics & Debug Bar

    B->>G: GET /articles/launch-notes
    G->>H: Allowed (rate/WAF/GeoIP pass)
    H->>A: Check session cookie (anonymous or staff)
    alt Maintenance Mode ON & not staff
        H-->>B: 503 Maintenance HTML (with Retry-After)
    else Normal request
        H->>S: Resolve host, route, visibility & dependency generation
        alt Anonymous & Cache Hit (generation matches)
            C-->>H: Cached HTML bytes
        else Cache Miss or Authenticated Staff
            H->>S: Batched load of published revision, fields, nav, sections
            H->>R: Execute active theme template with presentation model
            R-->>H: Rendered HTML
            opt Anonymous & cacheable
                H->>C: Store under (route, generation, epoch)
            end
        end
        opt Staff with admin_bar / debug_bar enabled
            H->>D: Inject Admin Bar + In-Page Debug Bar (timings, SQL, logs)
        end
        opt Sampled trace or debug_bar active
            H->>D: Record request trace in Telescope ring buffer
        end
        H-->>B: HTTP 200 HTML
    end
```

Key properties of this lifecycle:
- **Zero stale permission leaks**: Access and visibility are evaluated before any cached HTML is served.
- **No cache invalidation broadcasts needed**: Every cache key embeds the database's `dependency_generations` counter + `cache-epoch` + restore epoch, so any publish, menu change, or theme activation retires dependent entries atomically on commit.
- **Admin Bar & Debug Bar isolation**: Injected only for authenticated staff whose role holds `admin_bar` / `debug_bar` (and for Debug Bar, whose personal toggle is enabled), never entering the anonymous HTML cache.

---

## 4. Publishing Desk (`admin/`) Code Structure

The Desk is a React + TypeScript single-page application built with esbuild and Sass, embedded directly into the Go binary (`admin/dist/`). Site operators do **not** need Node.js in production.

```text
admin/
├── src/
│   ├── desk/
│   │   ├── registry.ts              # defineDeskFeature() contract for screens & menu items
│   │   ├── features.ts              # Master list of registered Desk feature modules
│   │   ├── menu-sections.ts         # Top-level sidebar sections (Overview, Content, Pages, Media, Appearance, Tools, Security, Analytics, Users, Settings)
│   │   ├── menu-flyouts.ts          # Hover/keyboard flyouts and active-section routing
│   │   ├── router.ts                # History router for bookmarkable /admin/* URLs
│   │   ├── command-palette.tsx      # Ctrl/Cmd+K quick navigation palette
│   │   └── modules.ts               # Built-in module gating (hides screens whose module is off)
│   ├── features/                    # 17 registered features plus supporting components
│   │   ├── overview/                # Dashboard, Site Health, Quick Actions
│   │   ├── content/                 # Articles list, Trash, Calendar, Campaigns, Reviews, Quality, Promotions
│   │   ├── editor/                  # Visual/Code Tiptap block editor, revisions, live collaboration, AI assistant
│   │   ├── article-history/         # Side-by-side revision diff & restore
│   │   ├── pages/                   # Hierarchical Page Tree & Site Sections
│   │   ├── types/                   # Content Types, Custom Fields builder, Site Options
│   │   ├── taxonomies/              # Categories, Tags, Custom Taxonomies & Terms
│   │   ├── menus/                   # Navigation menus & locations
│   │   ├── media/                   # Media library, renditions, rights, where-used, AI image gen
│   │   ├── downloads/               # Protected download packages, grants, quotas & terms
│   │   ├── themes/                  # Theme management, Visual Theme Designer, live preview
│   │   ├── seo/                     # Site SEO, Redirects, 404 Monitor, Crawler Readiness
│   │   ├── analytics/               # Built-in Stats, Regional Consent & Vendor Tags, Measurement
│   │   ├── mail/                    # Mail providers, routes, templates & delivery health
│   │   ├── remote-mcp/              # Agent connections, OAuth consent, Approval Inbox
│   │   ├── integration-keys/        # Personal integration keys
│   │   ├── remote-mcp/              # Agent connections and approvals
│   │   ├── security/                # Aegrail Gate, IP Rules, GeoIP, Security Events
│   │   ├── users/                   # Users, Roles & 16-Capability Matrix, Profile Fields, 2FA/SSO
│   │   ├── settings/                # General, Reading, Writing, Permalinks, Modules, Operations, Diagnostics, Queue, Webhooks, Forms, Audit Log, Backups, Network
│   │   └── editorial/               # Shared reusable sections & block patterns
│   └── locales/                     # 29 JSON locale files (ar, bg, cs, da, de, el, es, fa, fi, fr, he, hr, hu, id, it, ja, ko, nb, nl, pl, pt, ro, sk, sv, th, tr, uk, vi, zh)
└── styles/
    ├── desk.scss                    # Entry stylesheet configuring Bootstrap & @rcooler/tokens
    ├── _palette.scss                # Light & dark theme palettes
    ├── _admin-patterns.scss         # Styling for @rcooler/react-admin primitives
    └── features/_*.scss             # Scoped styles per Desk feature
```

### Code-Splitting & Internationalization
- The entry loads the workspace separately. Check the generated chunks in `admin/dist/` when changing startup imports.
- English strings live directly in code via `defineMessages()`; the Desk loads only the single active language JSON catalog from `admin/src/locales/<tag>.json` (supporting RTL layouts for Arabic, Hebrew, and Persian).

---

## 5. System-Wide Invariants & Trust Boundaries

1. **Immutable revisions & atomic publication**: Saving a draft appends an immutable `(content_id, revision)` snapshot. Publishing updates `published_items`, `routes`, `published_field_values`, `dependency_generations`, `audit_entries`, and `outbox` in **one SQL transaction**.
2. **Uniform authorization across all surfaces**: Desk REST, Remote MCP, Personal Integration Keys, CLI, Form actions, and Workers invoke the same application services and capability/locale/workflow checks.
3. **Secrets stay out of state**: Credentials live in `*_FILE` paths or `--mail-secrets-dir` (and outbound webhook signing secrets are sealed with AES-256-GCM when a sealing key is configured via `SetWebhookSecretKey`). Logs, traces, delivery errors, and exports never contain raw secret bytes or target URL credentials.
4. **Trust separation**:
   - **Visitors** only ever reach authorized published views and bounded form/comment endpoints.
   - **Themes** are operator-installed `html/template` packages with no SQL or network access; Visual Theme Designer edits are validated typed tokens saved as generated child themes.
   - **AI agents over Remote MCP** act strictly as the intersection of the consenting user's live role, granted OAuth scopes, locale limit, and tool profile — with high-impact actions gated behind the Desk **Approval Inbox** unless explicitly delegated.
   - **Compiled Go modules** run in-process with declared capabilities (`pkg/extension`), audited explicitly by the operator who builds the custom executable.
