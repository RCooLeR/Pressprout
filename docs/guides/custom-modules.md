# Custom Go Modules Guide

Pressprout supports two clean extension tiers so you never have to choose between safety and raw power:

1. **Declarative packages**: Content type schemas (`schema.json`), themes, and reusable patterns — validated data only, installable at runtime without compiling code.
2. **Compiled Go modules (`pkg/extension` `1.4.0`)**: Full-power Go packages compiled into your own site executable via `pkg/host`. Modules declare explicit capabilities and can register **SQL migrations**, **projections**, **public aggregate views**, **custom article blocks**, **form actions**, **management APIs**, **trusted Desk admin extensions**, **durable background jobs** (optionally exposed directly to **Remote MCP**!), and **recurring schedules**.

---

## 1. Scaffold a Module in One Command

From the root of a Pressprout checkout, generate the starter files.

```sh
pressprout module scaffold \
  --id acme.newsletter \
  --output ./modules/newsletter
```

This creates:

```text
modules/newsletter/
├── module.json            # Manifest, capabilities, job and hourly schedule
├── module.go              # Embedded manifest, Register function and starter job handler
└── README.md              # Build and activation steps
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
| **Projections (`ConsumerSpec`)** | React durably to committed publication/outbox events to maintain module-owned read models. |
| **Public Aggregates (`PublicAggregateBinding`)** | Expose bounded, cache-aware read queries to themes and the Public Content API. |
| **Management APIs (`ManagementSpec`)** | Capability-checked Desk/REST endpoints for managing module-owned resources (e.g. orders, quotes, subscribers). |
| **Admin Extensions (`AdminModuleBinding`)** | Mount trusted React screens inside the Desk sidebar using `@rcooler/react-admin` and `admin/sdk-package`. |
| **Durable Jobs (`JobSpec` + `jobs.enqueue`)** | Background work stored in `background_jobs` with named queues, exponential retries (up to 25 attempts), timeouts (up to 3600s), and optional **`MCPExpose: true`** to auto-bridge the job as a Remote MCP tool! Since `1.4.0` a job that lists `Aggregates` of its own module can change them through `JobInput.Aggregates` ([job writer rules](../module-development.md#update-owned-records-from-a-job)). |
| **Recurring Schedules (`ScheduleSpec` + `jobs.schedule`)** | Interval-based recurring tasks (minimum 60s) executed automatically by `pressprout worker` and visible in **Tools › Queue › Schedules**. |

---

## 3. Register the newsletter job and schedule

Work from the root of your Pressprout checkout. Keep the generated package, imports, embedded `module.json` and `handleSync` function in `modules/newsletter/module.go`. The starter handler logs each run. You can run this example without connecting to a mail service.

In `module.json`, replace both occurrences of `acme.newsletter.sync` with `acme.newsletter.send-digest`. Change the schedule ID from `acme.newsletter.hourly` to `acme.newsletter.hourly-sync`. The job and schedule IDs use hyphens. Leave the generated queues, interval and capabilities in place.

Update the registration function in `module.go` to match the job ID.

```go
func Register(b *extension.Builder) error {
    return b.ModuleWithHandlers(files, extension.Handlers{
        Jobs: map[string]extension.JobHandler{
            "acme.newsletter.send-digest": handleSync,
        },
    })
}
```

The schedule refers to the job by ID and needs no separate Go handler. To expose this job to Remote MCP, add `"mcp_expose": true` to the job object in the manifest. Review the grants before enabling it.

## 4. Build your host executable

Create `cmd/mysite/main.go` in the same checkout.

```go
package main

import (
    "context"
    "fmt"
    "os"
    "os/signal"
    "syscall"

    "github.com/RCooLeR/Pressprout/modules/newsletter"
    "github.com/RCooLeR/Pressprout/pkg/host"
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

```sh
go build -o mysite ./cmd/mysite
./mysite module check
./mysite module list
```

The check validates the compiled registrations. The list includes `acme.newsletter` on every installation using this executable.

To customize public SEO text, the existing Schema.org WebPage or sitemap modification dates, pass your module registrations in `host.Options.Modules` and call [`host.RunWithMetadata`](../publishing.md#custom-host-page-metadata). The [schedule example](../../examples/schedulemetadata/schedules.go) shows how to refresh cached HTML on a data change and at local midnight. To print whole pages or answer addresses of your own, use [`host.RunWithHooks`](../publishing.md#pages-printed-by-the-sites-own-code).

## 5. Activate the module per installation

Select the intended database in your installation environment, back it up and run the custom executable.

```sh
./mysite migrate
./mysite module enable --module acme.newsletter
./mysite module status
```

Use this executable for the web server and worker. Repeat the migration for each installation and enable the module wherever you want the schedule to run. Compare `module status` in each environment to confirm activation. To stop this module while keeping its data, run the following in that installation.

```sh
./mysite module disable --module acme.newsletter
./mysite module status
```

For full reference examples, inspect:
- [`examples/site/`](../../examples/site/README.md) — independent custom host registering a custom block module
- [`examples/commerce-site/`](../../examples/commerce-site/main.go) — custom host wiring the bundled `modules/commerce/catalog` module
- Deep protocol specs: [module-development.md](../module-development.md), [module-management.md](../module-management.md), [admin-extensions.md](../admin-extensions.md), [public-aggregate-views.md](../public-aggregate-views.md)
