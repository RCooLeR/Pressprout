# Owned module management

This page covers compiled modules, whose IDs have a dot. The switchable features of the executable itself are [built-in modules](themes-and-modules.md#built-in-modules).

Extension API 1.1 adds private, operator-managed module aggregates. A compiled module declares its owned record and receipt tables, typed validator and management commands. The host prepares authorized data, runs the module's computation outside SQL, then commits one aggregate and its metadata receipt atomically.

This is a foundation for modules with operational data. It does not provide stock reservations, payments, multi-product transactions, or custom financial permissions. Since extension API 1.4.0 a module's own durable jobs can also change its aggregates ([module job changes](#module-job-changes)). A deployment-owned React interface is available through the [trusted admin extension SDK](admin-extensions.md). Native Go modules remain trusted process code. The supported service supplies no SQL handle, session token or service credentials to callbacks.

## Optional commerce catalog

The [catalog module](../modules/commerce/catalog/catalog.go) registers explicitly with `catalog.Register`; the standard executable does not include it. The [example host](../examples/commerce-site/main.go) links it through the public host API:

```sh
go build -o commerce-site ./examples/commerce-site
./commerce-site module check
./commerce-site --engine postgres --dsn-file /private/site.dsn migrate
./commerce-site --engine postgres --dsn-file /private/site.dsn module enable --module commerce.catalog
```

Use the normal `site init` workflow for a fresh installation. Migration creates module-owned tables and registers their exact package identity. Enabling the module remains an explicit operator action.

Catalog 0.2.0 requires extension API 1.2.0 and stores one product draft and 1–100 variants per aggregate. Its separately approved offer remains unchanged by private draft edits. See the [catalog offer workflow and upgrade contract](../modules/commerce/catalog/README.md). Product and variant UUIDs are stable operational identities, separate from localized native descriptions. SKU uniqueness is exact and case-sensitive within that product; there is no global catalog SKU index yet.

Each product requires a three-letter uppercase currency code and an explicit exponent from 0 through 4. Each variant requires an explicit sale amount; omission and null fail, while an explicitly supplied zero is valid. These are explicit merchant data, independent of interface language; this slice checks their shape rather than supplying a currency, tax or pricing catalog. Amounts are nonnegative signed 64-bit minor-unit integers encoded as canonical decimal strings. No arithmetic passes through browser floating point.

```json
{
  "id": "019b0d00-0000-7000-8000-000000000001",
  "kind": "digital",
  "currency": "EUR",
  "exponent": 2,
  "variants": [
    {
      "id": "019b0d00-0000-7000-8000-000000000002",
      "sku": "BOOK-DIGITAL",
      "sale_amount_minor": "1999",
      "private_supplier_cost_minor": "750"
    }
  ]
}
```

Save that private payload in an operator-controlled file. Use the existing unrestricted site operator UUID and retain the request UUID for retries:

```sh
./commerce-site --engine postgres --dsn-file /private/site.dsn module data run \
  --actor-id <operator-uuid> --record-id <product-uuid> \
  --command commerce.catalog.save-product --expected-version 0 \
  --request-id <request-uuid> --file /private/product.json

./commerce-site --engine postgres --dsn-file /private/site.dsn module data read \
  --actor-id <operator-uuid> --record-id <product-uuid> \
  --aggregate commerce.catalog.products
```

An omitted `--site-id` uses the installed site receipt. Read returns private operator data and its explicit public DTO. For a correction, use the version from that read and a new request UUID. Retrying the identical successful request returns the original metadata receipt, including after a compatible package upgrade. Reusing that UUID for another payload, record, version or actor fails.

`commerce.catalog.publish-offer` accepts `{}` at the saved draft’s current expected version and explicitly approves its classified (`digital` or `physical`) product, prices and variants. `commerce.catalog.withdraw-offer` accepts `{}` to remove that public offer. Both increment the exact decimal-string offer revision; publication identifies the pre-command saved source version. Draft saves preserve the existing public envelope byte for byte.

`commerce.catalog.purge-product` accepts `{}` at the current expected version after withdrawal or before first publication. Purge clears both payload columns and retains a versioned identity tombstone plus metadata receipts. That product UUID cannot be recreated. Older backup snapshots retain the state they captured.

The public envelope declares `unpublished`, `published` or `withdrawn`. Only a published envelope contains approved product/variant IDs, kind, SKU, currency, exponent and sale amount. Supplier cost is excluded by a separate Go type. The validator derives this projection from the retained approved source, independently of the current private draft, during writes, authorized reads and backup verification. Existing flat 0.1 records remain unchanged and private until explicitly classified, saved and published. Native `commerce.product` leaves reference only the stable `product_id`; article publication and the host’s typed public projection still gate public presentation. There is no public raw-aggregate endpoint.

## HTTP management

Management uses the existing authenticated Desk origin, cookie session and CSRF checks. These endpoints require the site-wide `settings` capability, which manifests declare as the `site.operate` permission; they are not bearer-token integration APIs.

- `GET /api/v1/modules/aggregates/{aggregate-id}/{record-uuid}` reads a private operator record.
- `GET /api/v1/modules/aggregates/{aggregate-id}?limit=10` lists at most ten identities and public projections for an unrestricted operator. Follow `next_cursor` as `after` to advance; an empty page may still have a next cursor. The cursor is bound to the session, site, actor, compiled package and activation, so restart after those change. Pagination is not a snapshot. Supplier costs and other private data are never returned by this list.
- `POST /api/v1/modules/management/{command-id}` submits a change with `record_id`, `request_id`, `expected_version` and `payload`. The route supplies command identity. An unrecognized field or duplicate JSON member fails.

Successful mutations return record/request IDs, version, purge status, command and the package that applied the change. They contain no record payload. Reads and mutation responses use `Cache-Control: no-store`. Diagnostics retain module identity, timing and outcome without payloads or supplier cost.

## Storage and lifecycle contract

Declare `aggregates` and `management` in the manifest and bind matching `Handlers.Aggregates` validators and `Handlers.Management` commands. New declarations require an extension API range starting at 1.1.0 or later and the `module.storage` and `module.management` capabilities. The management permission is `site.operate`, which the host grants to accounts with the site-wide `settings` capability.

Each aggregate has its own namespaced record table and receipt table. Both SQL families must declare the exact bounded service shape using the existing module migration grammar. Record keys are `(site_id, record_id)`; receipt keys are `(site_id, request_id)` within the declared aggregate. A record stores its latest request UUID, and each receipt stores its record UUID, allowing indexed verification without retaining the complete catalog in memory. Private JSON is limited to 64 KiB and public JSON to 16 KiB. Both must be unambiguous JSON objects. The service accepts no module-supplied SQL expression or table name at runtime.

The typed command receives the current snapshot and host-prepared identity. A callback returns private/public data or a purge intent. It must honor context cancellation and compute without external side effects. Existing bounded hook execution limits callback time and concurrency. Callback errors and panics produce a generic management failure; their text cannot expose private values.

Commit rechecks current grant/session, exact installed package, activation generation and record version. A revoked actor, expired/revoked session, disable/re-enable cycle, package replacement or competing update rejects a late proposal. Record changes and the minimal request receipt share one native transaction. No callback runs inside that transaction.

The new SDK fields are omitted from legacy manifests. The retained `core.content` package identity remains unchanged, and compatible module updates preserve their activation. Existing caret ranges accepting 1.1 remain compatible. An exact `extension_api: "1.0.0"` pin remains exact and fails initialization on a 1.1 host; update the module through a new reviewed release rather than widening that pin silently.

Native backup and restore validate module table shape, typed private/public data, purged payload absence and current transaction receipts. Verification reads 64-row keyset pages and closes each SQL cursor before invoking a typed validator. A compiled optional module without an installation record has no aggregate data authority; installed aggregates are checked even when disabled. Any purge receipt must remain the latest committed tombstone, so a later resurrection fails verification. Recovery does not execute a management callback to replay an already completed request. These catalog operations enqueue no external work.

Run `scripts/test-storage.ps1 -ModuleManagementOnly -Line floor` and `-Line current` for the required CLI/HTTP, owned transaction, concurrency, lifecycle and native restore matrix. Normal full storage runs also invoke the managed CLI/HTTP and storage contracts on isolated databases. The public host test separately builds and runs a consuming Go module.

## Module job changes

Extension API 1.4.0 adds a second writer: a durable job that lists aggregates of its own module in its `aggregates` receives `JobInput.Aggregates`. The host applies its changes under the job's system identity, `extension.JobActorID(job)`, with the same canonical JSON limits, typed validator, record versions, purge tombstones and receipts; the receipt's command is the job ID. Instead of a session, each call rechecks the job's live lease, the enabled module's exact installed package and the activation pinned by the run's first successful call. Request IDs are scoped by actor, so an operator request cannot replay a job's receipt, or the reverse. Native verification treats these receipts like any other. Integration keys and remote agents still have no management route; an agent with the `settings` grant can only enqueue a job that sets `mcp_expose`. The [job writer rules](module-development.md#update-owned-records-from-a-job) cover the handler side.

## Operator quotes and approved public dependencies

Extension API 1.3.0 can declare bounded same-module public aggregate dependencies for a management command, with a trusted host preparation/expiry interval and atomic dependency rechecks. Existing commands omit the optional fields and retain their original fingerprint serialization. The real `commerce.catalog` 0.3.0 consumer issues private immutable operator quotes from approved offers through the existing CLI and admin SDK. [Quote workflow, bounds, authority and recovery](commerce-quotes.md).

## Prepared commerce orders

The optional catalog 0.4 module uses the existing SDK 1.3 public-dependency contract for [prepared orders](commerce-orders.md). A new deliberate operator action retains current approved pricing and unresolved customer/tax/shipping/stock/payment policy state under a durable order identity. It grants no guest checkout or payment authority and adds no private cross-module reads.
