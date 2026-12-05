# Prepared orders

The optional `commerce.catalog` module 0.4.0 adds a private **prepared order**, using extension API 1.3. This gives a durable order UUID and retained pricing history for a later checkout workflow. It does not confirm a sale, accept a quote, reserve stock, assess tax or shipping, collect customer details, or start payment.

## Prepare and inspect

Compile `catalog.Register` into the independent host and upgrade the core/module through the existing module lifecycle. Module-owned migrations `005-create-orders` and `006-create-order-receipts` add its order records and metadata receipts. There is no core schema change. Upgrading preserves existing product approvals, quotes and original receipts.

The independent commerce Desk shows **Prepared orders** only when its exact backend package declares the order aggregate and create command. Browse approved offers, choose variants and quantities, then select **Prepare order**. The server calculates a new subtotal from current approved offers; it does not copy a previously displayed quote or extend that quote's deadline.

The result explicitly shows:

- Customer details: **Not provided**.
- Tax and shipping: **Not assessed**.
- Stock: **Not reserved**.
- Payment: **Not started**.

Amounts are exact currency values with raw minor units available. The displayed amount is a **subtotal**, with no payable total or payment control. Missing policy assessments do not imply zero tax, free delivery or available stock, including for digital products.

The view supports English, Ukrainian and Arabic, with the normal English fallback for other Desk languages. Its shared price-cart controller keeps unsent selections in bounded, scoped Desk memory. A lost response freezes the same order UUID, request UUID and lines for explicit retry or retained loading; availability refresh never resubmits. Read-only views can load retained orders but cannot prepare or retry writes.

## Operator command

The existing `module data run` command and authenticated management API expose `commerce.catalog.create-order`, targeting `commerce.catalog.orders`. Use a new record UUID, request UUID and expected version zero. The closed payload contains only product/variant identities and quantities:

~~~json
{"lines":[{"product_id":"10000000-0000-4000-8000-000000000001","variant_id":"10000000-0000-4000-8000-000000000002","quantity":2}]}
~~~

The limits are 20 distinct product/variant lines, 16 products, quantities 1–999, and one currency/exponent. The server reads approved public offers, checks exact integer arithmetic and rejects unknown, withdrawn, legacy or purged offers. Caller prices, currency, quote identities, policy status and timestamps are rejected. A private product edit leaves the approved price unchanged until a separate offer publication.

The `settings` capability on a grant without a language restriction remains required; the manifest declares it as the `site.operate` permission. SDK requests bind the exact module package and site/actor/activation generation. This adds no guest endpoint, editorial privilege or private cross-module read access.

## Retained identity and pricing

The private format is `commerce.catalog.order`, version 1, with state `prepared`, trusted creation time and preparing actor UUID. Its active pricing revision is the decimal string `"1"`; `pricing_snapshots` initially contains exactly one immutable revision. Each revision retains approved SKU, product kind, unit amounts, quantities, line amounts, currency/exponent, approval/source identities and subtotal. Supplier costs and current private product versions are excluded. The public projection is exactly `{}`.

Pricing revision identifies retained commercial facts; the native aggregate version is concurrency metadata. Keeping history separate lets a future reviewed lifecycle append pricing revisions and attach customer/policy/payment state without replacing earlier lines or changing the order UUID. This release implements only initial preparation: no generic patch, acceptance, payment or deletion command exists.

The host allows 15 minutes to commit a newly prepared proposal. The retained `valid_until` marks that pricing-review window; it is not an inventory hold or a provider checkout deadline. Device-clock status is only a display aid. Expiry does not delete the order, confirm it, or prevent historical reading.

A future confirmation flow must assess required policies, revalidate source eligibility and pricing, and obtain separate explicit acceptance. Changed offers require a new reviewed pricing revision; they cannot silently alter the retained subtotal. Until that flow exists, a prepared order remains prepared.

## Transactions, retries and restore

The existing SDK public-dependency transaction fences live operator permission, exact module package/generation, approved public bytes, host deadline and restore epoch. Pure price computation runs outside SQL. Target and source rows use the existing global table/record lock order. The order and metadata receipt commit atomically.

Retry the same request UUID and exact payload after an uncertain result. A matching receipt returns the original metadata even after the review window or source withdrawal/purge; a new order UUID is a separate deliberate preparation. Reusing an existing order identity through the create command conflicts. Receipts contain no lines, prices, customer details or supplier costs.

Native backups include order tables and receipts. Restore validates the retained typed state and arithmetic without consulting current offers or rewriting history. Prepared in-memory writes cannot survive a changed restore epoch. There are no external payment effects to replay in this feature.

The supported native upgrade/restore contracts run through `scripts/test-storage.ps1 -CommerceOrdersOnly` with the usual engine/line selection. See [operator quotes](commerce-quotes.md) for the preceding price-snapshot feature and [admin extensions](admin-extensions.md) for independent deployment-owned SDK packaging.
