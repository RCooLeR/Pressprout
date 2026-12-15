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

```ini
# /etc/systemd/system/pressprout.service
[Unit]
Description=Pressprout Web Server
After=network-online.target postgresql.service

[Service]
User=pressprout
Group=pressprout
EnvironmentFile=/etc/pressprout/env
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
- Signed-in staff continue accessing `/admin/` and previewing the live public site normally to verify upgrades before reopening.

### Consistent Backups & Verified Restore
Configure `--backup-dir /var/lib/pressprout/backups` (and optionally `--backup-allow-download`) to manage backups directly from **Tools › Backups** (`/admin/tools/backups`), via Remote MCP, or via CLI:

![Tools Backups Screen](../assets/screenshots/desk-operations-backups.png)

The list shows recent bundles first. Use the page controls for older ones. The latest complete backup for this site is calculated across the folder, including bundles on other pages. This summary checks manifests. Backup creation from the command line, Desk and Remote MCP verifies the source data and checks references against the copied files before publishing the completion manifest. Rehearse a restore to verify the recovery point. Keep the authenticator key or `analytics-secrets.key` with the site's separately managed secrets.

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

# Recheck restored integrity and release serving & workers from restore maintenance
pressprout restore finish \
  --assets-dir /var/lib/pressprout-restored
```

`restore finish` also gathers the database's planner statistics before it releases serving: a native import leaves them empty, and the first uncached pages would otherwise run past the five-second lookup deadline and answer 503. After loading a large amount of content another way, run `ANALYZE` (PostgreSQL) or `ANALYZE TABLE` (MySQL, MariaDB) yourself, or wait for the engine's background pass.

A public page that fails on the server answers 503 (500 for a template failure) without details. The cause goes to the server log and to **Diagnostics**, as "could not serve a public page" with the path, the error and whether the deadline passed.

> **Note:** Native backup/restore uses the matching database client tools (`pg_dump`/`psql`, `mysqldump`/`mysql`, or `mariadb-dump`/`mariadb`) installed on the host. Backups never include secret `*_FILE` credentials or `--mail-secrets-dir`.

---

## 5. Safe Upgrades

1. **Inspect the candidate binary**: Run `./pressprout-new version --sha256` and compare `core_schema`, `theme_api`, and `extension_api`.
2. **Run read-only preflight**:
   ```sh
   ./pressprout-new upgrade plan
   ```
3. **Take a backup** (via **Tools › Backups** or `pressprout backup`).
4. **Enable Maintenance Mode** (optional for major schema changes) and swap the binary.
5. **Start the new binary**: `--auto-migrate=true` applies pending core and compiled-module migrations under a database lock before serving traffic (or run `./pressprout-new migrate` explicitly first with `PRESSPROUT_AUTO_MIGRATE=false`).
6. **Verify**: Run `./pressprout-new healthcheck` and inspect **Overview › Site Health** and **Tools › Diagnostics**.

---

## 6. Outbound Mail Providers

Configure mail transports in **Settings › Mail** (with `--mail-secrets-dir` set to an absolute `0700` directory for write-only secrets) or via CLI routes:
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
