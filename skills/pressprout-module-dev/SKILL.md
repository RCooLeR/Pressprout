---
name: pressprout-module-dev
description: >-
  Build custom Pressprout modules (declarative packages or compiled trusted-go
  modules using pkg/extension 1.3.0) and custom host binaries via pkg/host. Use
  when authoring module.json, embedded SQL migrations across Postgres/MySQL/
  MariaDB, custom article blocks, consumers/projections, public aggregates,
  management APIs, durable background jobs (with MCPExpose: true), recurring
  schedules, or wiring a custom Pressprout binary. Don't use for runtime
  html/template theme work or live-site MCP content operations.
---

# Pressprout Module Development

Pressprout splits extensibility into two tiers:
1. **Declarative packages** (content type schemas, themes, reusable patterns):
   runtime-validated data, no Go compilation needed.
2. **Compiled Go modules (`pkg/extension` `1.3.0`)**: trusted Go packages
   compiled into a custom site executable via `pkg/host`.

Read [references/extension-api-1-3.md](./references/extension-api-1-3.md) for
the exact `module.json` schema, capability strings, `Handlers` struct,
migration DDL rules, and job/schedule bounds verified against `pkg/extension/`.

## 1. Scaffold & Naming Rules

```sh
pressprout module scaffold --id acme.newsletter --dir ./modules/newsletter
```

Critical naming & manifest rules:
- **Compiled module IDs MUST contain a dot** (`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`,
  max 48 chars, never starting with `core.`). Single-segment IDs are reserved for
  Pressprout's 19 built-in modules.
- **Manifest filename is `module.json`** (max 64 KiB, embedded via `//go:embed`
  into an `fs.FS`, parsed with `RejectUnknownMembers(true)`).
- Required manifest fields: `id`, `version` (`major.minor.patch`),
  `extension_api` (e.g. `"^1.3.0"`), `kind: "trusted-go"`.
- Every declared action, consumer, block, aggregate, management command, job,
  and schedule ID MUST start with `<module.id>.` and bind 1:1 to a Go handler
  in `extension.Handlers`.

## 2. Registration Pattern (`embed.FS` + `ModuleWithHandlers`)

Pressprout registers compiled modules by passing an embedded `fs.FS` containing
`module.json` (and any `migrations/` files) to `builder.ModuleWithHandlers`:

```go
package newsletter

import (
	"context"
	"embed"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

//go:embed module.json
var moduleFiles embed.FS

func Register(b *extension.Builder) error {
	return b.ModuleWithHandlers(moduleFiles, extension.Handlers{
		Jobs: map[string]extension.JobHandler{
			"acme.newsletter.send_digest": handleSendDigest,
		},
	})
}

func handleSendDigest(ctx context.Context, in extension.JobInput) error {
	// Idempotent work using ctx, in.SiteID, in.JobID, in.Attempt, in.Payload.
	return nil
}
```

## 3. Capabilities & API Version Floors

Declare every required capability explicitly in `module.json` `"capabilities"`:

| Capability | Minimum `extension_api` | Enables |
| --- | --- | --- |
| `content.read-published` | `1.0.0` | Reading published content in actions |
| `audit.record` | `1.0.0` | Writing audit records (required by actions alongside `content.read-published`) |
| `module.storage` | `1.0.0` | Module-owned embedded SQL migrations (up to 32 steps) |
| `module.management` | `1.1.0` | Management commands & aggregates (`permission: "site.operate"`) |
| `module.public-aggregate` | `1.2.0` | Bounded public read aggregates for themes & Public Content API |
| `jobs.enqueue` | `1.3.0` | Durable background `jobs` (up to 32 per module) |
| `jobs.schedule` | `1.3.0` | Recurring `schedules` (up to 16 per module, min 60s interval) |

## 4. Durable Jobs, Schedules & Remote MCP Bridge (`1.3.0`)

- Declare jobs in `module.json` `"jobs"` and bind each to `Handlers.Jobs`.
  Bounds: `max_attempts` `0..25`, `timeout_seconds` `0..3600`, `queue` matching
  `^[a-z][a-z0-9_-]{0,63}$`.
- **Expose a module job to AI agents**: set `"mcp_expose": true` and a clear
  `"description"` on the `JobSpec`. When the module is enabled on a site, Remote
  MCP advertises the tool `module_<job_id>` (dots and hyphens become
  underscores) to agent connections with a site-wide `settings` grant, validates
  the optional JSON object `payload`, enqueues into `background_jobs`, and
  returns the job.
- Declare recurring schedules in `module.json` `"schedules"` pointing to a
  declared job ID (`interval_seconds >= 60`); `pressprout worker` executes them
  automatically and surfaces them in **Tools › Queue › Schedules**.

## 5. Module SQL Migrations (3-Engine Contract)

- Every module migration step is upgrade-only and pins **both** database
  families together under `migrations/<step>/postgres.sql` and
  `migrations/<step>/mysql.sql` (MariaDB executes `mysql.sql`).
- Step IDs must be consecutive starting at `001`: `001-create-subscribers`,
  `002-add-locale`, etc.
- Prefix EVERY module table and constraint name with `{{prefix}}` (the host
  expands it via `extension.ModuleStoragePrefix(moduleID)` to
  `m_<24-hex-chars>_` so tables never collide with core or other modules).
- Keep DDL within the validated subset (`CREATE TABLE IF NOT EXISTS`,
  `ALTER TABLE ... ADD COLUMN`, constrained `INSERT ... SELECT` from
  `module_projections`).

## 6. Wiring a Custom Host Binary (`pkg/host`)

Create `cmd/site/main.go` calling `host.Run(ctx, os.Args, os.Stdout, register)`:

```go
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/RCooLeR/Pressprout/pkg/host"
	"example.com/mysite/modules/newsletter"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := host.Run(ctx, os.Args, os.Stdout, newsletter.Register); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Build, migrate, and verify:
```sh
go test ./...
CGO_ENABLED=0 go build -trimpath -o ./mysite ./cmd/site
./mysite version --sha256
./mysite migrate
./mysite module list
./mysite module enable --id acme.newsletter
```
*(Remember: building against private `github.com/RCooLeR/AegrailGate` requires
`GOPRIVATE=github.com/RCooLeR/AegrailGate` or a staged `replace` directive in
`go.mod`.)*
