# Quickstart Guide

Get Pressprout running locally or with Docker Compose. One static Go binary includes the public server, the Publishing Desk UI, the background worker, Remote MCP, Aegrail Gate, and embedded SQL migrations.

---

## Prerequisites

- **Database**: One fresh **PostgreSQL 17+**, **MySQL 8.4+**, or **MariaDB 11.4+** database.
- **Go 1.27.5+** to build from source. Backups and restores use external database tools.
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

Run `./pressprout worker` in a second terminal with the same database environment. It discovers the installed site automatically. `serve` processes durable jobs, but scheduled publishing and outbox delivery require `worker`. Web readiness can stay green when the worker is down.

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

## Option 3: Production with Docker Compose

[Package the Linux executable and build an image](../build-provenance.md#package-the-stock-linux-executable) from the same revision for both services, with `pressprout` on its PATH. Set `PRESSPROUT_IMAGE` to that image reference. Supply a database DSN reachable from both containers and make the data volume writable by the image user. Put the web service behind an HTTPS reverse proxy on the Compose network.

```yaml
services:
  web:
    image: &image ${PRESSPROUT_IMAGE:?set PRESSPROUT_IMAGE}
    entrypoint: ["pressprout"]
    command: ["serve"]
    restart: unless-stopped
    environment:
      <<: &database
        PRESSPROUT_DB_ENGINE: postgres
        PRESSPROUT_DB_DSN_FILE: /run/secrets/pressprout-db-dsn
      PRESSPROUT_LISTEN: 0.0.0.0:8080
      PRESSPROUT_PUBLIC_ORIGIN: https://example.org
      PRESSPROUT_ADMIN_ORIGIN: public
      PRESSPROUT_PREVIEW_ORIGIN: public
      PRESSPROUT_PRIVATE_FILES_DIR: /var/lib/pressprout/private-files
      PRESSPROUT_THEMES_DIR: /var/lib/pressprout/themes
      PRESSPROUT_BACKUP_DIR: /var/lib/pressprout/backups
      PRESSPROUT_IMPORT_DIR: /var/lib/pressprout/imports
      PRESSPROUT_TRUSTED_PROXIES: private
      PRESSPROUT_ENV: production
    volumes:
      - pressprout_data:/var/lib/pressprout
    secrets:
      - pressprout-db-dsn
    healthcheck:
      test: ["CMD", "pressprout", "healthcheck"]
      interval: 30s
      timeout: 5s
      retries: 3
  worker:
    image: *image
    entrypoint: ["pressprout"]
    command: ["worker"]
    restart: unless-stopped
    environment: *database
    secrets: [pressprout-db-dsn]
    healthcheck:
      disable: true
  install:
    profiles: [setup]
    image: *image
    entrypoint: ["pressprout"]
    command: ["site", "init", "--username", "owner", "--password-file", "/run/secrets/pressprout-owner"]
    environment: *database
    secrets: [pressprout-db-dsn, pressprout-owner]
volumes:
  pressprout_data:
secrets:
  pressprout-db-dsn:
    file: /private/pressprout/db.dsn
  pressprout-owner:
    file: /private/pressprout/owner.password
```

Initialize the fresh database once, then start both services.

```sh
docker compose run --rm install && docker compose up -d web worker
```

Monitor worker exits and publication delays separately from the web health check. In staging, schedule a test article and terminate the worker process after startup. Confirm Compose restarts it independently, the web process stays up and the article publishes when due.

---

## Next Steps

- Design your site structure: [Site Layouts & Blueprints](site-layouts.md)
- Learn every Desk workflow: [Editorial & Publishing Guide](editorial-and-publishing.md)
- Connect Claude, VS Code, or Cursor to your site: [AI & Remote MCP Guide](ai-and-mcp.md)
- Harden for production: [Deployment & Operations](deployment-and-operations.md)
