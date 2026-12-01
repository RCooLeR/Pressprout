# Operator-assisted immutable price quotes

The optional `commerce.catalog` module 0.3.0 requires extension API 1.3.0. It can issue a private immutable price quote from currently approved offers. This is an operator workflow, not guest checkout, order acceptance, tax or shipping calculation, stock reservation, or payment readiness.

A quote lasts exactly 15 minutes from its trusted host preparation time. Expiry does not delete or alter it. Existing quotes and their original metadata receipts remain readable and replayable after expiry, product withdrawal or purge. A later order flow must define its own authority and acceptance rules; a quote does not grant those permissions.

## Operator workflow

Compile `catalog.Register` into the independent host, upgrade the core first, then use the existing module installation/upgrade and activation commands. The module adds its own `quotes` and `quote_receipts` tables through migrations 003 and 004. It does not change the core schema. Existing 0.2 product records, approved offer bytes and historical receipts are preserved; installation does not approve an offer or create a quote.

The independently built commerce Desk includes **Price quotes** when the exact backend package declares both the quote aggregate and create command. Browse approved offers, select a product and variant, add quantities, then choose **Create immutable quote**. The result shows exact currency amounts and raw minor units, approval/source identities, and original UTC creation/expiry timestamps. The expiry indicator uses the device clock; write eligibility uses the host clock.

Unsubmitted lines stay in the existing scoped Desk draft memory. An uncertain request freezes the same record UUID, request UUID and lines. Explicitly load that quote or retry the same request; refreshing module availability never submits it. A new quote is a separate deliberate action. The view provides English, Ukrainian and Arabic text with the existing English fallback for other Desk languages. Read-only views can inspect a retained quote and cannot submit or retry creation.

The deployment-owned example consists of `commerce-desk.tsx`, `commerce-manifest.mjs`, its `.d.mts` declaration, `commerce-values.mjs`, its declaration, `commerce-quotes.tsx`, `commerce-quotes-values.mjs`, and its declaration under `admin/examples`. It imports the packable public `pressprout-admin/sdk` package and uses one React instance. It does not fetch uploaded scripts at runtime.

## Request and stored facts

Use the existing operator management endpoint, CLI or public admin SDK. No new route or grant is introduced. HTTP still requires the active unrestricted `site.operate` grant and normal same-origin protections. SDK requests retain their exact package and site/actor/activation-generation preconditions. Ordinary editorial grants do not become quote issuers.

The command is `commerce.catalog.create-quote`; its target is `commerce.catalog.quotes`, with a new record UUID, request UUID and expected version zero. Its payload is strictly:

~~~json
{
  "lines": [
    {
      "product_id": "10000000-0000-4000-8000-000000000001",
      "variant_id": "10000000-0000-4000-8000-000000000002",
      "quantity": 2
    }
  ]
}
~~~

There must be 1–20 distinct product/variant lines, at most 16 products, and integer quantities 1–999. Caller prices, currency, classification, approval identities and timestamps are rejected. All selected offers must be explicitly published and use the same currency and exponent. Unknown, legacy, withdrawn, purged or absent offers cannot price a new quote. The host prepares only the approved public envelopes; neither private drafts nor supplier costs enter the quote callback.

The command copies approved SKU, product kind, unit price, offer revision and source aggregate version into the retained quote. It uses checked integer multiplication and addition and rejects int64 overflow. Amounts and approval/source versions use canonical decimal strings in JSON. The current private product version is not a quoted source identity. A stable private draft edit therefore does not change or invalidate an approved price.

The private record format is `commerce.catalog.quote` version 1. It records the quote UUID, UTC `created_at`/`expires_at`, currency, exponent, exact lines and total. Its native aggregate version is always one; the create command cannot revise it. Its public projection is exactly `{}`, and it has no public block declaration. Receipts retain operation metadata, not submitted lines, prices or supplier data.

## Public dependency contract in extension API 1.3

A management declaration can optionally name `read_public_aggregates` and `proposal_lifetime_seconds`. Sources must be distinct aggregates declared by the same module and must differ from the target. The lifetime is 1–900 seconds; the catalog fixes it at 900. Both optional fields are omitted for existing commands, preserving their previous manifest and request-fingerprint serialization.

The module supplies a bounded pure `ManagementReferenceSelector` under `Handlers.ManagementReferences`. It receives only the canonical payload and returns identities from the declared source aggregates. The host admits selectors through the existing hook pool, permits at most 32 candidates and 16 distinct references, and prepares at most 256 KiB of public source data. Each source envelope remains bounded at 16 KiB. Modules are trusted compiled Go code, not sandboxed programs.

Preparation checks live authority and existing receipts, releases SQL, invokes the selector, then reacquires the same package/generation authority to prepare the target and source records. It retains a restore stamp and trusted UTC preparation/expiry times internally. Computation runs after SQL closes, with cloned public records and host times; it receives no dependency private payload, dependency current version, transaction or host handle.

Commit uses the same authority/recovery-before-data lock order as preparation. It locks the complete target/source set in physical-table/UUID order: target exclusive, dependencies shared. A matching receipt wins before semantic dependency/expiry comparisons. A new write rechecks exact approved public bytes, current package/generation, restore state/epoch and trusted expiry in the transaction that writes both quote and receipt. Private-only edits with unchanged public bytes remain valid; changed approvals, withdrawal, purge, disable/reenable, or restored state invalidate a prepared proposal. Transaction retries repeat SQL fencing and writes, never the native selector or computation.

The typed quote validator receives ephemeral host-retained times, excluded from serialized aggregate snapshots, and compares stored timestamps with those original values. It also validates the exact 900-second UTC interval during ordinary reads and restore. Caller payload or callback output cannot replace the host deadline.

Native SQL backups include module quote rows and receipts. Recovery validates their closed typed format and exact arithmetic independently of current catalog availability. It does not rewrite historical prices or reopen expired quotes. A retained quote remains an operator price snapshot, not permission to charge or fulfill an order.
