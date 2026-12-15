# Custom Go Modules Guide

Pressprout supports two clean extension tiers so you never have to choose between safety and raw power:

1. **Declarative packages**: Content type schemas (`schema.json`), themes, and reusable patterns — validated data only, installable at runtime without compiling code.
2. **Compiled Go modules (`pkg/extension` `1.4.0`)**: Full-power Go packages compiled into your own site executable via `pkg/host`. Modules declare explicit capabilities and can register **SQL migrations**, **projections**, **public aggregate views**, **custom article blocks**, **form actions**, **management APIs**, **trusted Desk admin extensions**, **durable background jobs** (optionally exposed directly to **Remote MCP**!), and **recurring schedules**.

---

## 1. Scaffold a Module in One Command

Generate a ready-to-compile Go module skeleton with tests:

```sh
pressprout module scaffold \
  --id acme.newsletter \
  --output ./modules/newsletter
```

This creates:

```text
modules/newsletter/
├── manifest.json          # Declares module ID, version, extension_api ("^1.3.0"), capabilities, jobs & schedules
├── module.go              # Register(b *extension.Builder) wiring handlers, migrations, blocks, jobs & schedules
├── migrations/
│   ├── postgres/
│   ├── mysql/
│   └── mariadb/
└── module_test.go         # Contract test verifying manifest & registry compilation
```

> **Naming rule:** Built-in module IDs are single segments (`forms`, `agents`). Compiled module IDs always use a dot (`vendor.name`, e.g. `acme.newsletter`, `pressprout.commerce`).

---

## 2. Capabilities & `pkg/extension` `1.4.0` Primitives

Every compiled module must explicitly list every capability it uses in its `Manifest` so operators reviewing a custom host build know exactly what the module can do:

| Capability / Primitive | Purpose |
| --- | --- |
| **Migrations** (`migrations/`) | Versioned `.up.sql`/`.down.sql` tables owned by the module, tracked in the module's own migration history table across Postgres/MySQL/MariaDB. |
| **Blocks (`BlockSpec`)** | Custom structured blocks rendered cleanly inside articles alongside native prose, validated on save and rendered in Go templates. |
| **Form Actions (`ActionSpec`)** | Server-side handlers invoked when a visitor submits a public form (e.g. create a CRM lead, issue a quote, trigger a custom job). |
| **Projections (`ProjectionSpec`)** | React durably to committed publication/outbox events to maintain module-owned read models. |
| **Public Aggregates (`PublicAggregateSpec`)** | Expose bounded, cache-aware read queries to themes and the Public Content API. |
| **Management APIs (`ManagementSpec`)** | Capability-checked Desk/REST endpoints for managing module-owned resources (e.g. orders, quotes, subscribers). |
| **Admin Extensions (`AdminSpec`)** | Mount trusted React screens inside the Desk sidebar using `@rcooler/react-admin` and `admin/sdk-package`. |
| **Durable Jobs (`JobSpec` + `jobs.enqueue`)** | Background work stored in `background_jobs` with named queues, exponential retries (up to 25 attempts), timeouts (up to 3600s), and optional **`MCPExpose: true`** to auto-bridge the job as a Remote MCP tool! Since `1.4.0` a job that lists `Aggregates` of its own module can change them through `JobInput.Aggregates` ([job writer rules](../module-development.md#update-owned-records-from-a-job)). |
| **Recurring Schedules (`ScheduleSpec` + `jobs.schedule`)** | Interval-based recurring tasks (minimum 60s) executed automatically by `pressprout worker` and visible in **Tools › Queue › Schedules**. |

---

## 3. Complete Go Module Example (Jobs, Schedules & MCP Bridge)

Here is a compact compiled module registering a durable background job (also exposed to AI agents via Remote MCP!) and an hourly recurring schedule:

```go
package newsletter

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const ModuleID = "acme.newsletter"

func Register(b *extension.Builder) error {
	manifest := extension.Manifest{
		ID:           ModuleID,
		Version:      "1.0.0",
		ExtensionAPI: "^1.3.0",
		Capabilities: []string{
			extension.JobsEnqueue,
			extension.JobsSchedule,
		},
		Jobs: []extension.JobSpec{
			{
				ID:             ModuleID + ".send_digest",
				Queue:          "default",
				MaxAttempts:    5,
				TimeoutSeconds: 120,
				MCPExpose:      true, // Exposed in Remote MCP as module_acme_newsletter_send_digest.
				Description:    "Compile and enqueue the weekly subscriber digest for a locale.",
			},
		},
		Schedules: []extension.ScheduleSpec{
			{
				ID:              ModuleID + ".hourly_sync",
				Job:             ModuleID + ".send_digest",
				Queue:           "bulk",
				IntervalSeconds: 3600,
			},
		},
	}

	return b.Register(extension.Module{
		Manifest: manifest,
		JobHandlers: map[string]extension.JobHandler{
			ModuleID + ".send_digest": handleSendDigest,
		},
	})
}

type digestPayload struct {
	Locale string `json:"locale"`
	DryRun bool   `json:"dry_run,omitempty"`
}

func handleSendDigest(ctx context.Context, in extension.JobInput) error {
	var p digestPayload
	if len(in.Payload) > 0 {
		if err := json.Unmarshal(in.Payload, &p); err != nil {
			return fmt.Errorf("invalid digest payload: %w", err)
		}
	}
	if p.Locale == "" {
		p.Locale = "en"
	}
	// Perform idempotent work using ctx, in.SiteID, in.JobID, and in.Attempt.
	return nil
}
```

### How the Compiled Module MCP Bridge Works
When a `JobSpec` sets `MCPExpose: true`:
- Remote MCP advertises one tool per job, named `module_<job_id>` with dots and hyphens turned into underscores (`acme.newsletter.send_digest` becomes `module_acme_newsletter_send_digest`), to agent connections with a site-wide `settings` grant while the owning module is enabled. There is no separate listing tool: the jobs appear in `tools/list`.
- Invoking the tool validates the optional JSON object `payload` (and optional `unique_key`) and enqueues a durable job into `background_jobs`, returning the job immediately — fully observable in **Tools › Queue** and **Tools › Audit log**.

---

## 4. Build Your Custom Host Executable (`pkg/host`)

Create a tiny `cmd/site/main.go` in your own repository that imports `github.com/RCooLeR/Pressprout/pkg/host` and registers your modules:

```go
package main

import (
	"context"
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

Build and verify provenance:

```sh
CGO_ENABLED=0 go build -trimpath -o ./mysite ./cmd/site
./mysite version --sha256
```

`version` records your site's Git revision alongside the exact `core_module` and `kit_module` versions.

---

## 5. Module Lifecycle Commands

```sh
# Apply core + compiled module SQL migrations
./mysite migrate

# Inspect registered modules and activation status
./mysite module list

# Enable or disable a compiled module for a site
./mysite module enable --id acme.newsletter
./mysite module disable --id acme.newsletter
```

For full reference examples, inspect:
- [`examples/site/`](../../examples/site/README.md) — independent custom host registering a custom block module
- [`examples/commerce-site/`](../../examples/commerce-site/main.go) — custom host wiring the bundled `modules/commerce/catalog` module
- Deep protocol specs: [module-development.md](../module-development.md), [module-management.md](../module-management.md), [admin-extensions.md](../admin-extensions.md), [public-aggregate-views.md](../public-aggregate-views.md)
