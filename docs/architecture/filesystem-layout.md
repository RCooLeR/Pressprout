# Filesystem Layout

Pressprout separates **source repository layout** (what you clone, build, and extend) from **production runtime layout** (the persistent directories and secret files a running server reads and writes). Keeping this boundary strict ensures upgrades replace only one executable while content, blobs, themes, backups, and secrets stay untouched on persistent volumes.

---

## 1. Repository Layout

```text
Pressprout/
├── cmd/
│   └── pressprout/              # Stock binary entrypoint (single call into pkg/host / internal/app)
├── pkg/                         # Public Go SDK imported by custom-host builds and compiled modules
│   ├── extension/               # Compiled module SDK (Extension API 1.4.0: jobs, schedules, blocks, actions, migrations, management)
│   └── host/                    # Custom host runner (lets your own main.go register compiled Go modules, page metadata and printed pages)
├── internal/                    # Private modular-monolith packages (60+ packages grouped by domain & layer)
│   ├── app/                     # CLI commands (urfave/cli/v3), config parsing, wiring, server & worker startup
│   ├── httpserver/              # Public HTTP router, Admin Bar, Debug Bar, live theme reload SSE, static/media serving
│   ├── httpapi/                 # Versioned Admin REST API (/api/v1/*) & Public Content API (/_pressprout/api/v1/*)
│   ├── remotemcp/               # Zero-config Remote MCP (/mcp), OAuth 2.1 + PKCE, 180+ tools, resources, prompts, DCR, module bridge
│   ├── storage/                 # SQL repositories (PostgreSQL / MySQL / MariaDB) & embedded migrations/
│   │   └── migrations/
│   │       ├── postgres/        # Core schema from 000317_baseline (.up.sql / .down.sql)
│   │       ├── mysql/           # MySQL 8.4+ compatible mirrors (1 DDL statement per post-baseline file)
│   │       └── mariadb/         # MariaDB 11.4+ compatible mirrors (1 DDL statement per post-baseline file)
│   ├── rendering/               # Go html/template engine, HTML cache, responsive images, built-in theme & locales/
│   ├── themes/                  # Theme manifests, validation, compatibility preflight, visual/ theme designer
│   ├── jobs/                    # Durable SQL job queue, goroutine worker pool, schedules, retries & heartbeats
│   ├── diagnostics/             # Request trace recorder (Telescope), slog warning/error ring buffer, Prometheus metrics
│   ├── builtinmodules/          # Leaf registry of the 20 switchable built-in modules
│   ├── modules/                 # Compiled module runtime, migrations, projections, aggregates & management dispatch
│   ├── i18n/                    # Server-side translation catalogs (locales/<tag>.json) & CLDR date names
│   ├── mail/                    # Outbound mail transports (SMTP, Mailgun, SendGrid, SES, Postmark) & templates/locales/
│   ├── editorialai/             # Local Ollama editorial writing & SEO assistant
│   ├── editorialmcp/            # Stdio article-scoped editorial MCP bridge
│   ├── imagegen/                # Local stable-diffusion.cpp image worker
│   ├── semantic/                # Hybrid vector search (PostgreSQL pgvector / MariaDB vector index)
│   ├── importer/ & exporter/    # WordPress WXR, ACF, uploads, terms, menus, redirects, feeds & native packages
│   ├── backup/ & backupjob/     # Consistent DB + private blobs + themes backup & restore verification
│   ├── ipaccess/ & geoip/       # IP access rules & offline MaxMind/DB-IP MMDB geolocation
│   └── *service/                # Application service layer (editorial, content, media, seo, forms, consent, analytics, etc.)
├── admin/                       # Browser-based Publishing Desk (React + TypeScript + Sass)
│   ├── src/
│   │   ├── desk/                # Core shell: feature registry, router, command palette, menu sections & flyouts
│   │   ├── features/            # 20 feature modules (articles, editor, types, pages, media, themes, tools, remote-mcp, security, etc.)
│   │   └── locales/             # 29 JSON locale catalogs (+ English in code = 30 Desk interface languages)
│   ├── styles/                  # desk.scss, _palette.scss, _admin-patterns.scss & per-feature partials
│   ├── dist/                    # Prebuilt Desk JS/CSS/license bundles embedded into the Go binary via bundle.go
│   ├── sdk-package/             # SDK package for trusted compiled-module Admin Extensions
│   └── test/                    # Node unit tests and headless browser tests
├── themes/                      # Reference & fixture themes
│   ├── starter/                 # Reference parent theme (html/template, theme.json, assets)
│   ├── starter-child/           # Reference child theme overriding starter templates/partials
│   └── *-demo/                  # Layout, archive, locale & shared-content fixture themes
├── modules/                     # Bundled optional Go modules (e.g. modules/commerce/catalog)
├── examples/                    # Runnable reference implementations
│   ├── site/                    # Independent custom-host Go executable registering a compiled module
│   ├── commerce-site/           # Custom host wiring the commerce catalog module
│   ├── content-types/           # Portable schema JSON examples (e.g. documentation/schema.json)
│   ├── themes/                  # 5 framework-styled themes (Bootstrap, HTMX, React, Vue, Svelte)
│   └── frontends/               # Decoupled headless SPA frontends (React & Vue)
├── tools/
│   └── docs-content/            # CLI helper for converting doc bundles to ordinary content packages
├── scripts/                     # Build, CLDR date generation, and locale conversion helpers
├── testdata/                    # Bilingual resource fixture and WordPress/ACF import samples
├── docs/                        # Markdown documentation, architecture references, guides & screenshots
│   ├── architecture/
│   ├── guides/
│   ├── reference/
│   └── assets/screenshots/
├── go.mod / go.sum              # Single Go module (Go 1.27.5+)
└── README.md                    # Project front door and quickstart
```

---

## 2. Production Runtime Filesystem Layout

Pressprout writes **nothing** inside its installation binary directory. All persistent state lives in your SQL database plus explicit private directories passed by flag or `PRESSPROUT_*` environment variable.

### Recommended Linux / Container Volume Layout

```text
/usr/local/bin/
└── pressprout                           # Single static Go executable (embeds the Desk UI & SQL migrations)

/var/lib/pressprout/                     # Persistent data volume (owned by pressprout:pressprout, mode 0750)
├── private-files/                       # --private-files-dir / PRESSPROUT_PRIVATE_FILES_DIR
│   ├── webhook-secrets.key              # Default shared key for serve and worker. Back up separately.
│   ├── blobs/                           # Content-addressed uploaded media originals, renditions & protected download blobs
│   └── geoip/                           # Default location for offline GeoIP databases when --geoip-city-db is unset
│       ├── GeoLite2-City.mmdb           # Auto-updated every 6h when MaxMind license key is configured
│       └── maxmind.license-key          # Optional Desk-managed writable license key (when flag not pinned)
├── themes/                              # --themes-dir / PRESSPROUT_THEMES_DIR
│   └── <theme-id>/<version>/            # Operator-installed theme releases & Visual Theme Designer generated children
├── backups/                             # --backup-dir / PRESSPROUT_BACKUP_DIR
│   └── <backup-id>/                     # Consistent backup bundles (manifest.json, SQL dump, private blobs, themes)
├── imports/                             # --import-dir / PRESSPROUT_IMPORT_DIR
│   └── <job-id>/                        # Temporary staging for Desk WXR/ACF/package uploads until import completes
├── mail-secrets/                        # --mail-secrets-dir / PRESSPROUT_MAIL_SECRETS_DIR (mode 0700)
│   └── <provider-secret>                # Write-only mail transport credential files managed from Settings › Mail
└── aegrail/                             # Aegrail Gate built-in firewall state
    ├── state.json                       # --aegrail-gate-state / PRESSPROUT_AEGRAIL_GATE_STATE
    └── history/                         # --aegrail-gate-history-dir (defaults to sibling history/ directory)

/run/secrets/                            # Read-only secret files (mode 0400, mounted via Docker secrets / systemd LoadCredential)
├── pressprout-db-dsn                    # PRESSPROUT_DB_DSN_FILE
├── pressprout-owner-password            # Used once by `pressprout site init --password-file`
├── pressprout-download-grant.key        # PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE (32–256 bytes)
├── pressprout-recovery.key              # PRESSPROUT_ACCOUNT_RECOVERY_KEY_FILE
├── pressprout-totp.key                  # PRESSPROUT_AUTHENTICATOR_KEY_FILE (base64 AES-256 key)
├── pressprout-oidc.json                 # PRESSPROUT_OIDC_CONFIG_FILE
├── pressprout-maxmind.key               # PRESSPROUT_MAXMIND_LICENSE_KEY_FILE
└── pressprout-ollama.key                # PRESSPROUT_AI_OLLAMA_KEY_FILE (optional gateway key)
```

---

## 3. Directory Responsibilities & Permissions

| Directory / File | Flag / Env Var | Who Writes | Backed Up by `pressprout backup`? | Notes |
| --- | --- | --- | --- | --- |
| **Private files** | `--private-files-dir` / `PRESSPROUT_PRIVATE_FILES_DIR` | `serve`, `worker`, `media`, `download`, `imagegen` | **Yes** | Stores original uploads, approved image renditions, download packages, default webhook key and `geoip/` folder. Keep this directory outside the web root. Pressprout authorizes and streams files itself. |
| **Installed themes** | `--themes-dir` / `PRESSPROUT_THEMES_DIR` | `theme install`, Desk Visual Theme Designer | **Yes** | Holds versioned theme releases (`<id>/<version>`). Keeps previous releases on disk for instant rollback. |
| **Backups** | `--backup-dir` / `PRESSPROUT_BACKUP_DIR` | `backup`, Desk/MCP backups | No (output target) | Listed in **Settings › Operations › Backups**. Add `--backup-allow-download` to permit `.tar.gz` downloads by operators. |
| **Import staging** | `--import-dir` / `PRESSPROUT_IMPORT_DIR` | Desk import uploads | No (ephemeral) | Defaults to a private temp directory. Set on persistent disk for large WordPress uploads/WXR files. |
| **Mail secrets** | `--mail-secrets-dir` / `PRESSPROUT_MAIL_SECRETS_DIR` | Desk **Settings › Mail** | No (secrets never enter backups) | Must be an absolute path (`0700`). Desk writes secret values once and never reads them back to the browser. |
| **Aegrail Gate state** | `--aegrail-gate-state` / `PRESSPROUT_AEGRAIL_GATE_STATE` | `serve` + Desk Security UI | Managed separately | Without this flag, Aegrail Gate runs in pass-through mode even if the `aegrail-gate` module is enabled. |
| **Secret `*_FILE` paths** | `PRESSPROUT_*_FILE` | Operator / secret manager | **Never** | Pressprout never stores raw credentials in SQL, logs, traces, exports, or backups. |

---

## 4. Local Development Theme & Module Paths

During theme or module development you do not need to install packages into `--themes-dir`:

- **`--theme-dir <path> --watch-theme`**: Serves a local theme directory directly with live-reload SSE (`/_pressprout/dev/reload`) so saving a `.html` template or `.css` file refreshes your browser automatically.
- **`--theme-source <path> --watch-theme`**: Previews a prepared theme package before installation.
- **Custom Go module layout**: `pressprout module scaffold --id vendor.name --output ./modules/name` generates a complete module directory (`manifest.json`, `module.go`, `migrations/`, `module_test.go`) ready to wire into a custom `cmd/site/main.go`. See [Custom Modules Guide](../guides/custom-modules.md).
