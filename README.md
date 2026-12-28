# Pressprout

**A modern, self-hosted publishing, AI, and security platform in a single Go binary.**

Pressprout takes familiar editorial ergonomics and reimagines what a publishing platform should ship out of the box: one static executable with an embedded 30-language React Publishing Desk, three-engine SQL support (**PostgreSQL**, **MySQL**, **MariaDB**), **Zero-Config Remote MCP** (180+ tools + human Approval Inbox), local **Ollama AI & image generation**, built-in **Aegrail Gate** firewall, cookie-free **first-party analytics & regional consent**, a **durable SQL job queue & worker pool**, an **Admin Bar**, an **in-page Debug Bar**, and **Telescope request diagnostics** — with zero runtime dependencies and zero third-party plugin sprawl.

![Pressprout public site with Admin Bar and In-Page Debug Bar](docs/assets/screenshots/public-debug-bar.png)

[Quickstart](docs/guides/quickstart.md) · [Full Documentation](docs/README.md) · [Architecture & DB Schemas](docs/architecture/database-schemas.md) · [AI & Remote MCP](docs/guides/ai-and-mcp.md) · [FAQ](docs/reference/faq.md)

---

## Why Pressprout?

| Pillar | Built In Out of the Box |
| --- | --- |
| **Single-Binary Go + 3 SQL Engines** | Static `CGO_ENABLED=0` binary embeds the Desk SPA & SQL migrations (see `pressprout version` for the target schema). Runs identically on **PostgreSQL 17+**, **MySQL 8.4+**, and **MariaDB 11.4+** — no Node.js, PHP, Python, or Redis required in production. |
| **AI-Native & Zero-Config Remote MCP** | Standards-compliant `/mcp` endpoint with OAuth 2.1 + S256 PKCE, **180+ tools**, **8 MCP Resources**, **5 guided Prompts**, `X-Pressprout-MCP-Profile` filtering, opt-in loopback DCR, **9-operation Human Approval Inbox**, Compiled Module MCP Bridge, plus local **Ollama** writing/SEO, **`stable-diffusion.cpp`** illustrations, and **hybrid vector search**. |
| **Security & Privacy First** | Built-in **Aegrail Gate** application firewall, offline MaxMind/DB-IP **GeoIP**, CIDR IP rules, **TOTP 2FA**, **OIDC SSO**, **16 role capabilities**, custom roles, scoped grants, PBKDF2-SHA256 (600,000 iterations), strict `*_FILE` secret discipline, cookie-free **first-party analytics**, and **regional consent + vendor tags** (GA4, GTM, Ads, Clarity). |
| **Built-in Developer & Ops Stack** | Staff **Admin Bar**, per-user **In-Page Debug Bar** (SQL queries, N+1 alerts, cache, warnings), **Telescope Request Diagnostics**, **Error & Warning Log**, **Durable SQL Job Queue & Goroutine Workers** (`Tools › Queue`), **Outbound Signed Webhooks**, **Visual Form Builder**, **Audit Log + CSV export**, **Maintenance Mode**, **Consistent Backups**, and Prometheus `/metrics`. |
| **Multilingual & Composable Layouts** | Native linked translation groups (`/` + `/<tag>/`), immutable revisions & side-by-side diffs, live multi-editor collaboration (presence, locks, merge), hierarchical **Page Tree & Site Sections**, reusable sections & block patterns, **Visual Theme Designer**, runtime Go `html/template` themes with `--watch-theme` live reload, and compiled Go modules (`pkg/extension` `1.4.0`). |
| **Smooth WordPress & ACF On-Ramp** | Import WordPress WXR exports, compile **ACF** field groups & locations into native types, preserve media, menus, redirects, comments, and original WordPress RSS/Atom feed GUIDs. |

---

## Quickstart (5 Minutes)

### 1. Build the binary & prepare credentials

Requires **Go 1.27.5+** (and one empty PostgreSQL 17+, MySQL 8.4+, or MariaDB 11.4+ database).

```sh
CGO_ENABLED=0 go build -trimpath -o ./pressprout ./cmd/pressprout
./pressprout version --sha256

mkdir -p /private/pressprout && chmod 0700 /private/pressprout
printf 'postgres://pressprout:secret@127.0.0.1:5432/pressprout?sslmode=disable' > /private/pressprout/db.dsn
printf 'your-15-plus-char-owner-password' > /private/pressprout/owner.password
chmod 0600 /private/pressprout/db.dsn /private/pressprout/owner.password

export PRESSPROUT_DB_ENGINE=postgres
export PRESSPROUT_DB_DSN_FILE=/private/pressprout/db.dsn
```

### 2. Initialize & serve

```sh
./pressprout site init --username owner --password-file /private/pressprout/owner.password

./pressprout serve \
  --admin-origin public \
  --preview-origin public \
  --private-files-dir /private/pressprout/files \
  --themes-dir /private/pressprout/themes \
  --env local
```

Open **`http://localhost:8080/admin/`**, sign in as `owner`, and publish your first article. Run `./pressprout worker` in a second terminal (no extra flags needed) for background jobs, schedules, webhooks, and mail.

![Pressprout Publishing Desk Overview](docs/assets/screenshots/desk-overview.png)

> Want a single-container Docker setup or the bilingual demo? See the [Quickstart Guide](docs/guides/quickstart.md).

---

## Inside the Publishing Desk

For product updates, offers or service notices, enable **Announcements** under **Settings › Modules**. Open **Settings › Announcements** to preview a message, choose its audience and schedule a top bar, corner card or dialog. [Publish an announcement](docs/guides/platform-features.md#announcements) and optionally [measure views, clicks and dismissals with consent](docs/guides/platform-features.md#announcement-analytics).

| Desk Dashboard & Queue | Remote MCP & Diagnostics |
| --- | --- |
| ![Durable SQL Job Queue and Workers](docs/assets/screenshots/desk-queue-workers.png) | ![Zero-Config Remote MCP Settings](docs/assets/screenshots/desk-agents-mcp.png) |

---

## Documentation Map

### Architecture & Internals
- [**Filesystem Layout**](docs/architecture/filesystem-layout.md) — Repo layout + production directories (`--private-files-dir`, `--themes-dir`, `--backup-dir`, `--mail-secrets-dir`, Aegrail Gate, GeoIP, `*_FILE` secrets).
- [**Code Structure & Request Lifecycle**](docs/architecture/code-structure.md) — Complete Go package map (`cmd/`, `pkg/host`, `pkg/extension` `1.4.0`, 60+ `internal/*` packages), React Desk (`admin/src/features/*`), Mermaid diagrams, and trust boundaries.
- [**Database Schemas**](docs/architecture/database-schemas.md) — 3-engine compatibility contract, core schema and migration history, Mermaid ER diagrams, custom-field indexing, and all 190+ tables grouped by domain.

### Guides
- [**Quickstart**](docs/guides/quickstart.md) — Local install, bilingual demo, and single-container Docker deployment.
- [**Site Layouts & Blueprints**](docs/guides/site-layouts.md) — Multilingual URLs, homepage/blog routing, Page Tree & Site Sections, reusable sections, headless/hybrid patterns, and 4 real-world site blueprints.
- [**Editorial & Publishing**](docs/guides/editorial-and-publishing.md) — Visual/code block editor, multilingual editions, revisions, live collaboration, reviews, scheduling, content quality, media & downloads.
- [**Platform Features**](docs/guides/platform-features.md) — Admin Bar, Debug Bar, Telescope Diagnostics, Error/Warning Log, HTML Cache, Durable Job Queue, Webhooks, Visual Form Builder, Audit Log, SEO, Analytics & Consent, Aegrail Gate, and Maintenance Mode.
- [**Custom Themes**](docs/guides/custom-themes.md) — `theme scaffold`, `theme.json`, Go `html/template` helpers, `--watch-theme` live reload, Visual Theme Designer, and 5 framework examples (`examples/themes/`).
- [**Custom Go Modules**](docs/guides/custom-modules.md) — `module scaffold`, `pkg/extension` `1.4.0`, custom hosts (`pkg/host`), migrations, blocks, actions, durable `JobSpec` (with `MCPExpose: true`) and `ScheduleSpec`.
- [**AI & Remote MCP**](docs/guides/ai-and-mcp.md) — Zero-config `/mcp`, OAuth 2.1 + PKCE, 180+ tools, 8 Resources, 5 Prompts, Tool Profiles, Approval Inbox, Loopback DCR, Ollama AI, Image Generation, and Semantic Search.
- [**Deployment & Operations**](docs/guides/deployment-and-operations.md) — Caddy/nginx reverse proxies, systemd units, consistent backups & restore, rehearsed upgrades, mail providers, and Prometheus `/metrics`.
- [**Security & Access Control**](docs/guides/security-and-access.md) — Roles, 16 capabilities, scoped grants, TOTP 2FA, OIDC SSO, Aegrail Gate, IP rules, and secret management.
- [**WordPress & ACF Migration**](docs/guides/wordpress-migration.md) — WXR, ACF schema compilation, uploads, menus, redirects, comments, and RSS/Atom feed compatibility.
- [**Troubleshooting & Diagnostics**](docs/guides/troubleshooting.md) — Debug Bar, Telescope Inspector, Queue recovery, and common fixes.

### Reference
- [**CLI Reference**](docs/reference/cli-reference.md) · [**Configuration & Env Vars**](docs/reference/configuration.md) · [**API & MCP Reference**](docs/reference/api-and-mcp.md) · [**Built-in Modules & Capabilities**](docs/reference/modules-and-capabilities.md) · [**FAQ**](docs/reference/faq.md) · [**Glossary**](docs/reference/glossary.md)

---

## Running the tests

With the Go version in `go.mod`, run `go test ./...` from the repository root. Database contracts skip when their fixture is absent.

On Linux with Bash 4+, PostgreSQL client tools and an existing disposable PostgreSQL database, set `PGHOST`, `PGPORT`, `PGUSER` and `PGDATABASE` for that database. Use the same connection settings for pgx and psql. Run one contract or omit the name for the full list in [storage-fresh.txt](scripts/storage-fresh.txt).

```sh
PRESSPROUT_TEST_DISPOSABLE=1 bash scripts/test-postgres.sh TestNavigationConcurrentFirstSaveContract
```

To run a host contract, pass one of `TestRemoteMCPWorkflowContract`, `TestScheduleOperationsHTTPMCPContract` or `TestMailTemplatesHTTPContract` in place of the storage test name.

The runner creates and drops a fresh schema for each test. The database user needs permission to create schemas. Set `GOFLAGS=-race` to check concurrent access. The [matrix runner](scripts/test-storage.ps1) also exercises upgrades, backup and restore, MySQL and MariaDB. Name a new database contract in one of its lists: [storage-fresh.txt](scripts/storage-fresh.txt) for `internal/storage`, [contracts-fresh.txt](scripts/contracts-fresh.txt) for other packages, the runner itself when it needs a restore or another fixture, or [contracts-elsewhere.txt](scripts/contracts-elsewhere.txt) with the reason when the runner cannot start it. `go test ./...` and the runner stop at a contract that is in no list.

## Building the Desk Frontend (Development)

The prebuilt Desk assets (`admin/dist/`) are already checked in and embedded in the Go binary. When developing Desk features under `admin/src/features/<feature>/`, use **Node.js 26**:

```sh
npm ci --prefix admin
npm test --prefix admin
npm run build --prefix admin
```

Then rebuild the Go binary to serve the updated embedded Desk.

## License

Pressprout is licensed under the [MIT License](LICENSE).
