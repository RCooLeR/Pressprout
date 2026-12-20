# Building a custom module

A Pressprout module adds trusted server behavior to a site-owned executable.
Start with a small registered handler, then add persistence or a Desk view when
the feature needs it. The public entry points are `github.com/RCooLeR/Pressprout/pkg/extension` and
`github.com/RCooLeR/Pressprout/pkg/host`. Packages under `internal/` are implementation details.

Use a normal content type for editorial data that already fits articles,
fields, translations and publication. A documentation library, for example,
does not need a new storage engine or a special runtime. A module is useful
when the site needs behavior beyond those native contracts.

## Keep the host and module separate

For a growing site, use this layout in its own repository:

```text
site/
  go.mod
  go.sum
  cmd/site/main.go
  modules/callout/
    module.json
    register.go
    render.go
    render_test.go
  themes/journal/           # editable theme source
  frontend/desk/            # optional deployment-owned Desk build
```

This is an organizational recommendation, not a required directory name. The
host imports the module's exported registration function and passes it to
`host.Run`. The module embeds its own manifest beside its implementation.
Keep application-specific policy here; independently useful libraries belong
in their own reusable package rather than depending on a site's executable.

The runnable [custom site example](../examples/site/README.md) deliberately
keeps all four files in `cmd/site` so the first build is easy to inspect. Copy
that example first. Move the registration and renderer into a separate Go
package as the feature grows; change the package declaration and export the
registration function together.

## Build one small handler

The example's manifest declares one package and one versioned block:

```json
{
  "id": "example.callout",
  "version": "1.0.0",
  "extension_api": "^1.0.0",
  "kind": "trusted-go",
  "dependencies": {"core.content": "^1.0.0"},
  "blocks": [{"id": "example.callout", "version": 1}]
}
```

Register the declaration and its actual handler together:

```go
//go:embed module.json
var moduleFiles embed.FS

func register(builder *extension.Builder) error {
    return builder.ModuleWithHandlers(moduleFiles, extension.Handlers{
        Renderers: map[string]extension.BlockRenderer{
            "example.callout": renderCallout,
        },
    })
}
```

This excerpt needs the `embed` and `github.com/RCooLeR/Pressprout/pkg/extension` imports. The
[complete source](../examples/site/cmd/site/register.go) also contains the
renderer: it checks cancellation, decodes the `text` attribute, rejects empty
text, and returns `extension.BlockOutput{Text: text}`. The host escapes the
result. A renderer does not return unrestricted HTML or receive a database
handle. A declared target, when supported by the block contract, is prepared
and authorized by the host.

Do not put registration in a Go `init` function. Pass the function explicitly
to the host, as the [example main](../examples/site/cmd/site/main.go) does:

```go
if err := host.Run(ctx, os.Args, os.Stdout, register); err != nil {
    fmt.Fprintln(os.Stderr, err)
    os.Exit(1)
}
```

The registry rejects a missing dependency, incompatible API requirement,
duplicate identity or missing handler before running a command. Declaring a
block renderer does not create an editor insertion control or populate an
article. Authoring, rendering and content validation are separate contracts.

## Compile and inspect the site

Follow the [independent build recipe](../examples/site/README.md) with the
toolchain declared by the selected core checkout. The current core module path
is `pressprout`; it is not a fetchable public Go module path. A local `replace`
points at the actual checkout, and `v0.0.0` in that recipe is only a placeholder.
Record the checkout revision and dirty state. Do not describe that replacement
as an immutable dependency download.

After building the example executable, these commands only inspect compiled
metadata and the executable:

```sh
./site module check
./site module list
./site version --sha256
```

Look for `valid: true`, `example.callout` in the module inventory and the
executable checksum. A manifest-and-migrations digest identifies the package
declarations and migration bytes. It does not hash every Go handler. Preserve
the executable checksum and source record as well, and publish a new module
version when behavior changes.

## Install, activate and update deliberately

Use a disposable local installation for the first lifecycle run. With that
installation's database configuration, run:

```sh
./site migrate
./site module enable --module example.callout
```

Migration registers the compiled package and applies its declared schema.
Enabling selects it for use; compilation alone does not enable it. Serve the
site and run workers with the compatible custom executable. There is no
runtime Go package upload or hot replacement of compiled code.

For an update, keep the durable module ID, increment the package version,
append any new migration steps, build and inspect the new executable, rehearse
the upgrade against a restored backup, then deploy the compatible server and
worker build. Existing activations survive a compatible package upgrade;
replacement advances their activation generation. The host checks live
authority before committing handler results.

Disable a module before removing it from a build:

```sh
./site module disable --module example.callout
```

Disabling preserves its registered package data, projections and delivery
history. It is not an uninstall or a database rollback. If an update introduces
a dependency that has never been enabled, disable the dependent package,
migrate the new build, enable the dependency, then enable the dependent. See
the [upgrade and recovery guide](upgrades-and-deployment.md) before changing a
real installation.

## Add only the extension contract you need

| Requirement | Current public contract |
| --- | --- |
| Compute a bounded result for an authorized published article | A declared action and `extension.Action` |
| Render a versioned custom block | A block declaration and `extension.BlockRenderer` |
| Maintain a projection after publication changes | A declared consumer and `extension.Consumer` |
| Manage module-owned records | Aggregate and management declarations with validators and commands |
| Keep module-owned records in step with an external feed | A job that declares `aggregates` and uses `JobInput.Aggregates` |
| Expose approved public module data | The explicit public aggregate presenter contract |
| Add a trusted Desk workflow | A deployment-owned admin bundle built with the private SDK |

The registry's `Handlers` type is the definitive list of registration surfaces.
Do not assume there is a general-purpose filter for every native request.
Permission declarations identify required authority; they never grant it to
the current user. Capabilities make service use reviewable but do not sandbox
trusted Go code, which runs with the host process's privileges.

Publication consumers receive committed events. Delivery is at least once and
not globally ordered. Keep consumer identities stable, deduplicate events and
use publication generations to avoid restoring stale output after withdrawal.
Do not send mail or call a payment provider from a pure renderer or a retryable
pre-commit computation. The
[event and projection contract](themes-and-modules.md#hooks-and-durable-events)
explains the native delivery behavior and the limits of external idempotency.

## Give module data its own migration history

A module with owned storage declares `module.storage` and a consecutive list
of migration IDs starting at `001-`. Embed both SQL engine families:

```text
modules/example/
  module.json
  migrations/
    001-records/
      postgres.sql
      mysql.sql
    002-description/
      postgres.sql
      mysql.sql
```

MySQL and MariaDB use `mysql.sql`. Address owned tables through the host's
`{{prefix}}` placeholder; do not choose a competing physical prefix. The
current runner supports a constrained set of operations, including creating
an owned table, adding a nullable column and importing legacy projection rows.
It does not accept arbitrary application migration scripts. Each step uses one
statement per engine family and must match the supported logical shape.

Never edit an applied step. Its recorded bytes are part of the migration
journal. Append a new step, test the supported engine families before release,
and retain the compatible executable and data backup for recovery. See the
[migration contract](themes-and-modules.md#compiled-module-migrations) and
[Resource Tools migrations](../internal/modules/resourcetools/migrations) for
the implemented formats.

## Update owned records from a job

Extension API 1.4.0 lets a durable job change the aggregates of its own
module, for example to copy an external feed into records that public
aggregate blocks present. List them on the job:

```json
{
  "extension_api": "^1.4.0",
  "capabilities": ["module.storage", "module.management", "jobs.enqueue", "jobs.schedule"],
  "aggregates": [{"id": "example.feed.queues", "version": 1, "table": "queues", "receipts": "queue_receipts"}],
  "jobs": [{"id": "example.feed.sync", "timeout_seconds": 50, "aggregates": ["example.feed.queues"]}],
  "schedules": [{"id": "example.feed.every-minute", "job": "example.feed.sync", "interval_seconds": 60}]
}
```

A job names one to eight aggregates, all declared by its own module; the
registry refuses any other name before a command runs. That job's handler
receives a writer in `JobInput.Aggregates`. Every other job receives nil.

```go
func syncQueue(ctx context.Context, in extension.JobInput) error {
    record := uuid.NewSHA1(feedNamespace, []byte("queue/1.1"))
    current, err := in.Aggregates.Read(ctx, "example.feed.queues", record)
    if err != nil {
        return err
    }
    // Fetch the feed, skip an unchanged record, build private and public JSON.
    _, err = in.Aggregates.Apply(ctx, extension.JobAggregateChange{
        Aggregate:       "example.feed.queues",
        RecordID:        record,
        RequestID:       uuid.NewSHA1(record, []byte(etag)),
        ExpectedVersion: current.Version,
        Change:          extension.AggregateChange{PrivateData: private, PublicData: public},
    })
    return err
}
```

The writer applies the same rules as a
[management command](module-management.md#storage-and-lifecycle-contract):

- `Read` returns the current record with its private data. An absent record
  has version 0; a purged identity returns `extension.ErrAggregatePurged`.
- `Apply` runs the aggregate's validator and the size limits (64 KiB private,
  16 KiB public, unambiguous JSON objects), then commits the next version and a
  metadata receipt in one transaction. `ExpectedVersion` 0 creates the record
  under the UUID the job chooses, so content can refer to a stable UUIDv5
  before the first run. A purge needs the current version and leaves a
  tombstone that is never reused.
- Jobs and operators share one version sequence. A stale `ExpectedVersion`
  returns `extension.ErrAggregateConflict`; read again in the next run.
- The receipt names the job ID as its command and `extension.JobActorID(job)`,
  a fixed UUIDv5 system identity, as its actor. Repeating a request ID with the
  same change returns the first receipt; another change under it returns
  `ErrAggregateConflict`. Derive request IDs from the content, so a retried run
  replays instead of adding a version.
- Each call rechecks that the module is enabled with the exact compiled package
  and that the run still holds its job lease. The first successful call pins
  the activation, so a disable and re-enable cycle refuses the run's later calls.
  Calls outside the declared aggregates, after a lost lease or after the
  handler returned get `extension.ErrAggregateRefused`. Do not keep the writer.

A job receives a context deadline of 1 through 3,600 seconds. Omitting
`timeout_seconds` or setting it to zero selects 60 seconds. A recurring module
schedule accepts `interval_seconds` from 60 through 2,147,483,647 on all
supported databases. Jobs hold none of the three-second hook slots that
renderers and presenters share.

A returned error fails the attempt. The queue retries it with backoff starting
at five seconds and allows five attempts by default. The recorded failure
keeps the names of the errors above and `extension.ErrInvalidInput`. Other
handler errors appear as a generic module failure without their text.
The scheduler skips the next interval while a run is queued, retrying or
still running.

Write only what changed. Pages with public aggregate views are `private,
no-store`, so a reader sees a committed change on the next request, but a
response prepared before the change fails its freshness recheck with a
transient 503. What counts as approved is the module's own rule: the public
data a job writes must already hold what the presenter returns, including the
approved revision and the source version (`current.Version+1`). See
[public aggregate views](public-aggregate-views.md#feed-a-view-from-a-job).

## Build a Desk view with the SDK

Use [Trusted admin extensions](admin-extensions.md) for the full copyable build
and embedding recipe. The sequence matters:

1. Produce the private `pressprout-admin` SDK tarball from the core admin build.
2. Generate module metadata with `host.DescribeAdminModules`, registering the
   same modules as the final host.
3. Build the independent frontend with `pressprout-admin/build` and exact
   installed React peers. Keep one React instance.
4. Embed the validated output, load it with `host.LoadAdminBundle`, and pass
   it to `host.RunWithOptions` alongside the same module registrations.

Use a separate metadata command so it can run before the final host embeds
assets. Build into an empty output directory. The bundle checks names,
ownership, allowed emitted imports, file inventory and hashes. They establish
integrity, not the safety of arbitrary JavaScript. Extension code runs with
the signed-in operator's browser privileges.

Views are entries under Tools unless the extension declares a `section`: a
title, one of the desk's own icon names and an order. Then its views form a
top-level menu section of their own, in declared order, as Analytics does with
its pages ([Desk menu placement](admin-extensions.md#desk-menu-placement)).
Either way a view renders in the desk's normal page frame under its title.

The current widgets support controlled text and boolean values inside module
views. They do not attach custom controls to native content field definitions.
Honor the supplied accessible IDs, readonly and access states, locale and RTL
direction. Use the scoped module client and exact operation IDs. Let the host
check current actor, site, package and activation generation on every call.

Handle conflicts without silently resubmitting a mutation. The SDK can retain
bounded drafts in tab memory; a reload or closed tab loses them. It is not a
server autosave. The existing commerce inspector demonstrates the SDK, but
using it as a reference does not require adding commerce to a site.

## Verify the feature you ship

Start with handler tests for valid input, rejected input, cancellation and the
stored versions you support. Run the narrow independent-host example check
when changing registration or public Go contracts. Exercise your actual Desk
view with keyboard navigation, readonly access, a stale version, session loss
and RTL. For a storage change, test its engine-specific migration and recovery
path. For a release, follow the wider checks in the project release workflow.

Keep source, lockfiles, manifests, migration history and build output
identifiable. A passing renderer test proves neither an accessible editor nor
a recoverable installation. Document the complete user workflow alongside the
handler contract.
