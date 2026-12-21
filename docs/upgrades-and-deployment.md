# Upgrades, deployment and recovery

Deploy a reviewed, immutable executable with its exact compiled modules, prepared
theme packages and deployment configuration. Run migrations explicitly during a
maintenance window. The server and workers require the binary's exact core schema;
mixed-version rolling application/database upgrades are not supported.

The core schema starts from one baseline, migration 000317. `migrate` on an empty
database applies it and every later migration. A database at 317 or later takes only the
migrations after its version. A database below 317 is refused: "core migration version N predates the schema baseline 317; create a new
database and restore content into it". There are no deployed sites, so no upgrade
path from an older schema exists. The procedure below applies to releases that follow
the baseline. See [Schema baseline](storage.md#schema-baseline).

## Inspect the candidate before changing the installation

Keep the currently running binary and its source identity. Run the **candidate**
executable's offline identity command, then its read-only upgrade inspection:

```sh
/path/to/candidate/pressprout version --sha256
/path/to/candidate/pressprout --engine postgres --dsn-file /private/runtime.dsn upgrade plan --sha256
```

Use `mysql` or `mariadb` for those engines and the real private DSN-file path. The
inspection uses runtime database credentials. It issues SELECT/catalog reads and
does not initialize a journal, register a module, repair a migration, activate a
theme, change maintenance state or contact a provider. It has a 30-second database
deadline; `--timeout` accepts a positive duration up to five minutes.

The JSON report identifies the candidate, observed engine/server version, core
journal, pending embedded SQL with per-script SHA-256, compiled module packages,
installed module generations and pending/resumable module steps. Module digests
identify the SDK's registered manifest/history contract, not all handler code;
the executable checksum identifies the full candidate. See
[build provenance](build-provenance.md).

| Report result | Meaning and next action |
| --- | --- |
| `review_required` | Inspection completed. Review the inventory and rehearse the change; this is not deployment approval. |
| `blocked` | The report names a dirty/newer/invalid core journal, a database older than the schema baseline (`database_older_than_baseline`), an incompatible module identity, unavailable migration history/shape, or an enabled-module dependency problem. Resolve it before migration. The command also exits unsuccessfully. |
| Core `schema_current` | Core SQL is at the candidate's version. Data backfills, content integrity and operating readiness still require their normal checks. |
| Core `migration_required` | The report lists pending SQL. `migrate` also runs Go data upgrades that are not represented by that list. |
| Core `uninitialized` | The journal is absent. This does not prove that the database is empty or safe to initialize. |
| Module `retained_disabled` | A disabled package is absent from the candidate; its database state remains retained. This is not a purge instruction. |

New packages are registered disabled by the ordinary migration workflow;
activation remains separate. An interrupted module step is
marked `resume` only when its retained history/catalog agrees with the candidate.
An unexplained history change is a blocker, not a suggestion to reset its journal.

Inspection takes no migration lock and is a point-in-time advisory observation.
Repeat it after freezing writers. The actual migrator checks state again under
its own locks. The report does not check content/data backfills, theme closure,
backup validity, external effects, traffic draining or release authenticity.
Neither an empty SQL list nor a successful exit proves that a deployment is safe.

Explicit and automatic migration compare the installed modules with the candidate
before advancing a supported core schema. If a required module is missing, restore
it to the build and repeat `upgrade plan`. The comparison does not replace the
full plan or the locked checks during registration. The migration command accepts
only named flags. Use `upgrade plan` for a read-only inspection.

## Supported operating baseline

| Layer | Baseline |
| --- | --- |
| Build | The Go version in `go.mod`; Node 26 with exact npm lockfiles when rebuilding Desk or frontend examples. |
| Primary SQL | PostgreSQL 17+, MySQL 8.4+, or MariaDB 11.4+; select the actual family explicitly. |
| Contract matrix | Floor lines PostgreSQL 17 / MySQL 8.4 / MariaDB 11.4 and current harness lines PostgreSQL 19 / MySQL 9.7 / MariaDB 12.3. Runtime minimum acceptance does not certify every future release. |
| Binary | One matching core/module artifact across serving processes and workers. A pure-Go Linux build can run on the selected architecture's glibc or musl system. |
| Persistent state | SQL, private media/objects, exact installed theme closure, and separately protected deployment secrets/configuration. |
| Native backups | Server-family-compatible dump/restore tools on a trusted operator PATH. Restore to the same engine family. |

The matrix is implemented in `scripts/test-storage.ps1`; record the exact image
digest and reported server patch version for release evidence. Optional vector
backends and external services have their own compatibility requirements. A
minimum SQL version alone does not establish that those integrations are ready.

## Rehearse and deploy

1. **Resolve artifacts.** Record the candidate executable checksum, core/kit/site
   source identities, compiled module inventory, frontend lockfiles, exact theme
   packages/parents, deployment configuration references and toolchain. Verify the
   artifact's trusted origin separately; a hash is not a signature.
2. **Recover a staging copy.** With the old matching binary, restore a consistent
   production-like backup into a disposable isolated database and new asset roots.
   Verify it and keep outbound providers and inbound integrations disconnected.
   Account for mail/image operations quarantined by restore. Only finish restore
   maintenance after that review, while the fixture remains isolated.
3. **Rehearse the upgrade.** Run candidate `upgrade plan`, `migrate`, `check` and
   `verify` there. Confirm selected drafts and publications, native language
   links, roles, themes, media and queues survived. Exercise the documented
   recovery path and record elapsed time and resource requirements. The automated
   [previous-release rehearsal](upgrades-and-deployment.md#rehearse-and-deploy) returns
   after the first release that follows the baseline; it will need designated
   exact artifacts.
4. **Freeze production writers.** Put the reverse proxy/orchestrator into its
   maintenance workflow, drain traffic, stop every serving process, worker,
   scheduler and indexer, and prevent concurrent CLI imports, theme installs,
   file reclamation or migrations. The CLI does not put an ordinary live site
   into maintenance automatically. Wait for shutdown and inspect uncertain
   external operations; process termination does not cancel a provider action.
5. **Take the recovery point.** Use the still-matching old binary's `backup` with
   the actual private-file and installed-theme roots. Retain that binary and its
   deployment configuration/secrets separately. Verify the completed bundle and
   its recovery procedure before proceeding. Keep writers stopped throughout.
6. **Apply the candidate.** Run its `upgrade plan` again, then `migrate` with
   schema-management credentials. Run `check` with runtime credentials and
   `verify` against the exact files/theme roots. Do not change the database family
   as part of this procedure. Do not bypass a dirty core journal. Follow any
   explicit resumable data-rebuild instructions.
7. **Start and validate.** Start the matching application and worker artifacts
   with the intended origins, storage roots and secret references. Probe readiness
   and exercise public routes, sign-in, draft save, preview, publication, language
   links, permissions and media. Review queued/unknown work and disabled modules.
   Return traffic only after the release-specific checks pass. Keep the previous
   recovery point and the resulting artifact inventory.

The core commands for steps 5 and 6 use separately selected old/new executables:

```sh
/path/to/current/pressprout backup --output /backups/site-before-upgrade --private-files-dir /srv/site/private --themes-dir /srv/site/themes
/path/to/candidate/pressprout migrate
/path/to/candidate/pressprout check
/path/to/candidate/pressprout verify --site-id "$SITE_ID" --private-files-dir /srv/site/private --themes-dir /srv/site/themes
```

These examples assume the appropriate `PRESSPROUT_DB_ENGINE` and
`PRESSPROUT_DB_DSN_FILE` are set for each operation. For `verify`, assign the site
UUID to the unexported shell variable `SITE_ID`. On sites created with `site init`,
get that UUID from `site show` and leave `PRESSPROUT_SITE_ID` and
`PRESSPROUT_HOST_ID` unset so `serve` can use the installation receipt.
Use the schema-management DSN only for migration. Manually
configured installations also need `--site-id` on `backup`. Choose a new backup
directory whose parent exists and which is outside both asset roots.

If the core journal is dirty, keep writers stopped and verify the backup, failed
step and actual schema before retrying. Only after confirming replay is safe,
run `pressprout migrate` explicitly. PostgreSQL retries the dirty step in a
transaction. MySQL and MariaDB retry single-statement steps after the baseline
and refuse a dirty baseline. Restore a verified backup if the schema is uncertain.

PostgreSQL waits up to 30 seconds for each core migration or provisioning lock.
The `--statement-timeout` flag separately limits each core SQL migration. If a
lock wait expires, check for another active upgrade before retrying. Earlier
phases may already have committed.

Ordinary startup (`site init`, `serve`, `worker`) applies pending core and compiled module migrations automatically by default (`--auto-migrate=true`, serialized on the database migration lock; dirty journals, pre-baseline databases and schemas ahead of the binary are still refused). For deployments that enforce a separate schema-management DSN or manual migration gate, set `--auto-migrate=false` (`PRESSPROUT_AUTO_MIGRATE=false`) and run `pressprout migrate` explicitly. Ordinary startup does not run a release deployment, import release docs, seed content or activate a theme. The separate `site init` command initializes a new installation. Developer `--theme-source`/`--watch-theme` previews are not a production update mechanism. Rebuild and restart a custom Go host when its trusted executable modules change.

Reserve an offline migration window for the `search-keywords-v3` rebuild on existing sites. It refreshes the keyword index of selected drafts and live editions even if the earlier excerpt upgrade is complete. If interrupted, run `migrate` again with the same database. The checkpoint preserves completed batches. Wait for the upgrade to finish before starting writers.

## Readiness and recovery

The operations listener is separate from public routing. `/healthz` says that the
HTTP process is responding. `/readyz` performs the configured readiness checks
with a two-second deadline and returns 503 when they fail. `healthcheck` probes
readiness. Neither endpoint proves provider delivery, a completed backup or
full-content integrity. Keep the operations listener on the intended private
interface. HTTP shutdown allows a bounded drain, currently ten seconds; configure
the supervisor's termination allowance accordingly.

Theme rollback selects a previous installed package/generation; it does not
reverse schema changes. Returning to an old binary after a core migration is not
a database rollback. Use the tested pre-update backup and matching old binary on
an empty database/new asset roots, then verify and reconcile external operations
before releasing restore maintenance. Reopening the old database while another
copy is sending jobs can duplicate effects.

Check the recovery point before using the new features. Reversing migration
368 drops the retained original publication dates. Migration 370 refuses to
reverse while any download version binding is archived. Migrations 371 and 372
refuse to reverse once a reassigned review or redirect audit details would be
lost. Keep those records intact and use the verified pre-update backup if a
downgrade is blocked.

Native restore invalidates copied sessions and holds uncertain mail. An API
acceptance receipt does not establish delivery, and a restore cannot undo a mail
or payment already accepted externally. Resolve those operations against their
provider records. See [backup and restore](guides/deployment-and-operations.md#consistent-backups--verified-restore)
for the exact commands and the current retained-state checks.
