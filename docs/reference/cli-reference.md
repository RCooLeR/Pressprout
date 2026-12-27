# CLI Reference

Every operational, administrative, migration, scaffolding, and verification task runs through the single `pressprout` executable.

---

## Global Flags

| Flag | Environment Variable | Purpose |
| --- | --- | --- |
| `--engine` | `PRESSPROUT_DB_ENGINE` | Database engine family: `postgres`, `mysql`, or `mariadb`. |
| `--dsn-file` | `PRESSPROUT_DB_DSN_FILE` | Path to private file holding the database DSN. |
| `--mail-search-key-file` | `PRESSPROUT_MAIL_SEARCH_KEY_FILE` | Optional private key file for encrypted mail recipient search indexing. |
| `--postmark-event-key-file` | `PRESSPROUT_POSTMARK_EVENT_KEY_FILE` | Private key file for Postmark event webhook verification. |
| `--webhook-secret-key-file` | `PRESSPROUT_WEBHOOK_SECRET_KEY_FILE` | Override the shared webhook encryption key with an existing 64-hex key file. By default `serve` and `worker` create or reuse `webhook-secrets.key` in their shared `--private-files-dir` when configured. |

---

## Core Lifecycle & Operations

| Command | Description |
| --- | --- |
| `pressprout version [--sha256]` | Print JSON provenance: Go version, OS/arch, required core schema, Theme API (`1.0.0`), Extension API (`1.3.0`), VCS revision, custom-host module versions, and optional binary SHA-256. Works offline. |
| `pressprout site init --username <name> --password-file <file> [--modules <list>]` | Idempotently migrates the database, creates the installation site/host/default `Post` and `Page` types, enables default modules (`analytics,collaboration,aegrail-gate`), and creates the initial owner account. |
| `pressprout site show --receipt-only` | Report `{"installed":true}` or `{"installed":false}` without migration or a readiness check. A read error exits nonzero. An absent receipt alone does not establish that the database is empty. |
| `pressprout site show` | Print the installed site ID, publication host ID, and built-in content type UUIDs. |
| `pressprout serve [flags]` | Start the public HTTP server (`:8080`), embedded Desk (`/admin/`), previews (`/preview/`), Remote MCP (`/mcp`), and private ops/metrics listener (`127.0.0.1:8081`). |
| `pressprout worker [--once] [flags]` | Run the continuous worker, including semantic search indexing when configured. With `--once`, process due publications, outbox and mail, then dispatch due schedules and run one batch of ready jobs per queue. Each batch takes up to the queue's configured number of worker lanes. |
| `pressprout migrate [--type-file <schema.json>] [--statement-timeout <dur>]` | Apply pending core and compiled-module SQL migrations, and optionally provision a content type. |
| `pressprout check` | Verify DB connectivity, minimum engine version, schema readiness, and active module histories. |
| `pressprout healthcheck [--url http://127.0.0.1:8081/readyz]` | Probe the operations readiness endpoint (exits non-zero if unhealthy; ideal for Docker/Kubernetes probes). |
| `pressprout upgrade plan [--sha256]` | Read the core SQL and module migrations this executable would apply, without changing the installation. |
| `pressprout backup --output <dir> --private-files-dir <dir> --themes-dir <dir>` | Create a consistent backup bundle (DB dump, private blobs, installed themes, manifest). |
| `pressprout restore --input <dir> --assets-dir <dir>` | Restore a backup bundle into an empty database and fresh asset directory. |
| `pressprout restore finish --assets-dir <dir>` | Re-verify restored integrity and release serving & workers from restore maintenance mode. |
| `pressprout demo --locale <en\|uk>` | Seed the bilingual resource fixture and render one published page to stdout. |
| `pressprout verify` / `pressprout verify-urls` | Verify installation invariants and published URL reachability. |

---

## Content, Schemas, Media & Site Structure

| Command | Description |
| --- | --- |
| `pressprout content ...` | Manage drafts, revisions, native content packages (`content package preview/apply`), ACF prose promotion (`content acf-body`), and offline conversion of an HTML fragment into a native block document (`content convert-html --input <request.json>`, the [HTML fragment conversion](../publishing.md#html-fragment-conversion) request). |
| `pressprout schema ...` | Export, inspect, validate, and transfer content type schemas. |
| `pressprout options ...` | Manage structured site option pages and editions. Over HTTP, `PUT /api/v1/field-groups/options/{key}` defines a page and `PUT /api/v1/options/{key}/{locale}` saves an edition. |
| `pressprout seo ...` | Inspect and manage site SEO settings and redirects. |
| `pressprout navigation ...` | Inspect and manage navigation menus and locations. |
| `pressprout taxonomy ...` | Manage taxonomies, terms, and localized term labels. |
| `pressprout media prune [--apply]` | Preview unreferenced private files eligible for deletion. Only `--apply` deletes eligible files. A failed run returns a nonzero exit code and partial counts with `complete: false`. Mirror bytes are logical object sizes. In versioned S3 buckets a delete marker can hide a key while previous payloads remain billable. The bucket owner controls noncurrent version expiration. Even a dry run restores files set aside by an interrupted prune and removes their temporary names. |
| `pressprout media rebuild-renditions [--format webp\|all] [--apply]` | [Make approved public pictures anew](../responsive-images.md) from their originals under the current size rule. Without `--apply` it only reports. |
| `pressprout media retire-version` | [Preview the retirement of one media version](../storage.md). The operation refuses current or referenced versions. |
| `pressprout content prune-revisions --file cleanup.json` | [Preview obsolete revisions](../storage.md#draft-revision-cleanup) for one article. Applying a plan requires the matching article version and exact eligible revision IDs. |
| `pressprout download ...` | Upload private file versions, assemble download packages, set passwords/terms/quotas, and issue signed grants (`downloads` module). |
| `pressprout download public --site-id SITE --package-id PACKAGE --version-id VERSION` | Publish one bound file and return its stable path. Use `--withdraw` in place of `--version-id VERSION` to turn off public access. |
| `pressprout form ...` | Manage public forms and submissions (`forms` module). |
| `pressprout discussion limits show` / `pressprout discussion limits set` | Inspect or change ten-minute visitor comment limits per client and site. Pass the version from `show` to `set --expected-version`. |
| `pressprout quality sweep [--changed-only] [--every 1m]` | Run content quality scans for broken internal links, missing alt text, overdue reviews, and stale translations (`quality` module). A repeating sweep pauses while the module is off and resumes from the same article. |

---

## Themes & Compiled Modules

| Command | Description |
| --- | --- |
| `pressprout theme scaffold --id <vendor.name> --output <path>` | Generate a new Go `html/template` theme skeleton with `theme.json`, templates, partials, and assets. |
| `pressprout theme inspect --source <path> --themes-dir <dir>` | Validate manifest, templates, assets, and compatibility against Theme API `1.0.0`. |
| `pressprout theme install --source <path> --themes-dir <dir>` | Verify integrity and install a versioned theme release. |
| `pressprout theme activate --site-id <uuid> --expected-generation <n> --id <id> --version <v> --themes-dir <dir>` | Activate an installed theme release. |
| `pressprout module scaffold --id <vendor.name> --output <path>` | Generate a new compiled Go module skeleton (`pkg/extension` `1.3.0`) with `manifest.json`, `module.go`, `migrations/`, and tests. |
| `pressprout module list / enable / disable` | Inspect and toggle built-in or compiled modules for a site. |
| `pressprout module inventory / export / purge` | Inspect or export a compiled module’s data across **all sites**. Protect the export as private data. Purging requires disabling the module and confirming its exact ID. Back up first. |

---

## AI, Remote MCP & Search

| Command | Description |
| --- | --- |
| `pressprout mcp --admin-origin <url> --token-file <path>` | Run the stdio article-scoped editorial MCP bridge for a local LLM client. |
| `pressprout remote-mcp ...` | Inspect and manage Remote MCP admission, connections, and configuration (`agents` module). |
| `pressprout search ...` | Index and evaluate hybrid semantic vector search (`semantic-search` module). |

---

## Security, Identity, Mail & Queue

| Command | Description |
| --- | --- |
| `pressprout user bootstrap / recover / fields ...` | Create initial admin user, reset forgotten passwords offline, or manage private user profile fields. |
| `pressprout role ...` | Inspect and manage built-in and custom roles (`custom:<slug>`). |
| `pressprout security ...` | Manage IP allow/deny rules, security events, and Aegrail Gate state. |
| `pressprout federation ...` | Configure and link OpenID Connect SSO identities (`sso` module). |
| `pressprout schedule ...` / `pressprout outbox ...` | Inspect and manage publication schedules and outbox deliveries. |
| `pressprout outbox failures --site-id UUID` | Page through failed publication deliveries. Use `--limit` to control the page size and pass `next_after` to `--after`. |
| `pressprout outbox journal --site-id UUID [--limit 20] [--after recorded_at,event_id]` | Read a JSON array of up to 100 transitions, newest first. For the next page, join the last entry’s exact `recorded_at` and `event_id` values with a comma and no spaces. The next page excludes that entry. |
| `pressprout mail ...` / `pressprout postmark-events ...` | Configure mail routes, send test mail, inspect delivery alerts, and configure Postmark event webhooks. |
| `pressprout mail test` | By default, a successfully reported result exits zero even if delivery failed. Use `--require-accepted` to print the same JSON and exit nonzero unless the transport accepted the message. If another worker is still processing it, check `mail status` later. Use `--simulate` alone to validate without queuing or sending. |

---

## Import, Export, Documentation & Network

| Command | Description |
| --- | --- |
| `pressprout import wordpress inventory / term-map / apply / menus / menu / redirects / discussion / feeds` | WordPress migration: review, terms, content with uploads, menus, redirects, comments and feed identities (`import` module). |
| `pressprout import wordpress acf-inventory / acf-locations / acf-schema` | ACF field groups: count, match to a source type, compile to a content type and mapping. |
| `pressprout export wordpress` | Write a WordPress WXR export. Native content packages come from `pressprout content package export`. |
| `pressprout docs facts / validate / bundle / verify-release / plan / apply` | Offline release-documentation bundle packaging and verification. |
| `pressprout network ...` | Multi-site directory, origin routing, provisioning, and coordinated upgrades (`network` module). |
