# Commerce catalog offers

`commerce.catalog` 0.4.0 requires extension API 1.3.0 and the `module.public-aggregate` capability. It owns private product drafts and an explicitly approved offer. Native articles own the description, locale, canonical URL and publication visibility; their `commerce.product` version 1 leaf references only the stable `product_id` UUID. A product reference does not publish an article or approve an offer.

## Operator workflow

1. Create or load a product in the independently bundled product inspector. Choose `digital` or `physical`, a currency code and exponent, and one or more identified SKU variants. Saving an unclassified draft is allowed.
2. **Save product draft** stores private edits. Saving never changes an existing published offer, including its currency, exponent, kind, SKU rows or prices.
3. **Publish offer** explicitly approves the saved, classified draft. Every eligible article referencing that product can then present that approved offer. Unsaved edits must be saved first.
4. **Withdraw offer** removes the public offer while retaining its approval history privately. A later explicit publish approves the current saved draft with a new offer revision.
5. **Purge product** clears the draft and retained approval after withdrawal, or before any offer was published. Its tombstoned UUID cannot be reused. An active published offer must first be withdrawn.

The inspector requires a fresh load after an unconfirmed command; it keeps the local draft because a transport failure can follow a committed command. Expected aggregate versions and idempotency request UUIDs remain host-enforced. Repeating the same successful request does not create a new approval.

## Approval identity and public values

The private record uses `commerce.catalog.record` format version 2. It retains the current draft separately from the exact source approved by the last publication. Its public envelope uses `commerce.catalog.offer` format version 1 and one of `unpublished`, `published` or `withdrawn`. Only `published` contains a product projection. Supplier costs and the current private aggregate version never enter that projection.

`offer_revision` and `source_aggregate_version` are canonical decimal JSON strings. A publication increments the offer revision and identifies the **pre-command** aggregate version whose saved draft it approved; that source version is lower than the committed aggregate version. Withdrawal increments the revision and preserves the approved source identity. Ordinary draft saves change neither approval identity nor approved public bytes. Initial unpublished envelopes use `"0"` for both counters.

The pure public presenter accepts only a validated published envelope matching the referenced product UUID. It emits the approved kind, identified SKU rows and exact minor-unit amounts, currency and exponent. Amounts remain decimal strings through the SDK. Missing, legacy, withdrawn or invalid data has the same unavailable result. This module does not infer translations, stock, global SKU uniqueness, tax, shipping, payment or order authority. Product kind is classification, not a checkout promise. Operator-assisted immutable quotes recheck the currently published approval and price in their own write transaction. They expire after 15 minutes and remain retained. They do not grant guest checkout, order, stock or payment authority. See [quote contracts and operator workflow](../../../docs/commerce-quotes.md).

## Limits and upgrades

A draft permits 1–100 uniquely identified variants, SKU syntax `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`, nonnegative int64 minor-unit amounts, a three-letter uppercase currency and exponent 0–4. The host bounds private records at 64 KiB and public envelopes at 16 KiB. Approved SDK presentation is independently bounded at 16 KiB. Publishing can therefore reject a large otherwise valid private draft without removing the previously approved offer. Retained approved source data counts toward the private record limit. Version overflow is rejected before a command is prepared.

Existing 0.1 records keep their historical flat private/public bytes and aggregate versions during package upgrade: no migration rewrites or automatic publication occur. A strict legacy decoder validates that original format but treats it as private and unclassified. Loading does not rewrite it. Explicitly saving converts it into the new private record with an unpublished envelope; choose its kind, save and then publish explicitly. The public-only decoder never treats a historical flat projection as approval. Existing command, aggregate, table and migration IDs are preserved. Previously prepared commands are invalidated by the package change; historical committed receipts retain their original package identity. The old executable cannot read new-format records, so rollbacks require the normal compatible backup/restore procedure rather than interpreting a new record with an old module.

The example desk in `admin/examples/commerce-desk.tsx` is built independently with the public admin SDK. It supplies English, Ukrainian and Arabic labels; other desk languages use the host’s established message fallback. It consumes operator-authorized aggregate data; it is not an anonymous product endpoint. Host publication, module availability, exact installed package generation and native article visibility still determine whether an approved offer can appear publicly.

[Prepared orders](../../../docs/commerce-orders.md) retain authoritative pricing revisions and explicit unresolved checkout policies. They do not accept quotes, confirm sales or start payment.
