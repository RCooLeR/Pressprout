# Configuration & Environment Variables Reference

Every `pressprout serve` and `pressprout worker` option can be supplied either as a CLI flag (`--flag-name`) or as a `PRESSPROUT_*` environment variable. Sensitive secrets **always** use `*_FILE` options pointing to private files (`0400`/`0600`) outside the repository.

> **Boot config vs Live Desk settings**: Network binds, database DSNs, storage directories, and secret file paths are boot-time options. Reader languages, Site Title/Tagline, Timezone/Date format, Trusted Proxies, Client IP Header, Trace Sampling, Maintenance Mode, Modules, Consent, SEO, Mail Routes, and Remote MCP client allowlists/DCR can all be changed **live inside the Desk** without restarting!

---

## 1. Database & Startup

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--engine` | `PRESSPROUT_DB_ENGINE` | *(required)* | `postgres`, `mysql`, or `mariadb`. |
| `--dsn-file` | `PRESSPROUT_DB_DSN_FILE` | *(required)* | Private file containing the database connection string. |
| `--auto-migrate` | `PRESSPROUT_AUTO_MIGRATE` | `true` | Automatically apply pending core and compiled-module migrations on startup under a DB lock. |
| `--site-id` | `PRESSPROUT_SITE_ID` | *(auto)* | Explicit site UUID (auto-detected from `site_installation` on initialized sites). |
| `--host-id` | `PRESSPROUT_HOST_ID` | *(auto)* | Explicit publication host UUID (auto-detected on initialized sites). |
| `--env` | `PRESSPROUT_ENV` | `""` | Deployment environment badge shown in the staff Admin Bar (`local`, `development`, `staging`, `production`). |

---

## 2. Network, Origins & Reverse Proxy

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--listen` | `PRESSPROUT_LISTEN` | `127.0.0.1:8080` | Public HTTP listener (`0.0.0.0:8080` inside containers). |
| `--ops-listen` | `PRESSPROUT_OPS_LISTEN` | `127.0.0.1:8081` | Private operations listener (`/healthz`, `/readyz`, `/metrics`). |
| `--public-origin` | `PRESSPROUT_PUBLIC_ORIGIN` | `http://localhost:8080` | Public scheme + host (+ port) for host matching & canonical URLs. |
| `--admin-origin` | `PRESSPROUT_ADMIN_ORIGIN` | *(disabled)* | Enable `/admin/`, `/api/v1/`, and `/mcp` on `public` or a dedicated origin (e.g. `https://desk.example.org`). |
| `--preview-origin` | `PRESSPROUT_PREVIEW_ORIGIN` | *(disabled)* | Enable private `/preview/` links on `public` or a dedicated origin (requires `--admin-origin`). |
| `--trusted-proxy` | `PRESSPROUT_TRUSTED_PROXIES` | *(none)* | Initial trusted reverse-proxy CIDRs or `private`/`docker` (also editable live in **Settings › Operations**). |
| `--client-ip-header` | `PRESSPROUT_CLIENT_IP_HEADER` | `x-forwarded-for` | Header for real client IP: `x-forwarded-for`, `x-real-ip`, or `cf-connecting-ip`. |
| `--analytics-exclude-ip` | `PRESSPROUT_ANALYTICS_EXCLUDE_IPS` | *(none)* | Client IP addresses or CIDR prefixes excluded from first-party statistics, 404 counts, anonymous HTML caching and optional vendor tags (combined with per-site exclusions in **Analytics › Analytics settings**). |
| `--consent-region-proxy` | `PRESSPROUT_CONSENT_REGION_PROXIES` | *(disabled)* | Proxy CIDRs trusted to supply consent country/subdivision headers. |

---

## 3. Filesystem Storage, Themes & Backups

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--private-files-dir` | `PRESSPROUT_PRIVATE_FILES_DIR` | *(none)* | Root directory for uploaded media blobs, approved renditions, download packages, default `geoip/` and the default webhook key. Use the same persistent directory on `serve` and `worker`. |
| `--themes-dir` | `PRESSPROUT_THEMES_DIR` | *(none)* | Directory storing installed theme releases and Visual Theme Designer child themes. |
| `--theme-dir` | `PRESSPROUT_THEME_DIR` | *(none)* | Local development theme directory (use with `--watch-theme`). |
| `--theme-source` | *(CLI only)* | *(none)* | Prepared theme package to preview during development. |
| `--watch-theme` | *(CLI only)* | `false` | Live-reload local theme templates & assets via SSE (`/_pressprout/dev/reload`). |
| `--backup-dir` | `PRESSPROUT_BACKUP_DIR` | *(none)* | Directory of backup bundles listed/created by **Tools › Backups** and Remote MCP. |
| `--backup-allow-download` | `PRESSPROUT_BACKUP_ALLOW_DOWNLOAD` | `false` | Allow operators to download `.tar.gz` backup archives from the Desk. |
| `--import-dir` | `PRESSPROUT_IMPORT_DIR` | *(system temp)* | Private staging folder for Desk import uploads. |
| `--download-grant-key-file` | `PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE` | *(none)* | 32–256 byte private key required to issue protected grants. Public download links work without it. |
| `--download-s3-config-file` | `PRESSPROUT_DOWNLOAD_S3_CONFIG_FILE` | *(none)* | Optional private JSON config for mirroring download files to S3-compatible object storage. The mirror gets files from `pressprout download import` and ZIPs from `pressprout download bundle` or the MCP `create_download_bundle` tool. Uploads in the desk and over MCP stay in the private files directory. |

---

## 4. Security, Firewall, GeoIP & Authentication

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--aegrail-gate-state` | `PRESSPROUT_AEGRAIL_GATE_STATE` | *(pass-through)* | Private state file activating the built-in **Aegrail Gate** firewall. |
| `--aegrail-gate-history-dir` | `PRESSPROUT_AEGRAIL_GATE_HISTORY_DIR` | `<state-dir>/history` | Private directory for Aegrail Gate sanitized request history. |
| `--geoip-city-db` | `PRESSPROUT_GEOIP_CITY_DB` | `<private-files-dir>/geoip/GeoLite2-City.mmdb` | Local MaxMind GeoLite2-City / DB-IP City MMDB for offline geolocation. |
| `--maxmind-license-key-file` | `PRESSPROUT_MAXMIND_LICENSE_KEY_FILE` | *(none)* | Private file containing a MaxMind license key for 6-hour automatic MMDB updates. |
| `--authenticator-key-file` | `PRESSPROUT_AUTHENTICATOR_KEY_FILE` | *(none)* | Base64 AES-256 key file enabling TOTP 2FA enrollment. |
| `--oidc-config-file` | `PRESSPROUT_OIDC_CONFIG_FILE` | *(none)* | Private JSON settings enabling OpenID Connect SSO (`sso` module). |
| `--account-recovery-key-file` | `PRESSPROUT_ACCOUNT_RECOVERY_KEY_FILE` | *(none)* | Private key file signing password-reset links. |
| `--account-recovery-from` | `PRESSPROUT_ACCOUNT_RECOVERY_FROM` | *(none)* | Sender mailbox for password-reset emails. |

---

## 5. AI, Remote MCP & Semantic Search

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--remote-mcp-config-file` | `PRESSPROUT_REMOTE_MCP_CONFIG_FILE` | *(zero-config)* | Optional explicit public client configuration file (no longer required for standard Remote MCP). |
| `--remote-mcp-allow-loopback-http` | `PRESSPROUT_REMOTE_MCP_ALLOW_LOOPBACK_HTTP` | `false` | Permit plain HTTP loopback Remote MCP for local development only. |
| `--ai-text-model` | `PRESSPROUT_AI_TEXT_MODEL` | *(none)* | Local Ollama model name for editorial writing & SEO suggestions (`ai-assistant` module). |
| `--ai-ollama-origin` | `PRESSPROUT_AI_OLLAMA_ORIGIN` | `http://127.0.0.1:11434` | Ollama or compatible LLM gateway origin. |
| `--ai-ollama-key-file` | `PRESSPROUT_AI_OLLAMA_KEY_FILE` | *(none)* | Optional bearer key file for `--ai-ollama-origin`. |
| `--ai-image-model-file` | `PRESSPROUT_AI_IMAGE_MODEL_FILE` | *(none)* | JSON recipe for local `stable-diffusion.cpp` image generation (`image-generation` module). |
| `--ai-image-origin` | `PRESSPROUT_AI_IMAGE_ORIGIN` | `http://127.0.0.1:1234` | Local `stable-diffusion.cpp` server origin. |
| `--ai-image-key-file` | `PRESSPROUT_AI_IMAGE_KEY_FILE` | *(none)* | Optional bearer key file for `--ai-image-origin`. |
| `--ai-image-provider-id` | `PRESSPROUT_AI_IMAGE_PROVIDER_ID` | *(none)* | Stable UUID identifying the shared image daemon. |
| `--ai-image-daily-limit` | `PRESSPROUT_AI_IMAGE_DAILY_LIMIT` | `10` | Max new generated image requests per site per UTC day. |
| `--search-vector-dsn-file` | `PRESSPROUT_SEARCH_VECTOR_DSN_FILE` | *(none)* | Vector index DSN file (`semantic-search` module; PostgreSQL pgvector or MariaDB vector). |
| `--search-index-interval` | `PRESSPROUT_SEARCH_INDEX_INTERVAL` | *(worker)* | Periodic semantic search re-index interval on `pressprout worker` (0 or ≥ 1m). |

---

## 6. Headless API, Diagnostics, Caching, Mail & Feeds

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--public-content-api-origin` | `PRESSPROUT_PUBLIC_CONTENT_API_ORIGINS` | *(none)* | Allowed CORS origins for anonymous Public Content API reads (repeatable, up to 32). |
| `--public-video-cors` | `PRESSPROUT_PUBLIC_VIDEO_CORS` | `false` | Allow the configured public API origins to read public MP4 and WebVTT anonymously. |
| `--public-form-origin` | `PRESSPROUT_PUBLIC_FORM_ORIGINS` | *(none)* | Allowed CORS origins for public form submissions (repeatable). |
| `--recaptcha-secret-file` | `PRESSPROUT_RECAPTCHA_SECRET_FILE` | *(none)* | Private file with the Google reCAPTCHA v2 secret key. The site key and the on/off switch are in **Tools › Form builder › Spam protection**; while protection is on and no secret is loaded, forms refuse every submission. Read at start-up. |
| `--public-discussion-origin` | `PRESSPROUT_PUBLIC_DISCUSSION_ORIGINS` | *(none)* | Allowed CORS origins for visitor comments (repeatable). |
| `--llms-path` | *(CLI only)* | *(none)* | Explicit local published article routes to highlight in `/llms.txt` (`headless-api` module). |
| `--cache-epoch` | `PRESSPROUT_CACHE_EPOCH` | `""` | Optional operator cache-busting tag appended to public HTML cache keys. |
| `--trace-every` | `PRESSPROUT_TRACE_EVERY` | `16` | Sample 1 public request trace per N requests (`0` disables sampling; live-editable in Desk). |
| `--trace-capacity` | `PRESSPROUT_TRACE_CAPACITY` | `256` | Max sampled traces retained in memory per instance. |
| `--trace-retention` | `PRESSPROUT_TRACE_RETENTION` | `15m` | Retention window for sampled traces, from 1 to 1,440 whole minutes. |
| `--mail-from` | `PRESSPROUT_MAIL_FROM` | *(recovery-from)* | Default sender mailbox for test emails from the Desk. |
| `--mail-secrets-dir` | `PRESSPROUT_MAIL_SECRETS_DIR` | *(none)* | Set the same private absolute directory (`0700`) on `serve` and each `worker` for [site-managed mail credential files](../mail-providers.md#routing-rotation-and-operational-checks). |
| `--webhook-secret-key-file` | `PRESSPROUT_WEBHOOK_SECRET_KEY_FILE` | `<private-files-dir>/webhook-secrets.key` when private storage is configured | Global override for [signed outbound webhooks](../guides/platform-features.md#outbound-webhooks-tools--webhooks). Supply the same private file containing 32 random bytes encoded as 64 hexadecimal digits on `serve` and every `worker`. Only the default file is generated automatically. |
| `--postmark-event-username` / `--postmark-event-password-file` | `PRESSPROUT_POSTMARK_EVENT_USERNAME` / `_PASSWORD_FILE` | *(none)* | Basic-auth credentials for incoming Postmark bounce/delivery event webhooks. |
| `--news-publication-name` | `PRESSPROUT_NEWS_PUBLICATION_NAME` | *(none)* | Enables the Google News sitemap for core Posts under this publication name. |
| `--content-fallback-locale` / `--search-fallback-locale` | `PRESSPROUT_CONTENT_FALLBACK_LOCALE` / `PRESSPROUT_SEARCH_FALLBACK_LOCALE` | *(none)* | Fallback locale offered for missing translations or empty search results. |
| `--wordpress-feed-source` / `--wordpress-feed-base` | `PRESSPROUT_WORDPRESS_FEED_SOURCE` / `_BASE` | *(none)* | Serves preserved WordPress RSS2/Atom subscriptions for the named import source. |
