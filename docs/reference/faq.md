# Frequently Asked Questions (FAQ)

---

## General & Architecture

### Is Pressprout just "WordPress in Go"?
No. Pressprout borrows familiar editorial ergonomics where they shine (structured posts/pages, sticky posts, custom fields, menus, a staff Admin Bar, clean WordPress/ACF migration), then goes far beyond legacy CMS architectures: a single static Go executable, native multilingual translation groups, immutable revisions, a built-in **Aegrail Gate** firewall, cookie-free first-party analytics & regional consent, a durable SQL job queue & worker pool, an in-page **Debug Bar** & Telescope diagnostics inspector, and **Zero-Config Remote MCP** with 180+ tools and a human-in-the-loop Approval Inbox — all without a fragile third-party plugin ecosystem.

### Do I need Node.js, PHP, Python, or Redis in production?
**No.** Production requires only:
1. One static `pressprout` executable (embeds the entire React/TypeScript Desk UI and SQL migrations).
2. One SQL database (**PostgreSQL 17+**, **MySQL 8.4+**, or **MariaDB 11.4+**).
3. Persistent local directories for private files, themes, and optional backups.

Node.js 26 is only needed if you edit the Desk frontend source inside `admin/`. No Redis or RabbitMQ is required — the durable job queue, schedules, outbox, and sessions all run natively on your SQL database.

### Can one process run both the web server and background tasks?
Yes for lightweight setups, and for production you can run `pressprout worker` alongside `pressprout serve` (in the same container or as a separate systemd unit). `pressprout worker` automatically reads the installed site identity from SQL with zero extra flags and uses a goroutine pool with SQL row locking so multiple worker instances scale safely without duplicate execution.

---

## Databases & Storage

### Which database engine should I choose?
All three supported families — **PostgreSQL 17+**, **MySQL 8.4+**, and **MariaDB 11.4+** — pass the exact same behavioral test suite. Choose whichever your team operates best:
- **PostgreSQL 17–19**: Recommended default; also supports `pgvector` if you want hybrid semantic search.
- **MariaDB 11.4–12.3**: Full support including native vector search for `semantic-search`.
- **MySQL 8.4–9.x**: Full core support with strict single-statement DDL migrations.

### Does creating a custom content type or field run `ALTER TABLE`?
No. Content type schemas live as versioned data (`content_types` + `schema_versions`), drafts live as immutable JSON snapshots in `article_revisions`, and filterable public fields are indexed into `published_field_values`. Editors can evolve schemas safely without schema-lock downtime.

### Are database migrations automatic on upgrade?
Yes by default (`--auto-migrate=true`). `site init`, `serve`, and `worker` acquire a database migration lock and apply pending core and compiled-module migrations safely on startup. In strict CI/CD pipelines, set `PRESSPROUT_AUTO_MIGRATE=false` and run `pressprout migrate` as an explicit release step.

---

## AI & Remote MCP

### Is it safe to connect Claude, VS Code, or Cursor to my live Pressprout site?
Yes — Pressprout was built with layered AI guardrails:
- **OAuth 2.1 + S256 PKCE** with rotating refresh tokens and reuse detection.
- **Per-call live role & scope intersection**: an agent can never exceed the consenting user's current capabilities or language scope.
- **Approval Inbox (9 guarded operations)**: publishing, unpublishing, scheduling, cancelling a schedule, trashing an article, purging the HTML cache, saving the site design, creating a content type, and changing a content type schema automatically queue in **AI & Agents › Approval inbox** for human approval unless explicitly delegated.
- **Activity history**. Tools › Audit log covers editorial changes and permanent deletions. For agent requests and decisions, check the approval inbox. Cleanup can remove decided requests after seven days.

### Do I have to send my content to a cloud LLM to use Editorial AI?
No. Pressprout's built-in **AI Assistant** runs against your own local **Ollama** server (`--ai-text-model`), **Image Generation** runs against local **`stable-diffusion.cpp`**, and **Semantic Search** uses local embeddings in PostgreSQL or MariaDB. External cloud AI clients connect *only* if you explicitly enable the `agents` module and approve an OAuth connection.

### What is `X-Pressprout-MCP-Profile` (or `?profile=`)?
Passing `?profile=start` (recommended default for new agents: 17 core tools plus `find_tools` / `use_read_tool` / `use_write_tool`) or `X-Pressprout-MCP-Profile: editorial`, `builder`, or `ops` narrows the advertised MCP tool list from ~180+ tools down to the exact domain your client needs, keeping token overhead low and improving tool selection accuracy on smaller-context models.

---

## Themes, Layouts & Custom Modules

### Can I update a theme without rebuilding the Go binary?
Yes. Themes are runtime-loaded Go `html/template` packages stored in `--themes-dir` (or live-reloaded locally via `--theme-dir ... --watch-theme`). Designers can also tweak colors, typography, and dark mode visually in **Appearance › Themes › Visual Design** with preview and 1-click rollback.

### When should I write a Custom Go Module instead of using Content Types?
Use **Content Types + Custom Fields + Visual Form Builder + Webhooks** whenever your need is structured publishing, forms, or external event triggers — zero Go code required. Write a **Compiled Go Module** (`pkg/extension` `1.3.0`) when you need custom SQL tables, server-side form actions, domain aggregates (like commerce catalogs/orders), trusted Desk screens, or custom durable background jobs & recurring schedules (which can even expose themselves directly as Remote MCP tools via `MCPExpose: true`).

### Can I use Pressprout headlessly with React, Vue, Next.js, or Astro?
Yes. Enable the **`headless-api`** module, configure `--public-content-api-origin` for CORS, and query `/_pressprout/api/v1/items`, `/menus/{location}`, `/search`, and `/llms.txt`. See runnable React and Vue headless apps in [`examples/frontends/`](../../examples/frontends/README.md).

---

## Security, Privacy & Performance

### Do visitors see the Admin Bar or Debug Bar?
Never. Both are strictly capability-gated (`admin_bar` and `debug_bar`), rendered only for authenticated staff sessions, and completely excluded from the anonymous HTML cache.

### How does Pressprout cache public pages without Redis or stale leaks?
Pressprout maintains an in-process, byte-bounded `singleflight` HTML cache whose keys embed the SQL `dependency_generations` counter + `cache-epoch` + restore epoch. Access policy is checked before every cache lookup, and any publish, menu save, or theme switch advances the dependency generation in the same SQL transaction — retiring stale entries atomically without cache-invalidation race conditions.

### Do I need an external WAF or cookie-banner SaaS?
Not for most sites. **Aegrail Gate** (`aegrail-gate` module) provides built-in rate limiting, probe filtering, IP rules, and offline GeoIP rules, while the **`analytics`** + **`consent`** modules provide cookie-free server-side analytics and regional consent-gated vendor tags (GA4, GTM, Ads, Clarity, pixels, embeds) out of the box.

### How does Pressprout handle secrets?
All secrets (database DSN, TOTP key, OIDC client secret, recovery key, download grant key, Ollama key, MaxMind key) are read from private `*_FILE` paths (or write-only files in `--mail-secrets-dir`). Pressprout never writes secret values into SQL tables, structured logs, diagnostics traces, exports, or backup bundles.

---

## Migration & Operations

### Will my WordPress URLs, ACF fields, and RSS subscribers survive migration?
Yes. `pressprout import wordpress acf-schema` compiles ACF groups into native content types, `pressprout import wordpress apply` imports WXR posts/pages/CPTs/sticky flags/excerpts safely, `pressprout import wordpress redirects` preserves legacy URLs, and `pressprout import wordpress feeds` preserves original RSS GUIDs and Atom entry IDs so existing feed readers never see duplicate articles.

### What if I forget my admin password and mail isn't configured?
Run the offline operator recovery command directly on the host or container:
```sh
pressprout user recover --site-id "$SITE_ID" --username owner --password-file /private/new.password
```
