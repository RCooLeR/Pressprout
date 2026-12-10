# Quickstart Guide

Get Pressprout running locally or in a single container in under five minutes. One static Go binary includes the public server, the Publishing Desk UI, the built-in background worker, Remote MCP, Aegrail Gate, and embedded SQL migrations.

---

## Prerequisites

- **Database**: One fresh **PostgreSQL 17+**, **MySQL 8.4+**, or **MariaDB 11.4+** database.
- **Go 1.27.5+** (only if building from source; prebuilt binaries have zero runtime dependencies).
- **Node.js 26** (only if editing and rebuilding the embedded Desk frontend in `admin/`).

---

## Option 1: Install Your First Local Site

### 1. Build (or inspect) the binary

```sh
# Build a static Linux binary (or omit GOOS/GOARCH for your local OS)
CGO_ENABLED=0 go build -trimpath -o ./pressprout ./cmd/pressprout

# Verify binary provenance, core schema version, and supported APIs
./pressprout version --sha256
```

### 2. Prepare database credentials outside the repository

Never put connection strings or passwords inside a repo or command-line argument. Write them to private files (`chmod 0600`):

```sh
mkdir -p /private/pressprout
chmod 0700 /private/pressprout

# Example PostgreSQL DSN
printf 'postgres://pressprout:strong-password@127.0.0.1:5432/pressprout?sslmode=disable' \
  > /private/pressprout/db.dsn

# Initial owner password (at least 15 characters)
printf 'correct-horse-battery-staple-2026' > /private/pressprout/owner.password
chmod 0600 /private/pressprout/db.dsn /private/pressprout/owner.password
```

Set the database environment variables:

```sh
export PRESSPROUT_DB_ENGINE=postgres      # postgres, mysql, or mariadb
export PRESSPROUT_DB_DSN_FILE=/private/pressprout/db.dsn
```

*(For MySQL/MariaDB, use a `go-sql-driver/mysql` DSN that names the database, e.g. `user:pass@tcp(127.0.0.1:3306)/pressprout?parseTime=true`.)*

### 3. Initialize the site and start serving

```sh
# Migrates the database, creates the site/host/default types, and creates the owner account
./pressprout site init \
  --username owner \
  --password-file /private/pressprout/owner.password

# Start serving public site, Publishing Desk (/admin/), and previews (/preview/)
./pressprout serve \
  --admin-origin public \
  --preview-origin public \
  --private-files-dir /private/pressprout/files \
  --themes-dir /private/pressprout/themes \
  --env local
```

> **Out-of-the-box background workers:** `pressprout serve` runs durable queue processing and scheduled tasks cleanly; for dedicated high-throughput background processing (scheduled publications, webhooks, mail, semantic search indexing), run `./pressprout worker` alongside `serve` — it automatically discovers the installed site ID from the database with zero extra flags.

### 4. Sign in and publish your first page

1. Open `http://localhost:8080/admin/` and sign in as `owner`.
2. Switch the **Interface language** if desired (30 languages built in).
3. Click **New article**, choose **Post** or **Page**, write content in the visual block editor, and click **Save draft**.
4. Expand **Publish**, choose a path (e.g. `/hello-world`), and click **Publish**.
5. Visit `http://localhost:8080/hello-world` — notice the logged-in **Admin Bar** at the top of the page!

![Pressprout Desk Overview Dashboard](../assets/screenshots/desk-overview.png)

---

## Option 2: Run the Bilingual Demo

Want to explore linked English (`en`) and Ukrainian (`uk`) content with custom repeatable fields immediately? Point `PRESSPROUT_DB_ENGINE` and `PRESSPROUT_DB_DSN_FILE` at a separate empty database and run:

```sh
go run ./cmd/pressprout migrate
go run ./cmd/pressprout check
go run ./cmd/pressprout demo --locale en
go run ./cmd/pressprout demo --locale uk

go run ./cmd/pressprout serve \
  --site-id 019ac000-0000-7000-8000-000000000001 \
  --host-id 019ac000-0000-7000-8000-000000000004 \
  --admin-origin public \
  --preview-origin public
```

Open:
- English page: `http://localhost:8080/resources/field-guide`
- Ukrainian edition: `http://localhost:8080/uk/resources/polovyi-dovidnyk`
- Healthcheck from a second terminal: `go run ./cmd/pressprout healthcheck` (probes `http://127.0.0.1:8081/readyz`)

---

## Option 3: Single-Container Production Setup

One static Linux binary (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`) runs on both glibc and musl containers (e.g. Alpine or distroless). Put `site init`, `worker`, and `serve` in your container entrypoint:

```sh
#!/bin/sh
set -e
pressprout site init --username owner --password-file /run/secrets/pressprout-owner
pressprout worker &
exec pressprout serve
```

Example `docker-compose.yml` snippet:

```yaml
services:
  pressprout:
    image: your-registry/pressprout:latest
    init: true # forwards SIGTERM cleanly to both serve and worker
    environment:
      PRESSPROUT_DB_ENGINE: postgres
      PRESSPROUT_DB_DSN_FILE: /run/secrets/pressprout-db-dsn
      PRESSPROUT_LISTEN: 0.0.0.0:8080
      PRESSPROUT_PUBLIC_ORIGIN: https://example.org
      PRESSPROUT_ADMIN_ORIGIN: public
      PRESSPROUT_PREVIEW_ORIGIN: public
      PRESSPROUT_PRIVATE_FILES_DIR: /var/lib/pressprout/private-files
      PRESSPROUT_THEMES_DIR: /var/lib/pressprout/themes
      PRESSPROUT_BACKUP_DIR: /var/lib/pressprout/backups
      PRESSPROUT_TRUSTED_PROXIES: private
      PRESSPROUT_ENV: production
    volumes:
      - pressprout_data:/var/lib/pressprout
    secrets:
      - pressprout-db-dsn
      - pressprout-owner
    healthcheck:
      test: ["CMD", "pressprout", "healthcheck"]
      interval: 30s
      timeout: 5s
      retries: 3
```

---

## Next Steps

- Design your site structure: [Site Layouts & Blueprints](site-layouts.md)
- Learn every Desk workflow: [Editorial & Publishing Guide](editorial-and-publishing.md)
- Connect Claude, VS Code, or Cursor to your site: [AI & Remote MCP Guide](ai-and-mcp.md)
- Harden for production: [Deployment & Operations](deployment-and-operations.md)
