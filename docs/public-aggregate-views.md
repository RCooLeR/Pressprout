# Public aggregate views

Compiled modules can present an explicitly approved public aggregate inside a native article. The article remains the authority for its route, title, description, locale, translations and visibility. The module owns its data and approval workflow. This adds no public aggregate GET or listing endpoint.

## Declare the target

Extension API 1.2.0 adds module.public-aggregate and a public_aggregate block target:

~~~json
{
  "extension_api": "^1.2.0",
  "capabilities": ["module.storage", "module.management", "module.public-aggregate"],
  "blocks": [{
    "id": "commerce.product",
    "version": 1,
    "public_aggregate": {
      "aggregate": "commerce.catalog.products",
      "attribute": "product_id"
    }
  }]
}
~~~

The same module must declare the aggregate and its owned storage. An aggregate target and target_type are mutually exclusive. Exactly one declared attribute is accepted, containing a canonical UUID string. Nulls, extra or duplicate keys, uppercase UUID aliases and arbitrary expressions are unavailable targets.

An article stores the stable product identity:

~~~json
{
  "id": "019ab080-cccc-7000-8000-000000000001",
  "type": "commerce.product",
  "version": 1,
  "attrs": {"product_id": "019ab080-cccc-7000-8000-000000000002"}
}
~~~

Product identity is independent of article identity and private editing versions. Localized articles can name the same product. Do not add a current aggregate version to article attributes.

Bind one extension.PublicAggregatePresenter in Handlers.PublicAggregates for the block ID. Input contains only RecordID, canonical native Locale and bounded PublicData. It has no private payload, current private record version, SQL, session or host service handle. The host reads the published body, exact active module package/generation and selected public_data in one native repeatable-read snapshot. It invokes presenters after closing SQL cursors and committing that snapshot.

The result is extension.PublicAggregateView: ApprovedRevision and SourceAggregateVersion as positive canonical int64 decimal strings, optional plain Text and identified Rows. Each row has plain Text, UUID ID and optional PublicMoney. Money uses canonical nonnegative int64 AmountMinor strings, three uppercase currency letters and an exponent from 0 through 4. Zero is valid; floating point is never used. The value-only types also live in pkg/extension/publicview; the extension names are aliases.

The host escapes text. Raw JSON output, HTML and presenter-selected URLs are outside this contract. Approval semantics and strict public-data decoding belong to the module. For commerce, approved_revision means the approved offer revision, while source_aggregate_version identifies the aggregate version selected when that offer was approved. Neither reports the current private draft version.

## Reader behavior

The baseline article renderer and renderBlocks helper display the closed view. Custom themes can inspect .PublicAggregate on a prepared block. Its .Available flag selects the reader view. An available template value supplies .RecordID, .ApprovedRevision, .SourceAggregateVersion, .Text and .Rows; each row supplies .ID, .Text and an exact decimal .Price. An unavailable template value supplies localized .Unavailable text with blank identity and approval fields. This template adapter does not expose the raw stored public data.

The anonymous content API adds a public-aggregate block with an aggregate object:

~~~json
{
  "type": "public-aggregate",
  "aggregate": {
    "block_type": "commerce.product",
    "status": "available",
    "record_id": "019ab080-cccc-7000-8000-000000000002",
    "view": {
      "approved_revision": "1",
      "source_aggregate_version": "2",
      "rows": [{
        "id": "019ab080-cccc-7000-8000-000000000003",
        "text": "FIRST",
        "money": {"amount_minor": "9007199254740993", "currency": "UAH", "exponent": 2}
      }]
    }
  }
}
~~~

Unknown, legacy, unapproved, withdrawn, purged, malformed or unavailable records share one unavailable shape. A compiled owner that has never been installed does not cause a query against missing owned tables. Unsupported unrelated module blocks retain their existing omission behavior.

Native inline images, gallery values and legacy module blocks retain their existing policies. Markdown continues to omit module views, reports an incomplete projection and invokes no aggregate presenter. Search and feeds use the article's authored native projection. Password-protected articles and private previews do not prepare or present these aggregate views in this slice.

## Bounds and freshness

A page permits at most 16 unique aggregate references and 32 rendered aggregate instances, with at most 256 KiB of prepared public data. Exact targets are deduplicated and each owned aggregate table is read in one bounded batch. Exceeding page limits makes its aggregate views unavailable instead of exposing a truncated offer selection. Each view permits at most 100 unique rows and 16 KiB of encoded output.

All presenters on a page share one three-second deadline and the registry's existing hook admission pool. Trusted Go callbacks must honor cancellation; the host cannot preempt a callback that ignores it. These APIs bound host inputs, output and admission. They do not sandbox compiled Go code.

Aggregate-containing representations, including invalid or unavailable targets, bypass shared HTML caching and use private, no-store with no ETag or 304. HEAD and conditional requests perform current reads. The host buffers the full representation, then rechecks native publication, restore state, compiled package, activation generation and record freshness immediately before responding. A changed dependency returns 503 without the offered representation. This check does not make withdrawal atomic with network writes that have already started.

The current private record version is an internal conservative fence. A concurrent private save can therefore cause a transient 503; a fresh request still sees the unchanged approved offer. Stable private draft saves do not change public payload or approval identity.

There is no new schema or persisted view cache. Native SQL backups contain the existing owned aggregates, approval state and receipts. Restored views are prepared again from current native state. Restore maintenance or a changed restore epoch rejects previously prepared responses.

## Feed a view from a job

The record behind a view can come from a module job instead of an operator command. Since extension API 1.4.0 a job that lists the aggregate in its `aggregates` can read and change it under the job's own system identity, with the same validator, size limits, versions and receipts ([job writer rules](module-development.md#update-owned-records-from-a-job)). A scheduled job can keep public data in step with an external source, so readers never call that source.

- An article can reference a record before a job creates it. The view is unavailable until the first change commits. Choose a stable record UUID, such as a UUIDv5 of the source's key.
- The presenter receives only public data, never the record version. Write into the public data everything the view returns, such as the source revision as `ApprovedRevision` and the version the change creates as `SourceAggregateVersion`.
- A committed change is visible on the next request. A response prepared before it fails the freshness recheck above and returns 503, so write only records whose data changed.
- The bounds above still apply, and each record's public data is limited to 16 KiB.

## Selecting products in the article editor

A saved article in the block editor can insert **Product reference** and browse the compiled commerce catalog’s approved offers. Save a new article draft first. Choose a product using its approved SKU label and stable UUID; only `commerce.product` version 1 with `attrs: {"product_id":"…"}` enters the local article draft. Choose **Save draft** to persist it. Selecting a product does not publish its offer or the article, and it does not pin a private aggregate version.

Browsing requires both the `content` capability for the article and the site-wide `settings` capability. An ordinary editor does not gain private product access. Editors without catalog browse authority can retain an existing reference. Missing, disabled or changed modules show an unavailable selection while preserving its original attributes; refreshing product access is explicit and never resubmits an article save. Unsupported historical block shapes remain opaque.

`GET /api/v1/content/{id}/module-block-targets/{block}` accepts either `after` or `selected` and requires the exact module package and site/actor/activation-generation headers used by the trusted admin client. The server resolves the declared owned public aggregate target, checks saved-article edit authority, and returns only `{record_id,label}` summaries after pure public presentation. Prices, raw public projections, current private versions and supplier costs are excluded. One page contains at most ten candidates and all presenters share a three-second deadline. An empty filtered page may still have a continuation; **More products** follows it without accumulating prior rows. Selected unapproved, withdrawn, purged or missing identities use the same unavailable result.

Cursors retain the existing session/site/actor/package/generation/aggregate scope; the saved article is reauthorized on every request. Native article locale supplies presentation context. The client binds requests to the catalog’s authenticated site and actor, aborts replaced requests and uses the standard per-request 15-second timeout. A stale context retains the local draft and requires an explicit reload. This is a read-only choice snapshot: it does not guarantee that an offer remains available. Public rendering continues to apply current publication and module authority.

## Compatibility

Public aggregate presentation was introduced in extension API 1.2.0; jobs can feed its records since 1.4.0, the current host version. Existing compatible caret ranges remain valid, and unchanged module manifests/migrations keep their package identities. An exact 1.1.0, 1.2.0 or 1.3.0 pin is not silently widened: its owner must review and release a compatible manifest. Adding this declaration changes a module's package identity and requires a new module release. Existing module activation and migration rules still apply.
