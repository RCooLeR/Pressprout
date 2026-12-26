# Deployment & Operations Guide

Pressprout deploys as a **single static binary** with zero runtime language dependencies. This guide covers reverse proxies, systemd, Docker, consistent backups and restore, rehearsed upgrades, maintenance mode, mail delivery, and monitoring.

---

## 1. Listeners & Network Topology

`pressprout serve` opens two distinct TCP listeners:

| Listener | Default Bind | Purpose | Exposure |
| --- | --- | --- | --- |
| **Public** (`--listen`) | `127.0.0.1:8080` | Public site, `/admin/`, `/api/v1/`, `/preview/`, `/mcp`, `/_pressprout/api/v1/` | Put behind an HTTPS reverse proxy (Caddy, nginx, Traefik) |
| **Operations** (`--ops-listen`) | `127.0.0.1:8081` | `GET /healthz` (liveness), `GET /readyz` (DB + schema readiness), `GET /metrics` (Prometheus) | Keep strictly private (localhost / internal monitoring network) |

### Dedicated vs Shared Desk Origin
- **Shared origin (simplest)**: `--public-origin https://example.org --admin-origin public --preview-origin public`. Reserves `/admin/`, `/api/v1/`, and `/preview/` on `example.org`. Only use when you trust every script loaded by your public theme.
- **Dedicated Desk origin (strongest browser isolation)**: `--public-origin https://example.org --admin-origin https://desk.example.org --preview-origin https://preview.example.org`. Isolates staff session cookies completely from public site scripts.

---

## 2. Reverse Proxy Configurations

Your reverse proxy **must**:
1. Terminate TLS (HTTPS) and preserve the original `Host` header.
2. Forward client IPs (`X-Forwarded-For` / `CF-Connecting-IP`) and match `--trusted-proxy` (configurable live in **Settings › Operations**).
3. Disable response buffering for SSE live collaboration (`GET /api/v1/content/*/live`).
4. Omit `/preview/` tokens from access logs.

### Caddy (`Caddyfile`)

```caddyfile
example.org {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1
    }
}
```

### nginx (`/etc/nginx/sites-available/pressprout`)

```nginx
server {
    listen 443 ssl http2;
    server_name example.org;

    # TLS config here ...

    client_max_body_size 64m;

    location ~ ^/api/v1/content/[^/]+/live$ {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 1500s;
    }

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

---

## 3. systemd Units (`serve` + `worker`)

Create `/var/lib/pressprout` with owner `pressprout` and mode `0700` before starting the services. Keep pending Desk imports there across restarts. The web service uses its private temporary directory for scratch files such as audit CSV exports.

Enable and monitor both units independently. The web readiness probe can stay green while scheduled publications and outbox delivery are stalled because the worker stopped.

```ini
# /etc/systemd/system/pressprout.service
[Unit]
Description=Pressprout Web Server
After=network-online.target postgresql.service

[Service]
User=pressprout
Group=pressprout
EnvironmentFile=/etc/pressprout/env
Environment=PRESSPROUT_IMPORT_DIR=/var/lib/pressprout/imports
PrivateTmp=true
ExecStart=/usr/local/bin/pressprout serve
Restart=on-failure
RestartSec=3s
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/pressprout

[Install]
WantedBy=multi-user.target
```

```ini
# /etc/systemd/system/pressprout-worker.service
[Unit]
Description=Pressprout Background Worker
After=network-online.target postgresql.service

[Service]
User=pressprout
Group=pressprout
EnvironmentFile=/etc/pressprout/env
ExecStart=/usr/local/bin/pressprout worker
Restart=on-failure
RestartSec=3s
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/pressprout

[Install]
WantedBy=multi-user.target
```

---

## 4. Operations Settings, Maintenance Mode & Backups

### Live Operational Controls (`Settings › Operations`)
Change reverse-proxy trust (`Trusted proxies`, `Client IP header`), language fallback locales, trace sampling interval, backup archive downloads, and **Maintenance mode** live without restarting the server.

![Settings Operations and Maintenance Mode](../assets/screenshots/desk-maintenance-mode.png)

When **Maintenance mode** is enabled:
- Anonymous visitors receive `503 Service Unavailable` with your custom message and `Retry-After` header.
- Staff can still edit in the Desk. When the Desk and public site share a hostname, signed-in staff can also view public pages. On a dedicated Desk hostname, the browser sends the session cookie only to the Desk, so staff see the same 503 notice as visitors on the public site.

### Consistent Backups & Verified Restore
Configure `--backup-dir /var/lib/pressprout/backups` (and optionally `--backup-allow-download`) to manage backups directly from **Tools › Backups** (`/admin/tools/backups`), via Remote MCP, or via CLI:

![Tools Backups Screen](../assets/screenshots/desk-operations-backups.png)

The list shows recent bundles first. Use the page controls for older ones. The latest date covers manifests across all pages. Use **Verify files** before rotating an older bundle. This checks the inventory and all listed payload checksums, including the database dump. Keep the older copy if verification fails. For Desk actions, use a folder name of up to 128 ASCII letters, digits, dots, underscores and hyphens, starting with a letter or digit and without consecutive dots. Rename `Before upgrade` to `Before-upgrade` on the server and refresh. Backup creation from the command line, Desk and Remote MCP verifies the source data and checks the files that the database names against the copied ones before publishing the completion manifest. The site can stay in use: the bundle holds the content and files from the moment of the database dump, and later uploads and edits belong to the next backup. Do not run `pressprout media prune` until the backup has finished. Rehearse a restore to verify the recovery point. Keep the authenticator key or `analytics-secrets.key` with the site's separately managed secrets.

Downloads include only the manifest, inventory and listed files. If a transfer stops, inspect the server copy and verify a new download before rotating it. Desk deletion stops if the folder contains extra items. Keep notes and checksums outside the bundle. If Desk loses track of a running job, check the refreshed folder before starting another backup.

```sh
# Create a consistent backup bundle (DB dump + private files + installed themes + manifest)
pressprout backup \
  --private-files-dir /var/lib/pressprout/private-files \
  --themes-dir /var/lib/pressprout/themes \
  --output /var/lib/pressprout/backups/2026-12-09

# Restore into a fresh empty database and fresh asset directory
pressprout restore \
  --input /var/lib/pressprout/backups/2026-12-09 \
  --assets-dir /var/lib/pressprout-restored

# Inspect held mail with pressprout mail list --state unknown and reconcile pending deliveries.
# Recheck restored integrity and release serving & workers from restore maintenance
pressprout restore finish \
  --assets-dir /var/lib/pressprout-restored
```

For a rehearsal, extract a downloaded archive into an isolated installation with the same engine and compiled modules. Use the extracted bundle folder as `--input`, a new empty database and a fresh asset directory. Keep outbound delivery and schedules off. Restore separately retained secrets, including the keys for authenticators, analytics and webhook signing where configured.

Before restarting, point both server and workers at the restored database. Use the paths printed by `restore finish` for `--private-files-dir` and `--themes-dir` wherever configured. In this example those paths are `/var/lib/pressprout-restored/private` and `/var/lib/pressprout-restored/themes`. Start the isolated server with the original trees unavailable and compare a themed page and the checksum of a private download with the snapshot. This rehearsal tests database import and runtime compatibility. Repeat these configuration changes for an actual recovery before restarting services. Review held jobs and paused schedules in **Tools › Queue** before releasing work or enabling schedules. Check unfinished image requests in **Media**.

**Agents and Remote MCP after a restore:** Restoring a database intentionally revokes all prior sessions, personal keys, and agent connections and disables Remote MCP (`remote_mcp_admission.enabled = FALSE`) so agents pointing at the old environment cannot replay writes against the restored site. After `restore finish` and verifying the restored site, re-enable Remote MCP explicitly (`pressprout remote-mcp status --site-id <id>` followed by `pressprout remote-mcp configure --site-id <id> --expected-generation <gen> --config-file <path>`, or re-enabling the `agents` configuration in Desk/CLI) and reconnect AI agents.

`restore finish` also gathers the database's planner statistics before it releases serving: a native import leaves them empty, and the first uncached pages would otherwise run past the five-second lookup deadline and answer 503. After loading a large amount of content another way, run `ANALYZE` (PostgreSQL) or `ANALYZE TABLE` (MySQL, MariaDB) yourself, or wait for the engine's background pass.

A public page that fails on the server answers 503 (500 for a template failure) without details. The cause goes to the server log and to **Diagnostics**, as "could not serve a public page" with the path, the error and whether the deadline passed.

> **Note:** Native backup/restore uses the matching database client tools (`pg_dump`/`pg_restore`, `mysqldump`/`mysql`, or `mariadb-dump`/`mariadb`) installed on the host. For PostgreSQL, `pg_dump` and `pg_restore` **must match the PostgreSQL server major version** (for example, `postgresql-client-17` for PostgreSQL 17, or `postgresql-client-19` for PostgreSQL 19); if an older client appears earlier on `PATH`, place the matching PostgreSQL client binary directory first on `PATH`. Backups never include secret `*_FILE` credentials or `--mail-secrets-dir`.

---

## 5. Safe Upgrades

Follow [Rehearse and deploy](../upgrades-and-deployment.md#rehearse-and-deploy). Freeze writes before taking the final backup with the old binary. Drain traffic, stop all web and worker processes, and block scheduled tasks and CLI writes. Desk maintenance mode still permits staff edits. Keep writers stopped through migration and verification.

Rehearse [recovery](../upgrades-and-deployment.md#readiness-and-recovery) before upgrading. Verify that the last edit before the freeze survives a restore to an empty database and fresh asset roots with the matching old binary. Swapping the executable alone leaves the upgraded schema in place.

---

## 6. Outbound Mail Providers

Configure mail transports in **Settings › Mail** or via CLI routes. For [site-managed mail credential files](../mail-providers.md#routing-rotation-and-operational-checks), set `--mail-secrets-dir` on both `serve` and `worker`.
- **Built-in direct delivery** (zero-config fallback)
- **SMTP** (STARTTLS / implicit TLS)
- **Mailgun**, **SendGrid**, **Amazon SES**, and **Postmark** (with authenticated Postmark delivery/bounce webhook ingestion via `--postmark-event-username`, `--postmark-event-password-file`, `--postmark-event-key-file`)

All mail sends go through durable `mail_intents` with automatic retries, failure alerting, and delivery tracking in **Tools › Mail**.

---

## 7. Healthchecks & Prometheus Monitoring

```sh
# Built-in CLI health probe (ideal for Docker HEALTHCHECK / Kubernetes readiness)
pressprout healthcheck --url http://127.0.0.1:8081/readyz

# Scrape Prometheus metrics from the private ops listener
curl -s http://127.0.0.1:8081/metrics
```

In addition to Go runtime, database pool, HTML cache, log, Remote MCP, HTTP latency histogram, and job queue metrics, `/metrics` exposes bounded-cardinality site identity and first-party analytics metrics suitable for fleet-wide Prometheus/Grafana dashboards:

- **Site identity**: `pressprout_site_info{public_origin,environment}` (`1`).
- **Live counters (monotonic since process start)**:
  - `pressprout_analytics_views_total{kind="article|listing"}`
  - `pressprout_analytics_views_by_source_total{source="direct|internal|search|social|other"}`
  - `pressprout_analytics_searches_total{result="matched|empty"}`
  - `pressprout_analytics_bot_requests_total`
  - `pressprout_analytics_excluded_requests_total{reason="staff|browser_cookie|ip|privacy|prefetch"}`
  - `pressprout_analytics_not_found_total`
- **Persisted rolling-window gauges** (aggregated from SQL in the site time zone and cached for 60 seconds, so values survive restarts; `window` is `today`, `7d`, or `30d`):
  - `pressprout_analytics_module_enabled` (`1` or `0`)
  - `pressprout_analytics_period_views{window}`, `pressprout_analytics_period_article_views{window}`, `pressprout_analytics_period_listing_views{window}`
  - `pressprout_analytics_period_entrances{window}`, `pressprout_analytics_period_search_views{window}`, `pressprout_analytics_period_social_views{window}`, `pressprout_analytics_period_direct_views{window}`, `pressprout_analytics_period_referred_views{window}`
  - `pressprout_analytics_period_searches{window}`, `pressprout_analytics_period_empty_searches{window}`
  - `pressprout_analytics_period_bot_requests{window}`, `pressprout_analytics_period_not_found{window}`
- **Bounded Top-N first-party and cached provider gauges** (cached for 60 seconds; connected Google Search Console, GA4, and Bing Webmaster 28-day caches refresh in the background every 2 hours while Clarity and PageSpeed remain cache-read-only):
  - `pressprout_analytics_top_referrer_views{window="7d|30d",host,category}` (Top 15 referrer domains)
  - `pressprout_analytics_top_search_term_searches{window="30d",locale,term}` and `pressprout_analytics_top_search_term_empty{window="30d",locale,term}` (Top 15 on-site search terms meeting the privacy threshold)
  - `pressprout_analytics_top_article_views{window="7d|30d",locale,path,title}` (Top 15 articles)
  - `pressprout_analytics_top_not_found_hits{path}` (Top 15 retained 404 paths)
  - `pressprout_consent_receipts_sampled{category="total|preferences|analytics|marketing"}`
  - `pressprout_search_console_{clicks,impressions,ctr,position}{provider="google|bing",window}`, `pressprout_search_console_{indexed_pages,crawl_errors}{provider="bing"}`, and `pressprout_search_console_top_query_{clicks,impressions,ctr,position}{provider,window,query}` (Top 15 Google / Top 10 Bing organic queries)
  - `pressprout_ga4_{visitors,sessions,pageviews,engagement_rate}{window}`, `pressprout_ga4_channel_sessions{window,channel}` (Top 8), and `pressprout_ga4_country_visitors{window,country}` (Top 10)
  - `pressprout_pagespeed_score{strategy="mobile|desktop",category="performance|accessibility|best_practices|seo"}` (when cached)
