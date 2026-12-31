# Publishing and editorial contracts

[Architecture overview](README.md)

This document defines the editorial contract for the first bilingual resource library. Admin screens, REST handlers, importers, CLI commands and scheduled workers call the same application services.

## Identity, revisions and composable state

A localized article has a stable `content_items` ID. Its translations share a `translation_group_id`, with at most one item per site, group and locale. All types store immutable snapshots in `article_revisions`, keyed by `(content_id, revision)`. Each snapshot pins its type schema and includes the complete versioned JSON field document. The public field index is derived from the selected snapshot.

Do not represent the workflow with one mutually exclusive status. An item can simultaneously have a public revision, a newer draft and a scheduled revision. The following facts remain distinct.

| Fact | Meaning |
|---|---|
| Draft revision | The latest saved editorial snapshot. It may equal the published revision. |
| Published revision | The exact snapshot currently eligible for public delivery, or none. |
| Schedule | An intended revision, due instant, schedule generation and creator. It can be canceled independently. |
| Visibility | Public, private or another explicitly supported access policy. |
| Trash state | Removed from ordinary editorial use. Retained for authorized restoration until a site operator deletes it permanently. |
| Publication generation | A durable monotonic `publication_generation` on `content_items`, advanced for every public-state change and retained through withdrawals. |
| Concurrency version | A monotonically changing token for mutable item state, including publication and schedule changes. |

Saving a draft creates a complete immutable revision after authorization and schema validation. It never mutates the published snapshot. The only operation that alters a stored revision is the audited redaction of [personal data](platform-services.md#personal-data). Autosaves can use retained draft snapshots with an explicit retention policy. They cannot replace another editor's accepted changes. Writes carry an expected concurrency version. A stale write fails with the current version and enough authorized information to reconcile. It does not silently overwrite data.

Restoring historical content creates a new draft revision from that snapshot. It retains provenance and must validate against its retained schema or pass a documented migration. A term deleted in the article's language since that snapshot is left out of the new draft, and the restore response lists it in `dropped_term_ids` so the desk can say so. Publishing that restored draft is a separate authorized action. Restoring from trash does not automatically republish or reactivate an old schedule.

In the publishing desk, opening Revision history lets an editor compare a saved snapshot with the current draft or another retained revision. The comparison shows both titles, slugs, layouts and schema versions. Expanding the body or custom fields shows both stored documents side by side. Each available restore action names the revision it will copy into a new draft.

Publishers can move an article to Trash and restore it within their locale and article grants. The ordinary article list excludes trashed items. The Trash view lists retained titles and versions. Moving an article withdraws any current publication, cancels its pending schedule and revokes its preview links. Restoring the item exposes its existing draft and revision history again. Publishing, scheduling and issuing a new preview each require a separate action. The API exposes these transitions through `PUT` and `DELETE /api/v1/content/{id}/trash` with `If-Match`. Publishers can list accessible summaries with `GET /api/v1/content?state=trash`.

A site-wide operator can delete a trashed article permanently with `DELETE /api/v1/content/{id}` and `If-Match`, or with `content purge`. An article outside Trash is refused. One transaction removes the article with every revision, term assignment, field and search projection, media and article reference, schedule, review, discussion, redirect and route, worker event and module projection. Menu entries that link to it are removed with a new audited menu version, and a removed entry's children move up, as in WordPress. Download packages pinned to it are revoked and unpinned, and form receipts, quality policies, translation groups and the posts page setting stop naming it. Another article's article reference keeps the bare ID and renders as unavailable, like a reference to a trashed article. A reusable section that the current draft or live revision of another article embeds cannot be purged, and neither can an article whose worker delivery is leased at that moment. A purge record keeps the article's ID, type, language, translation group, owner, operator, revision and audit counts, first revision time and WordPress source, never its title, slug, body or field values. Its content-addressed media stay until `media prune` finds them unreferenced for the grace period. [Storage contract](storage.md#permanent-deletion-and-media-prune)

A named article layout is part of the immutable revision. Changing it creates a new draft, while the current publication keeps its saved assignment. A schedule publishes the assignment from its pinned revision. A managed preview uses the revision's assignment and the pinned theme release. If the theme used for rendering lacks the assigned layout, template selection continues with the content-ID override and the ordinary article fallbacks. [Theme selection and inheritance](themes-and-modules.md#deterministic-selection-and-inheritance)

Operators can [preview and remove obsolete draft revisions](storage.md#draft-revision-cleanup) for one article with `content prune-revisions`. Retained revisions keep their numbers and can still be restored as new drafts.

## Transfer article ownership

Run `pressprout content status --site-id SITE_UUID --content-id ARTICLE_UUID` and check the current version. Prepare a JSON file named `handover.json` with the UUIDs for this site, article, operator and recipient. Replace the example version with the version you checked.

```json
{
  "site_id": "SITE_UUID",
  "content_id": "ARTICLE_UUID",
  "actor_id": "OPERATOR_UUID",
  "owner_id": "RECIPIENT_UUID",
  "expected_version": 7
}
```

Run `pressprout content transfer-owner --file handover.json` locally. The operator needs site-wide user administration rights. The recipient must have an active account on the site and permission to edit content in the article’s language. Finish any pending review of the current draft before transferring it. Restore trashed items first. If the version has changed, inspect the article again before retrying.

The receipt gives the new version. **Mine** and the author filter now use the recipient. Revision credits, publication and schedules stay intact. The recipient’s account audit records `account.content_transferred` with the operator, article, previous owner and new version.

## Page tree and site sections

The page tree places translation groups, so every language of a page shares one position (taxonomy parents work the same way). A group joins the tree only when an editor places it. In the Desk an editor can choose a content type and add one or more unplaced groups at the top level or under an existing group. By default the tree allows 8 levels and 2,000 placed groups (configurable up to 20 levels and 20,000 groups in **Settings › Limits**), and keeps each node's ancestors materialized, so the ancestors and a subtree are single indexed reads on all three engines.

On `GET /api/v1/page-tree`, `outside_type_id` selects which unplaced groups to list. It defaults to the site's `core/page` type. The list respects the reader's language grant and leaves the placed tree intact. Pass `outside_next` as `outside_after` with the same type to get the next page. Start from the first page when changing types.

A position is not revision data. A move creates no revision, advances no publication generation and never changes a published path; editors set each language's path as before. Removing a page from the tree lifts its children into its place. Every move and section change advances one tree version, which the desk sends with `If-Match` on its next move.

Site sections are the `sections` [built-in module](themes-and-modules.md#built-in-modules), off by default; the page tree is always on. While the module is off, the section API answers 404 `module_disabled`, the desk hides section settings, public pages and previews ignore sections, and stored sections stay. A site section makes a placed page the root of a subtree with its own theme layout family, token set and navigation (a saved menu, the section's pages, or none). Each value is inherited separately down the tree: the nearest section that sets it, then the theme default. Articles of a section's member types belong to it even outside the tree. The section's title and URL in a language are its root page's. A section root stays in the tree until its section is deleted, and purging a group's last language removes it from the tree and deletes a section rooted there. [Theme contract](themes-and-modules.md#site-sections) · [Storage contract](../internal/storage/page_tree_test.go)

Reading the tree needs draft access in any language. Changing the tree or a section needs content on a grant without a language restriction, because every language shares it. Showing a saved menu in a section, or changing or removing that choice, also needs menus: it decides which saved menu visitors see, as a theme location assignment does. Building the navigation from the tree needs content alone. The API is `GET /api/v1/page-tree`, `PUT` and `DELETE /api/v1/page-tree/{group}`, and `/api/v1/site-sections` with `/{key}`. Create and update require `expected_tree_version` from the page tree that supplied the inherited settings. If the tree changes, review the refreshed settings before saving again. Section versions follow the tree version at each save. Updates and deletions require the section version in `If-Match`.

## Schema-driven fields and editing

A scalar `reference` field names what an editor may select with `reference_editor`: `article`, `image`, `file` or `video`. A `video` field accepts MP4 versions only, also from imports and the API, and pins the exact version. It is the one scalar reference that can be public in themes: themes get a player while the operator [allows the version to play](storage.md#public-video).

The core owns the block and field schema contracts. Native structured blocks have stable IDs, a namespaced block type, a schema version, validated attributes and children. The desk loads Tiptap on first activation of a rich-text block or native list item. A rich-text block stores paragraphs with marked text and hard breaks. A list item stores just its inline content. The Go server validates both formats, and the public renderer reads the saved revision. Opening the editor or moving a selection leaves the stored document intact. Unsupported formatting remains available in the article JSON. Unknown extension blocks retain their payload and produce an editorial diagnostic.

A link in rich text, a list item or a supported ACF WYSIWYG field can carry a destination, an optional target (`_self` or `_blank`) and relationship tokens such as `nofollow`, `sponsored`, `me` or `attachment`. The editor lowercases and deduplicates relationships in their original order. Each token starts with an ASCII letter or digit and can include letters, digits, periods, underscores and hyphens, up to 64 characters. The whole attribute accepts up to 256 bytes. An explicit `opener` is rejected. The built-in renderer adds `noopener` to new-tab links and keeps adjacent runs of one link together across changes of emphasis. [Link validation](../internal/content/rich_link.go) · [Theme rendering](themes-and-modules.md#presentation-data-and-helpers)

Scientific notation uses an attribute-free `superscript` or `subscript` mark on the selected text. In a formula such as CO₂ the body contains ordinary digits, so plain-text consumers can read `CO2` and HTML readers see `CO<sub>2</sub>`. The two marks are mutually exclusive and can combine with a link, emphasis or code. Each run accepts up to six distinct marks. Nested source indices such as `<sup><sup>2</sup></sup>` stay in manual review because they shift the text twice. [Native marks](../internal/content/rich_text.go) · [Editing](publishing.md#list-blocks)

ACF-style definitions cover typed fields, field groups, location rules, conditional presentation, relationships, files, galleries, nested ordered repeaters, flexible layouts, clone/reuse, options and field-backed blocks. Each field, repeater row and layout instance has a stable identity. Renaming a label or API key must not disconnect stored values. Row order is explicit. Nested rows retain their parent identity.

Definitions are versioned. Every content revision pins its schema version. A schema edit produces a reviewed successor. Deleting a field from a form does not erase historical values. A retired field can be [deleted from the type](storage.md): live pages and earlier revisions stay as they are, and articles lose it with their next version. A new field can be needed to publish, but not to save. Type changes need conversion or defaults with a migration policy. Import/export preserves stable IDs and reports conflicts before activation. Labels and ordinary conditional rules should not require table DDL. Fields promised as filterable use typed indexed storage with defined null, precision and comparison semantics.

Conditional visibility controls the editing experience. Read and write authorization separately controls which values a user can receive or change. Hidden submitted values are still validated. ACFE-style defaults, frontend forms, layout previews and actions use the same field validation and capability checks as admin writes. An action declares its allowed effects. Retries use a durable idempotency key where repeated effects matter. A public form cannot select arbitrary privileged service actions.

Field and editor references include [ACF Local JSON](https://www.advancedcustomfields.com/resources/local-json/), [ACF Pro fields](https://www.advancedcustomfields.com/pro/), [ACFE forms](https://www.acf-extended.com/features/modules/forms), [ACFE flexible content](https://www.acf-extended.com/features/fields/flexible-content), [Tiptap persistence](https://tiptap.dev/docs/editor/core-concepts/persistence).

ACF WYSIWYG fields retain their original HTML strings in the revision. Their editor can represent headings, quotes, nested lists, multi-paragraph items and formatted inline text. A separate field schema lets the toolbar edit that structure while native version 1 rich-text blocks keep their paragraph and inline contract. Unsupported field structures and raw code stay available in a source textarea. A theme author can opt into formatted delivery through the scalar field helper. [Authoring controls](publishing.md#schema-driven-fields-and-editing) · [Field rendering](themes-and-modules.md#presentation-data-and-helpers)

### Sticky Posts

A native block document for a built-in Post can carry a top-level boolean `sticky`. An absent member means false. A true value belongs to that immutable language revision. Saving, scheduling, restoring or importing a draft follows the usual publication workflow. Selecting a public revision projects its setting into the host's archive order. [Editor workflow](publishing.md#sticky-posts) · [Write validation](../internal/storage/sticky.go)

### List blocks

The version 1 block document opts specific `core.list` blocks into native editing through the top-level `list_blocks` array of block UUIDs. Earlier revisions could store arbitrary opaque blocks under that type. An unlisted block stays opaque even when another list in the same document is editable. The registry uses the exact lowercase keys `format` and `list_blocks`.

Each list has a required `ordered` boolean and an `items` array. Each item has its own UUID, an array of rich-text inline nodes in `content`, and an optional child `list`. Ordered lists may specify a signed 32-bit `start`, a `reversed` flag, and an HTML numbering `type` of `1`, `a`, `A`, `i` or `I`. The block and item UUIDs share one document-wide namespace. An editor can move an item with its children and keep their public fragment links. The parser validates up to eight levels, 1,000 items, and the document's shared rich-text budget before rendering. [Import and edit lists](publishing.md#list-blocks)

### Block and row design

A version 1 block document can carry a top-level `design` object: the editor's design settings for individual blocks, flexible content rows and repeater rows. Each key is the canonical UUID of a block in the document or the `row_id` of a container value in the same revision. A value can hold `preset` (a key of the theme's presets, applied under the other settings), `background` (`{"color", "gradient", "image"}`), `text` (`{"color", "size", "weight"}`), `elements` (element key → text style), `padding` (`top`, `right`, `bottom`, `left`), `margin` (`top`, `bottom`), `width`, `align` (`{"text", "vertical"}`), `anchor` and `mobile` (phone overrides of `padding`, `margin`, text and element sizes, and text alignment). A background `image` is `{"version_id", "size", "position", "overlay", "opacity"}`: a media version, `cover` (the default) or `contain`, one of `top-left`, `top`, `top-right`, `left`, `center` (the default), `right`, `bottom-left`, `bottom`, `bottom-right`, a palette colour laid over the image, and that overlay's opacity from 10 to 90 in steps of 10 (50 when omitted). Colours, gradients, presets and element keys are lowercase words joined by hyphens; sizes are `xs` to `3xl`; spacing steps `none`, `s`, `m`, `l`, `xl`; weights hundreds from 100 to 900; widths `content`, `wide`, `full`; an anchor is a lowercase letter followed by up to 63 letters, digits or hyphens, not a UUID, and unique in the document. Writes reject other members, values, empty objects, an opacity without an overlay, a repeated ID and more than 2,000 entries. A background image is a reference like an [inline image block](#inline-image-blocks): the save checks that the editor may use the version, the revision claims it for delivery, the media library lists the occurrence as `design/<id>` and can replace it there, and moving content to another site maps it with the other images. An entry whose block or row is gone is inert, and the desk drops it when it saves. Reads tolerate a malformed map by ignoring it. The settings belong to the revision like the blocks and field values, so publishing, scheduling and restoring carry them. Expanding reusable sections keeps the article's entries and carries each section's block entries to the expanded block IDs (a repeated anchor is dropped); a reusable section block itself is replaced by the section's blocks, so it takes no settings. Which of them reach a page, and how, is the theme's [design scale](themes-and-modules.md#design-scale).

```json
{
  "format": "pressprout.blocks",
  "version": 1,
  "blocks": [{"id": "019ac000-0000-7000-8000-000000000051", "type": "core.paragraph", "version": 1, "attrs": {"text": "Before the steps"}}],
  "design": {
    "019ac000-0000-7000-8000-000000000051": {"padding": {"bottom": "l"}, "align": {"text": "center"}},
    "019ac000-0000-7000-8000-000000000077": {"preset": "dark-band",
      "background": {"color": "forest", "gradient": "sunrise",
        "image": {"version_id": "019ac000-0000-7000-8000-000000000078", "position": "top", "overlay": "ink", "opacity": 60}},
      "elements": {"title": {"color": "mint", "size": "xl"}},
      "padding": {"top": "l", "bottom": "l"}, "width": "wide", "anchor": "adopt", "mobile": {"padding": {"top": "m"}}}
  }
}
```

### Inline image blocks

Within a version 1 `pressprout.blocks` document, an inline image uses the following block shape. The block's `id` identifies this occurrence and survives edits and reordering. `attrs.version_id` identifies the selected media version and may be shared by several occurrences. The editor and API accept empty strings for decorative alt text and absent captions. The respective limits are 2,048 and 8,192 UTF-8 bytes.

```json
{
  "id": "019ac000-0000-7000-8000-000000000051",
  "type": "core.image",
  "version": 1,
  "attrs": {
    "version_id": "019ac000-0000-7000-8000-000000000078",
    "alt": "The reading room on the ground floor",
    "caption": "The east wing after restoration."
  }
}
```

Use a media version visible in the site's image picker. On save, the revision pins the version. The renderer resolves its delivery URL and intrinsic size after approval. An older draft may contain a `core.image` extension payload that predates native images. The editor can retain, move or remove that opaque block while saving neighboring edits. Restoring a revision recovers its original image selections. Display still requires a current approval. [Inline image controls](publishing.md#inline-image-blocks)

### HTML fragment conversion

`POST /api/v1/content/html-conversion` (operation `convertHTMLFragment`) turns an HTML fragment into a version 1 `pressprout.blocks` document, so a site's import tooling needs no converter of its own. It saves nothing. The caller sends the returned `body`, alone or with blocks of its own such as field rows, to the standard draft creation or save, which applies its usual reference, layout and version checks. The account needs draft editing access in its own language scope. A [personal integration key](personal-integration-keys.md#what-a-key-may-do) or an [agent connection](remote-mcp.md#html-fragment-conversion-tool) whose capabilities include `content` can call it too, the agent through the MCP tool `convertHTMLFragment`; their language does not limit the conversion, and they map only editor-shared images. `pressprout content convert-html --input <file>` runs the same conversion offline on a JSON file holding the same request. It opens no database, so only the later draft save checks the mapped media versions.

The request is `{"html": "…", "images": [{"src": "…", "version_id": "…"}]}`. The fragment is UTF-8 text of at most 2 MiB, read as the content of a `body` element, so a browser's rules close unclosed paragraphs and list items. The conversion uses the WordPress importer's block converters:

| HTML | Native result |
| --- | --- |
| `p`, and text or inline elements outside any block | `core.paragraph`, or `core.rich-text` when it carries marks |
| `h2` to `h6` | `core.heading`, version 2 when it carries marks |
| `ul` and `ol` with `li`, nested up to eight levels | `core.list`, listed in `list_blocks`; `start`, `reversed` and `type` on `ol` stay |
| `blockquote` | `core.rich-text` with `blockquote: true`, one paragraph per `p` |
| `figure` with one `img` and an optional `figcaption`, a `p` holding only an `img`, or an `img` on its own | `core.image` with the alt text (an empty `alt` marks it decorative) and the caption as plain text |
| `strong` or `b`, `em` or `i`, `s`, `strike` or `del`, `code`, `sup`, `sub`, `br` | marks and hard breaks |
| `a` with an `https` URL or a path on the site | a link, with `target` `_blank` or `_self` and `rel` when given |
| `id` on a top-level element | the block's design anchor, when it is a valid [anchor](#block-and-row-design) not used earlier |

White space collapses as a browser shows it; a non-breaking space stays. Containers (`div`, `section`, `article`, `main`, `header`, `footer`, `aside`, `dl`, `details`) are unwrapped and their content converted. An `li` outside a list, `dt`, `dd`, `address`, `summary` and a `figcaption` outside an image figure become paragraphs, and a figure that holds anything but one image and its caption is unwrapped. Other inline elements, such as `span`, are unwrapped and keep their text. Elements that hold nothing a native block can, such as `h1` (the title has its own field), `table`, `pre`, `hr`, `script`, `style`, `iframe`, `form`, `svg` and media, are left out with their content. Text is stored as text, so no raw HTML reaches the document. Square brackets are ordinary text here; the WordPress import holds shortcodes instead.

The response holds the `body`, its number of `blocks`, every image found in `images` (its line, `src`, alt text, caption and, once mapped, `version_id`) and `dropped`. Each `dropped` entry names one left-out element, attribute, link or comment: `line`, where its top-level element starts; `at`, the index in the body's blocks of the block that holds it or would have taken its place; the lower-case `tag` and `attribute` names, never values; and a `reason`, one of `unwrapped_element`, `unsupported_element`, `unsupported_attribute`, `unsupported_link`, `unsupported_image`, `image_mapping_required`, `unsupported_structure`, `native_limits` and `comment`. The first 256 entries are listed and `dropped_total` counts all of them. A tool that needs an exact conversion fails on any entry; one that imports exported pages may accept unwrapped containers. A tool that renders some elements itself, say a `table` as a field row, inserts its own blocks at their `at` indices, starting from the last.

An image becomes a block only when `images` maps its `src`, as the attribute reads with entities decoded and surrounding white space removed, to an image version the account can place. A mapping to any other version fails with 422 `media-reference-unavailable`. A first call without mappings lists the images with their alt texts and captions, so a tool can upload and describe them; a second call with the mappings places them. An image waiting for its mapping keeps its place in the block budget and the ID sequence. The WordPress import's document budgets apply: 1,000 blocks, 20,000 rich-text nodes and 1,000 list items. An element that would exceed them is left out as `native_limits`, and a body over the 2 MiB document limit fails with 422 `native-limits`. Each call assigns new block and list item IDs. [Converter](../internal/importer/html_fragment.go) · [Contract](../internal/importer/html_fragment_test.go) · [API contract](../internal/httpapi/html_conversion_integration_test.go)

## Localized and shared values

Each field declares whether values are translated independently, shared, copied once, or excluded from translation. Copying once creates an editable initial value. It does not establish future synchronization. Shared values have immutable versions referenced by each article snapshot. Changing a shared file or product identifier in an English draft cannot change the already published Ukrainian page. Adopting a new shared version creates an editorial change in every affected locale. Each locale publishes independently unless an explicitly requested multi-item transaction publishes them together.

Localized slugs, taxonomy labels, menus and SEO overrides are explicit records. UI and theme message catalogs are separate from editorial translations. Public language fallback is a site policy. A missing translation must not accidentally become an indexable URL containing another language's draft or fallback text. See [WPML field translation policies](https://wpml.org/documentation/getting-started-guide/translating-custom-fields/).

The desk first honors the language explicitly selected in this browser for the admin origin. In browser-default mode it takes the first of the browser's preferences that a desk catalog serves, trying the tag, its script or region parent and its language (so `uk-UA` uses `uk`), and falls back to English. Each message falls back the same way, from a regional catalog to its language and then to the English source. It updates the page's language and title in place. The list counts loaded articles using the active language's plural rules. Authored titles and editable text carry the article's language. A Ukrainian translator's grant still restricts the article list when the translator chooses English for the controls. [Desk language browser scenarios](../admin/test/desk-language-browser.mjs)

Publication schedules retain the selected UTC instant, IANA time zone and pinned revision across a language switch. If a local time occurs twice, the offset distinguishes the two choices. Calendar date filters and day grouping use the selected zone independently of the language used to display times. [Scheduling controls](../admin/src/scheduling.tsx)

Rich-text controls use the desk language while their editing surface uses the article's language. Switching interface language keeps the active selection and formatting. Schema-defined field, tab and choice labels keep the wording supplied by the site. The desk translates its own add, move, remove and validation controls around those labels. [Rich-text language test](../admin/test/rich-editor-language-browser.mjs) · [Field editor](../admin/src/fields.tsx)

A site operator can register a content type, edit its fields and defaults, and review a schema import in either desk language. Switching languages during an edit or import review keeps the field keys, authored labels, option values and unsaved defaults. Validation messages switch immediately. If another operator saves the schema first, review their changes and reapply yours before saving. [Schema editing scenario](../admin/test/editorial.mjs) · [Registration and import scenarios](../admin/test/type-tools-browser.mjs)

## Atomic publication and scheduling

Publication accepts an exact revision and expected item version. The service completes the following steps in one database transaction.

1. Locks or conditionally updates the relevant item and schedule state, rechecks authorization and validates the retained schema and required references.
2. Claims the normalized canonical path in `routes`, whose uniqueness scope includes the site and host. A conflicting claim aborts the entire operation.
3. Advances `content_items.publication_generation`, switches the published revision in `published_items`, replaces the typed public field rows for its revision and generation, and updates canonical route ownership, relevant redirects, public taxonomy facts and the [dependency generations](platform-services.md#caching) the change affects.
4. Records the audit entry and inserts a versioned `content.published` event in the transaction outbox, identifying the content, locale, revision, visibility, publication generation and event ID.

No public reader may combine the new article with old metadata, listing facts or canonical route state. Public reads join `published_items` for the committed revision and generation, and related field queries match content, type, revision and publication generation. Multi-statement reads use a consistent snapshot, or capture the revision and generation and verify the current generation and access policy before serving the assembled response. A changed generation requires a retry or withdrawal response. Route changes check alias conflicts and redirect loops. They never overwrite another item's route.

A schedule names its exact revision and a UTC due instant, while the editor displays the selected timezone and resolves daylight-saving ambiguity explicitly. Editing a later draft does not change the scheduled payload. Rescheduling or canceling advances the schedule generation. A leased worker verifies the generation, current state and applicable authorization policy inside the publish transaction. A revoked publisher or invalidated revision leaves a visible failed schedule requiring intervention. Concurrent workers and retries produce one committed transition. An already completed schedule returns its recorded outcome.

A first publication requires the same unpublished state at registration and execution. Publishing early and then withdrawing also invalidates the launch. At withdrawal the Desk can cancel the pending launch or explicitly keep it against the new generation. A stale launch fails with `edition_changed`. A replacement targets an exact live revision and generation. For older clients that omit `action` on an open-ended schedule, an existing live edition is pinned as a replacement when the schedule is created. A later draft save alone does not invalidate either action.

Quick Edit leaves existing schedules in place. Open the full editor to change their revision, visibility, path or end time. Bulk Private skips items with pending schedules. Review any conflicting scheduled action before authorizing a campaign. Authorization requires explicit acknowledgement of each pending generation it will replace.

The desk uses the browser's time zone. If a local minute occurs twice when clocks move back, the editor chooses the first or second occurrence by UTC offset. For example, 01:30 in New York can mean 05:30 UTC or 06:30 UTC on the same date. A minute skipped when clocks move forward cannot be scheduled. The saved schedule displays its offset and time zone when reopened.

An uploaded picture stays private until somebody with an unrestricted `media` grant for its garden releases its public copy. An article can go live before that, and visitors then do not see the picture. Pressprout never releases a copy on its own, so it says what is missing:

- **Desk** asks before it publishes, schedules or approves an agent's request. **Prepare and continue** releases the pictures, **Continue without them** publishes anyway. An account that may not release a picture sees its name and whom to ask. A new preview link lists the pictures that visitors would miss, and the list screen names the articles after a bulk publication.
- **The answer to a publication** holds `unprepared_pictures`, for a session, a key and an agent. Each entry has the `version_id`, the `placement` (`cover` or `content`: text, galleries and reusable sections), `can_prepare` and, when the account sees the file in the library, its `name`. An agent's request for approval carries the same list.
- **A saved schedule** has the warnings `cover-not-prepared` and `content-pictures-not-prepared` in `warnings`. Prepare the pictures before the due time.
- `GET /api/v1/content/{id}/revisions/{revision}/unprepared-pictures` lists them for any readable revision.

Outbox consumers handle cache invalidation, search indexing, mail and webhooks after commit. Delivery can repeat, so consumers deduplicate by event ID and retain retry state. Local projections apply events idempotently. External effects can still repeat after an ambiguous acknowledgment unless the remote system enforces the same idempotency key. Record that ambiguity rather than promising exactly-once delivery. No external integration calls occur inside the publication transaction. SQL traffic may use a network connection. See the [transactional outbox pattern](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html).

Unpublish atomically advances the durable publication generation and the affected dependency generations, removes public eligibility, listing membership and canonical delivery, records the audit transition and inserts a `content.unpublished` event that carries the new generation. It retains revisions and file versions. The site must define whether an old URL returns 404, 410 or an explicitly configured redirect. It must not continue delivering stale protected content while waiting for a worker. Trash performs the same public withdrawal and cancels schedules as part of its transition.

A visibility change keeps the published revision, advances the generation and emits `content.published` again with the new `visibility`. A consumer that serves anonymous readers treats any visibility other than public as a withdrawal. Every public-state transition therefore produces exactly one of the two events, and no consumer has to infer a transition from a missing one.

## Password-protected articles

A publisher can set a reader password on the current private edition of a post, page or custom content type. Reusable sections have their own approval workflow. Private visibility by itself keeps the edition out of anonymous delivery. An active password makes its canonical route show a challenge without the article title or body. After a successful submission, the browser gets an HTTP-only cookie scoped to the article route for up to 24 hours. The cookie grants access to the selected published revision on that site and host.

Changing or removing the password invalidates existing reader cookies. Republishing, changing visibility, moving the canonical publication, or withdrawing the edition retires its password policy. Set a password again on any replacement private publication that readers should be able to open. A draft save leaves the protected edition and its reader access intact.

The protected view renders the active theme's HTML, local styles, fonts and images. Its content security policy blocks script execution and external resources. Use ordinary links and HTML controls for navigation on protected pages. The edition supplies its locale, layout and template menu. Menu links and theme fields resolve article targets against current public editions. Only approved pinned sections appear. Featured, inline and gallery images use approved renditions scoped to that revision and placement. Original media and separate protected downloads retain their own authorization. The protected page omits public SEO metadata, stays out of public listings, search, feeds and sitemaps, and sends private, non-cacheable responses.

## Authorization and private preview

### Contribution forms

Each accepted submission records the form key and version, destination type, retained schema, locale and submitted values. The desk reads field labels from that historical schema. Changing the form’s title, language or selected fields affects future submissions. [Receipt review and promotion](../internal/storage/form_review.go) · [Form validation](../internal/storage/forms.go)

Creating a draft requires submission-review and article-editing rights for its destination. The database locks the receipt, checks the current schema, validates the answers and commits a native block document and its receipt link together. Retries check the current grant and recover the same article. Field label changes and new optional fields allow promotion when the full draft validates. If required values are missing or a schema change makes the saved answers incompatible, the receipt stays available for an editor to consult when drafting manually. [Storage workflow](../internal/storage/form_review.go) · [Authenticated API](../internal/httpapi/form_submissions.go)

An editor with preview access can issue a private link for one Flexible Content row in a saved revision. The grant binds the row's stable ID, revision, locale and managed theme selection. The selected layout and its container ancestors must be visible to themes under both the saved and current field schemas. The standalone page exposes the selected row's approved descendants. Its gallery routes verify membership in that row on every request. Saving or reordering rows in a later revision preserves the earlier link's selection. [Theme partial contract](themes-and-modules.md#flexible-content-row-partials) · [Storage contract](../internal/storage/flexible_preview_fields_test.go)

Fields have no permissions of their own. An account that can edit an article's content edits every field of it; the public theme still follows each field's **Public in themes** setting. The WordPress compiler imports fields that ACF or ACF Extended restricts to roles for every editor and reports each restriction as `presentation_not_transferred` with the reason `field_permissions`. [Import contract](../internal/importer/acf_permissions_test.go)

### Article access

Roles group area capabilities: content, SEO, publishing, media, menus, taxonomy, discussion, forms, themes, analytics, downloads, users and settings. Each holds its whole area, and reading and previewing drafts come with content, SEO or publishing. Article access checks cover site, content type, owner, locale and workflow state. Downloading protected files needs a download entitlement of its own. Background operations apply the same access rules.

List authorization and object action authorization are separate requirements. Search, counts, archives, relationship pickers and pagination apply visibility predicates before producing results. The action service then rechecks the specific target and transition. Hiding an admin button is insufficient. Permission changes invalidate relevant authorization state promptly, including active sessions and previews.

A preview authorizes an exact content revision, locale and theme generation. Use a short-lived, revocable credential scoped to that preview. Do not put the editor's general session token in a URL. Render through the public presentation path with private, non-cacheable responses and no search indexing. Draft media use the same scoped authorization. The preview response blocks scripts, forms and framing on both shared and dedicated origins. Operators can give the desk a separate hostname to isolate it from scripts on published pages. Preview access does not grant a protected file download unless its policy explicitly permits it.

For an article reference field, the desk searches active drafts within the same grants used to open articles. It resolves saved titles in batches of up to 100 distinct IDs. A draft write validates new selections in its transaction. The transaction locks articles in UUID order, takes a write lock on the source and shares read locks on the targets with other editors. An editor can retain an existing selection by keeping its field occurrence and enclosing row identities, including when moving the row up or down. Copying that selection into another row requires access to the target. A target moving to Trash prevents new selections while the retained revision keeps the original UUID. [Article picker](themes-and-modules.md#related-article-fields)

### Example site roles

Each site account holds one role—built-in or custom—optionally narrowed to one language. Templates, module registrations and public forms can request operations only with the caller's effective authority or an explicitly declared, restricted service identity.

| Principal | Example grant | Acceptance boundary |
| --- | --- | --- |
| Visitor | Read a published public page | A private file on that page still requires a download entitlement. |
| Translator | Read and update assigned English editorial content, preview its drafts | A request to publish or change the Ukrainian version fails even through a direct API call. |
| Publisher | Publish, schedule, withdraw and restore assigned content | Installing an executable module requires a separate operator grant. |
| Theme manager | Edit a theme's design tokens (Appearance → Customize), preview and activate an operator-installed theme, with the `themes` capability | Installing a package or altering the theme source requires the local CLI. |
| Developer | Inspect diagnostics for the assigned site | Trace access confers no right to private field values or secrets. |

The desk manages one or more scoped grants per site account. Site administrators (or Garden Admins within their own gardens) can narrow each grant by garden, language, content type, and optional expiry date. Replacing grants checks the current account version and expires active sessions. The change and its audit event commit together. A competing operator must reload the account after a version conflict. Submitting the identical grant set with its current version preserves existing sessions and history. [Manage site access](guides/security-and-access.md#1-roles-21-capabilities--multi-grant-scoped-access)

In a two-session Chrome exercise on PostgreSQL 17, the administrator changed a signed-in editor to a Ukrainian translator. The old cookie received HTTP 401. After signing in again, the translator saved a Ukrainian draft. The English draft was absent from the list and its direct URL returned HTTP 404. A publish request for the Ukrainian article returned HTTP 403. The administrator could inspect the previous and new grants in the desk. [HTTP acceptance](../internal/httpapi/user_admin_integration_test.go) · [Desk regression](../admin/test/users-browser.mjs)

## REST outcomes

The API exposes the same transitions and invariants as the editor. Exact endpoint spelling is an API-design task. These outcomes are required. Use a documented conditional-write token such as an ETag with `If-Match`, and never reinterpret a failed condition as an unconditional write.

A refused request (HTTP 409 or 422) carries `reason` when the server knows what stands in the way, and `field_key` when one field is meant, such as `path` or `term_ids`. `title` repeats the reason. `type` stays the stable code that programs should compare; the words can change.

Endpoints live under a versioned prefix such as `/api/v1` and are described by one OpenAPI document. Contract tests and the admin's typed client are checked against that document, and a breaking change needs a new prefix. Lists use keyset cursors with a clamped page size. Errors are problem details with a stable `type` and, for validation, the field and row paths. [OpenAPI](https://spec.openapis.org/oas/latest.html) · [Problem details, RFC 9457](https://www.rfc-editor.org/rfc/rfc9457.html)

| Operation or failure | Required outcome |
|---|---|
| Create or save draft | Return content ID, new revision, schema version and current concurrency token. Creation returns 201, an accepted synchronous update 200. |
| Invalid fields or block structure | 422 with stable field/row paths and machine-readable errors. Commit no partial revision. |
| Missing required write condition | 428 when the endpoint requires a precondition. |
| Stale `If-Match` | 412 with the current authorized token. Clients preserve their unsaved work for reconciliation. |
| Route or workflow conflict | 409 with a stable reason and authorized conflict details. |
| Publish, unpublish or restore | Return the committed resulting state and revision references. Do not claim success before commit. |
| Create schedule | Return the schedule identity, generation, exact revision and due instant. Distinguish registration from completed publication. |
| Anonymous or invalid credentials | 401 where authentication is required. |
| Authenticated but forbidden | 403, or consistently concealed 404 for objects whose existence must remain private. |
| Rate or size limit exceeded | 429 with `Retry-After`, or 413 for an oversized body. The limit applies before any work is done. |
| Public content lookup | Return only published eligible snapshots. Missing or withdrawn content follows the configured 404/410/redirect policy. |
| Conditional public read | 304 only after the visibility gate, against a validator derived from the current generations. A withdrawn item gets its configured 404/410/redirect and never 304. |

Responses never serialize forbidden fields. Collection counts and error details must not disclose private object existence. Mutating cookie-authenticated requests require CSRF protection. Publish retries use a documented request identifier or conditional transition result, so a lost response can be reconciled without publishing an unintended later draft. HTTP semantics follow [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110.html). The required-precondition response is defined in [RFC 6585](https://www.rfc-editor.org/rfc/rfc6585.html).

## Routes, SEO and cache correctness

Each translation has a private primary SEO focus phrase and up to 32 related targets. Each target has its own variants. A reader of that draft may inspect the groups and an editor may change them. One private version covers all groups. Two editors who change them concurrently must reconcile the saved selection before retrying. The desk evaluates the working copy locally and counts each target’s variants in the article's language. The public article, keyword index and passage encoder use the published content independently of the editor’s targets. [Check focus phrases](storage.md#editorial-focus-phrases) · [Private HTTP contract](../internal/httpapi/seo_focus_integration_test.go)

Editors can update search, Open Graph and Twitter text overrides, `noindex` and `nofollow` across a filtered list of drafts. Each article uses its own strong version precondition. A changed value creates one revision. Submitting the same effective values against the current version preserves that revision. A conflict returns the latest authorized metadata for the editor to compare. The saved body retains its other blocks, including opaque imported content, and keeps its existing field schema, references, terms and translation edition. Public rendering continues to use the selected published revision. [Bulk editor](storage.md#bulk-draft-seo) · [Storage contract](../internal/storage/editorial_seo_test.go)

Generate permalink segments from a declared site/locale policy and keep display titles independent. Use the same path validator at publish, import and request resolution. Decode and validate path segments once, normalize Unicode to NFC, preserve the canonical spelling and compare normalized keys by byte value. Give generated slugs a deterministic casing policy. Reject ambiguous separators, invalid encodings and reserved admin/asset/platform paths before writing routes. Inside storage, each host serves its default language at `/` and every other language below `/<tag>/` without trailing slashes (except at `/`), and previous paths are registered explicitly when slugs change. The unified address layer (`internal/address`) translates stored paths into public URLs: non-default languages can carry an optional short URL address code (for example `/zh/` for `zh-Hant-TW`, with the full tag and former codes redirecting with HTTP 308), and a site-wide trailing-slash switch (on by default in Permalink settings) appends `/` to public pages, homepages, archives, taxonomies and search while leaving files, feeds, media and `/_pressprout/` routes without a slash, keeping old addresses working through 308 redirects. [Unified address layer](../internal/address/address.go) · [Language layout](../internal/storage/language_layout.go) A move in the [page tree](#page-tree-and-site-sections) changes no path in any language, so it reserves no routes and cannot fail on a route conflict.

`routes` resolves the site, locale and content identity. A join to `published_items` supplies the public revision and generation. `published_items` supplies public archive and feed facts from the current selection for each item. Public search and relationship resolution independently verify each target's visibility.

Each content type can carry a permalink template, for example `/{locale}/{base}/{slug}`, where `{locale}` is the language prefix (left out in the host's default language), `{base}` is the type's archive slug or its key and `{year}`, `{month}` and `{day}` come from the site's time zone. The template only suggests a path: the Publish box offers it, and an import publishes at it when the operator asks and the mapping names no `publish_path`. Nothing rewrites a published path. Moving an article to the suggested path is an ordinary publication, which keeps the old path as a 308 redirect. [Permalink settings](storage.md#general-settings-type-archives-and-import-jobs)

A type's archive lists its published articles per locale at `/_pressprout/{locale}/archive/{namespace}/{key}` until an operator turns it off or gives it a slug. With a slug it lives at `/{slug}` in the host's default language and `/{locale}/{slug}` in the others, and the fixed address answers with 308. Changing the slug keeps a 308 redirect from each former slug to the current archive. Turning the archive off makes its addresses answer 404 and removes the type step from breadcrumbs. Such a change advances the site's `settings` generation, because detail pages link to the archive, and every locale's `content` generation, because archives and listings change, in the transaction that saves it. Article routes take precedence: a slug cannot claim `/{slug}` or `/{locale}/{slug}` while any article route uses it, and publication cannot claim an enabled archive's address. [Storage contract](../internal/storage/type_archive_test.go)

A single head composer owns the canonical link, robots directive, social metadata and the identity of each node in the connected JSON-LD graph. It applies site defaults, content-type defaults and then the explicit localized overrides of the published snapshot. The site's default social image and organization logo are served under `/_media/site/` only while the site SEO settings name them and an operator-approved public rendition exists; an article's featured image wins over the default image, except an [SVG cover](storage.md#svg-renditions), which social cards cannot show: the default image stays in `og:image` and `twitter:image` while the SVG remains in the JSON-LD `image`. The default social image and the organization logo must be raster versions. Title patterns place the article title with `{title}`, the site title of the page's language with `{site}` and the configured separator with `{sep}`; without a site title, `{site}` and the separators beside it drop out. A content type can add robots directives to all its articles (they join the article's own; neither lifts the other's) and choose its structured data type (`Article` by default, `BlogPosting`, `NewsArticle`, or `WebPage` without an article entity). Site-level meta tags, today the webmaster verification codes, are one contribution point written into every public article and archive head. Modules register contributions by a stable key, and a contribution that conflicts with a reserved key fails validation. A theme places the composed head in its base layout. Template validation and the theme fixtures check that it is present exactly once.

On a published article the built-in theme links back to the locale's article archive and the registered content type's archive. An article placed in the page tree follows its published parent pages instead, and an article whose type a site section claims goes through that section's root page; neither shows the type archive step. For those two, when Reading settings choose a homepage for the language, the trail starts at that home instead of the article archive. The last step displays the title of the published revision. It follows the article's canonical route even when the permalink has a different hierarchy. The same sequence forms a `BreadcrumbList` linked from the `WebPage` node. Private previews link to public ancestors and show the unlinked draft title. They omit structured breadcrumb metadata. A custom article entry opts in by rendering the host's breadcrumb helper. [Theme authoring](themes-and-modules.md#presentation-data-and-helpers) · [Google breadcrumb guidance](https://developers.google.com/search/docs/appearance/structured-data/breadcrumb) · [Schema.org BreadcrumbList](https://schema.org/BreadcrumbList)

An editor can give a translation its own search, Open Graph and Twitter titles and descriptions. An empty Twitter override follows Open Graph. The advanced crawler settings accept `nofollow`, `noarchive`, `nosnippet`, `noimageindex`, `notranslate` and limits on text, video and image previews. Clearing a numeric limit leaves the directive unspecified. Zero explicitly forbids the corresponding preview and −1 allows any length. Public HTML and the `X-Robots-Tag` response header use the same directives from the published revision. A change to that header updates the HTTP validator even on themes that omit metadata. Private previews keep their own crawler restrictions. [Google robots directives](https://developers.google.com/search/docs/crawling-indexing/robots-meta-tag)

Sitemaps exclude drafts, private and noindex items, and every article of a content type the SEO settings mark `noindex`; such articles also leave feeds and language alternates and send `X-Robots-Tag`. The public `/robots.txt` belongs to the site: its SEO settings hold the rules, and the file adds one `Sitemap` line per sitemap index the host serves. Language alternates contain only eligible published translations, with reciprocal and self references where applicable, and `x-default` names the edition in the host's default language. Publishing or withdrawing one locale advances the `alternates` generation of its translation group, so sibling pages stop matching their cached output. See [Google localized URL guidance](https://developers.google.com/search/docs/specialty/international/localized-versions).

With article image delivery enabled, the host's robots file advertises a separate image sitemap at `/sitemap-images.xml`. Follow its shard links to find the eligible public rendition URLs for each canonical article. Image selection comes from the live edition. Gallery fields must permit theme access in both the saved and current schemas. A newer draft takes effect when published. Publishing `noimageindex` removes the edition from image discovery and preserves its eligibility for the ordinary sitemap. Revoke the rendition's approval to withdraw its public file URL.

Each article contributes up to 1,000 unique image URLs, starting with its cover, followed by inline images and then galleries. Each category uses deterministic media-version order. A theme can choose which of these images to display. [Google image sitemap format](https://developers.google.com/search/docs/crawling-indexing/sitemaps/image-sitemaps)

When a WordPress revision retains an original publication date, RSS `pubDate`, Atom `published` and Article JSON-LD `datePublished` expose that date in UTC. Atom `updated`, Article JSON-LD `dateModified` and sitemap `lastmod` use the local publication action time. Other articles keep the date of their first public publication through every later one, or the original date given to `content publish`, so an edit changes the modification date and leaves the article in its place in archives and feeds. The Atom feed's own update date is the latest modification among the entries it includes. Editing a draft leaves public dates at the selected revision.

Schema 368 stores the original public date on the item so a private interval or withdrawal cannot change it. Migration 369 uses the current public edition when available, then the recorded first release for native posts. A hidden item without either source has no recoverable date. Supply the known date on its next public release if ordering matters. Downgrading past 368 drops the retained dates. Keep a verified pre-upgrade backup before changing versions.

Publication is what moves the cache. The transaction that changes public state advances the item's publication generation and the dependency generations for the listings, alternates and menus it affects, so every cached page that read them stops matching at commit. Every delivery path reads the current generations and access policy before it serves a cache hit. Withdrawn content is therefore never exposed while an invalidation worker is delayed. Authenticated, personalized, private, preview and debug output never enters the anonymous cache, and protected files are never cached as public assets. An external CDN serves public HTML only under the strict revalidating policy or under a bounded delay the operator has accepted. Keys, the gate, dependency scopes and HTTP policy are specified in [Caching](platform-services.md#caching).

### Custom host page metadata

Use [`host.RunWithMetadata`](../pkg/host/host.go) for a site whose public descriptions depend on data outside the published revision. Existing `host.Run`, `host.RunWithOptions` and `host.Options` callers need no changes. The callbacks belong to one invocation. A module can supply the Go functions and the host chooses whether to register them. A theme renders `{{.Head}}` once, as usual. The initial HTTP response contains the complete metadata.

For example, this host uses the localized search description for a resource's WebPage and social cards. The `options` argument keeps any compiled modules and the site's Desk bundle.

```go
import (
    "context"
    "os"

    "github.com/RCooLeR/Pressprout/pkg/host"
    "github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

func run(ctx context.Context, options host.Options) error {
    hooks := metadata.Hooks{
        Page: func(_ context.Context, page metadata.Page) (metadata.Overrides, error) {
            if page.TypeNamespace != "library" || page.TypeKey != "resource" {
                return metadata.Overrides{}, nil
            }
            text := page.Resolved.Description
            if text == "" {
                return metadata.Overrides{}, nil
            }
            return metadata.Overrides{
                OpenGraphDescription: &text, TwitterDescription: &text,
                WebPageDescription: &text,
            }, nil
        },
    }
    return host.RunWithMetadata(ctx, os.Args, os.Stdout, options, hooks)
}
```

The [typed API](../pkg/host/metadata/metadata.go) supplies the site, host, content and type IDs, type namespace and key, revision, locale, published title, decoded path, canonical URL, publication and update times and the UTC render instant. The HTML canonical includes any eligible editorial target. `Resolved` contains the final titles, descriptions, schema type and robots directives after site, content type and localized defaults.

| Override | Effect |
| --- | --- |
| `Description`, `OpenGraphDescription`, `TwitterDescription` | Set the three meta tags independently. A nil pointer keeps the resolved text. A pointer to an empty string omits that tag. |
| `WebPageDescription`, `WebPageDateModified` | Change the existing WebPage in the connected JSON-LD graph. The same pointer rule applies. A zero time leaves the date absent. Article text, publication dates, links, breadcrumbs and publisher stay intact. |
| `SitemapLastModified` on `Hooks` | Set `lastmod` independently for each eligible URL in an ordinary sitemap shard. The callback receives the listed URL and edition identity. A zero time keeps the publication update clock. The callback never changes membership, image or news sitemaps, or feeds. |

Supply plain text. Pressprout escapes each value in its HTML or JSON context and formats dates as UTC RFC 3339. A CMS Page assigned to a posts or typed archive can customize its three descriptions. That listing has no WebPage node. Private previews, password-protected pages, redirects and standalone collections skip the page hook. Errors fail the affected response without returning stale HTML or a partial sitemap. Keep callbacks concurrent, cancellation-aware and independent of the visitor. For large shards, use an indexed or in-memory snapshot so each URL needs only a cheap lookup.

#### Daily schedules and real changes

The [regional schedule example](../examples/schedulemetadata/schedules.go) maps English and Ukrainian content IDs to the same regional key. A host like Kahanets can supply its own `latest` function and mapping.

```go
// Import "github.com/RCooLeR/Pressprout/examples/schedulemetadata".
hooks, err := schedulemetadata.Hooks(regions, latest)
if err != nil {
    return err
}
return host.RunWithMetadata(ctx, os.Args, os.Stdout, options, hooks)
```

The importer compares the public schedule with its previous committed state. When the schedule changes, store the new version and its actual change time together. A successful poll with identical data leaves both values alone. Use that time for `WebPageDateModified` and, optionally, sitemap `lastmod`. To keep publication-based sitemap dates, leave `hooks.SitemapLastModified` nil.

Use `page.RenderedAt.In(kyiv)` for today's date and construct the next local midnight with `time.Date` in `Europe/Kyiv`. A local day can last 23 or 25 hours. Return that midnight as `ExpiresAt` and the snapshot's key and version in `Dependencies`. The [HTML cache](platform-services.md#caching) checks both before reusing the response. At midnight the wording changes even if the schedule stays the same. A real change during the day refreshes both editions on the next request. Neither clock depends on the last visit.

### Pages printed by the site's own code

A site with a design system or charts in Go can print its pages inside Pressprout, with [`host.RunWithHooks`](../pkg/host/host.go). It needs no second program in front. Pressprout still decides what is published, where it stands and who may see it. The theme renders the page as usual, and `Print` turns that output into the page to send. A theme for such a site can hand over its data as JSON, with the fields that its template chooses.

```go
hooks := pages.Hooks{
    // The list of news is read again when something was published.
    Handler: func(_ context.Context, site pages.Site, next http.Handler) (http.Handler, error) {
        news.Client = &http.Client{Transport: pages.Transport(next)}
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            if err := news.Refresh(r.Context(), site); err != nil {
                http.Error(w, "Please try again.", http.StatusServiceUnavailable)
                return
            }
            if r.URL.Path == "/search/" {
                news.Search(w, r)
                return
            }
            next.ServeHTTP(w, r)
        }), nil
    },
    Print: func(ctx context.Context, page pages.Page) (pages.Printed, error) {
        html, version, err := news.Print(ctx, page)
        return pages.Printed{HTML: html, ContentVersion: version}, err
    },
}
return host.RunWithHooks(ctx, os.Args, os.Stdout, options, host.Hooks{Pages: hooks})
```

| Hook | What it does |
| --- | --- |
| `Print` | Gets each article page, password page and private preview with its `Kind`, identity, public address and the visitor's query. Returns the complete HTML. `Missing` answers 404. An error or a panic answers 503 and is logged. Keep `{{.Head}}` and the consent and measurement slots of the theme in the page. |
| `Handler` | Wraps the public site once, for addresses of its own such as a search or its style sheets. It stands behind the address and IP rules and the maintenance mode. The desk, its API, agents and previews never pass it. |
| `Site.ContentVersion` | Changes with every publication, withdrawal, move, menu, category, picture and site setting, also when the worker or another server made the change. It costs one small read. |
| `pages.Raw` | Marks a request of the host's own code to `next`. Pages come as the theme rendered them, and the [public content API](public-content-api.md) answers even while its module is off for visitors. Send such requests with `pages.Transport`, which needs no network. |

Pressprout [caches](platform-services.md#caching) a printed page like a page of the theme, until the page itself changes. If it shows lists, counts or menus, return the `ContentVersion` at which your code read them. The copy is then used until the next change. A version that lags behind is never kept. `Dependencies` and `ExpiresAt` work as for [page metadata](#custom-host-page-metadata). Pages with a query are never cached.

`Print` must not request pages from the same server, because it holds one of the limited places for rendering. Read what it needs in `Handler` or in the background. Run private previews on the public origin if your pages load style sheets from an address of your own. Archives, term pages, the page for a missing address and the language chooser stay with the theme; `Handler` can answer or change them.

## Bilingual resource acceptance scenario

Copy a saved [email section](platform-services.md#design-a-notification-email) into the English and Ukrainian publication notifications. Edit the Ukrainian copy and check that the English preview and the saved pattern stay unchanged.

Schedule an [announcement](guides/platform-features.md#announcements) for the Ukrainian resources path, including subpages. Check that its English counterpart and both private previews omit the message. Confirm that moving a general notice above the scheduled one changes the first public match.

During live editing, delay a saved revision response while the other editor types. The merge must use the draft current when the response arrives. An older response must never replace a newer revision. A change received during a save or recovery is fetched again when that operation finishes.

Create a resource type with title, native body blocks, an ordered related-resources repeater, translated summary, shared document identity and a protected PDF attachment. English and Ukrainian items share a `translation_group_id` and initially publish revision 3. The PDF is an immutable private file version, served through an authorized download service. Knowing its storage path grants no access.

With English as the host's default language, the initial public paths are `/resources/field-guide` and `/uk/resources/polovyi-posibnyk`. An English translator saves revision 4 with a new title, slug and PDF version while Ukrainian remains at revision 3. A publisher previews English revision 4 and schedules that exact revision. The translator then saves revision 5. At the scheduled instant, revision 4 publishes at `/resources/revised-field-guide`. Its new canonical route, public listing, SEO and file reference become visible together. Revision 5 remains a draft. The old English path redirects according to the route-change policy. The Ukrainian path remains unchanged. Restoring revision 3 creates revision 6 as a draft before a publisher chooses to publish it.

The [bilingual publication timeline](../internal/app/bilingual_timeline_test.go) exercises the central sequence on a restored database with two HTTP servers and a separate worker. It checks the private preview, search, archive, canonical redirect, restored draft and a conditional request after withdrawal. The revisions pin immutable file references. The fixture explicitly provisions download packages for the selected versions and verifies range delivery and generation-based revocation on both servers.

Acceptance requires the following evidence.

- Before the schedule fires, English public detail, archives, search, SEO and downloads all resolve revision 3. Private preview alone renders revision 4.
- A second editor's stale save fails without data loss. An unauthorized translator can neither publish nor discover unassigned private items through counts, search or relationship pickers.
- Reordering nested rows, renaming a field and loading a historical schema preserve values and row identities. Client and server validation agree, including frontend form submissions.
- A shared-field draft change leaves both published locales unchanged. Independent publication adopts only the selected shared version.
- Two simultaneous route claims produce one success and one conflict with no partial listing or redirect changes. A canceled or superseded schedule cannot publish.
- A worker restart after commit can repeat outbox delivery without repeating local projection effects. External integrations demonstrate deduplication where supported and expose ambiguous delivery where it is not. No response mixes article and metadata revisions.
- A draft, preview or unauthorized file URL never enters public cache, sitemap or language alternates. Range requests check the current public selection or the private grant according to the download policy.
- With [custom host metadata](#custom-host-page-metadata), verify both locales in raw HTML, including a conditional request at local midnight and one after a source change. Check that the WebPage clock stays fixed across midnight and default hosts retain their original graph and validators. [HTTP tests](../internal/httpserver/page_metadata_test.go)
- With [pages printed by the site's own code](#pages-printed-by-the-sites-own-code), a publication changes the lists on every other cached page with the next request, a failure answers 503 without details, and no visitor receives the output of `pages.Raw`. [HTTP tests](../internal/httpserver/page_printer_test.go), [site test](../internal/app/site_printed_pages_test.go)
- Unpublish and permission revocation block delivery despite delayed cache/index workers. Restoring history neither resurrects a schedule nor bypasses current access policy.
- A second instance that holds the page warm stops serving it on the first request after withdrawal, and a conditional request with the old validator does not receive 304. A menu edit and a sibling-locale publication each change the cached pages that declared that scope. A page that declared neither keeps its entry.
- Publish one eligible resource version at a stable package URL. Verify that adding a replacement does not publish it. Switch versions explicitly and verify anonymous full and range responses at the same URL. Withdraw the link and confirm that a private grant still follows its own policy.
- The same behavior holds on each supported database engine. These are release acceptance criteria, not recorded test results.

## Public author credits and tag consolidation

The library owner is the staff account responsible for an article. In the content type's field editor, choose **Add author credits** and save the schema to add an optional public text area. Enter names in display order, one per line. The default theme displays the saved `author_credits` field below the title. A custom theme can read it from `.Content.Fields`. Ownership transfers leave revision content unchanged. Preview changes and publish when ready.

On a tag's edit screen, choose **Merge into** and select a different tag in the same language. Review the article, schedule and menu counts before confirming. The merge replaces the source tag separately on each current draft, live edition and scheduled publication. Existing menu links point to the destination. The source localization, archive addresses, aliases and field values are removed. Other languages keep their own terms. If the destination or usage changes, reload the tags and review again.

## Subscriptions by content type

A public type archive advertises feeds at `/_pressprout/{locale}/feed.atom/{namespace}/{key}` and `/_pressprout/{locale}/feed.rss/{namespace}/{key}`. Type and locale selection happen before the feed item limit. Each Atom subscription keeps its identity across entry URL changes. Publication and withdrawal times are recorded by type and locale so that a newly empty feed can still signal a change.

## Gardens

A site can organize independent publishing areas called **gardens** inside one Pressprout installation and one public domain. Every site starts with a **main garden** at `/`. Additional gardens live at a one- or two-segment public prefix (such as `/patents` or `/patents/awards`), either as a top-level garden or nested one level beneath a top-level garden.

Each garden has its own languages, default language, allowed content types, page tree, published route namespace, type archive slugs, and sitemaps (`/patents/sitemap.xml`). A garden chooses how non-default language codes combine with its prefix (`segments_before_language`: `0` for `/ja/spring/...`, `1` for `/patents/ja/...` or `/patents/ja/awards/...`, `2` for `/patents/awards/ja/...`), and requests using another valid order permanently redirect (`308`) to the configured canonical form.

Renaming a garden's address records its previous prefix as a former address so visitors receive a `308` redirect to the new location (cascading to child gardens) until an administrator clears former addresses. Closing a garden returns `404` on both its current and former addresses — and on any nested child garden — without deleting content; reopening restores public delivery immediately. Gardens are managed through **Settings → Gardens** and the `/api/v1/gardens` endpoints.

### Turn a section into a garden

A section of the main garden can become a garden at its own address, and every old address keeps working:

1. Create the garden with an address for the time in between, such as `products-move`, and with the languages of the section.
2. Move the pages into it, up to 200 groups at a time. Enter `/products` under **Leave out this start of the address** (`remove_path_prefix`), so that `/products/pump` becomes `/pump` in the garden. The old addresses redirect.
3. In **Settings → Reading**, choose the page of the section as the start page of the garden, in each language that has one.
4. Change the address of the garden to `products`.

In step 4 the garden takes over the redirects that lead to its own pages. The redirect of a page that has the same address again goes. Everything else at or below the address would disappear behind the garden: pages, redirects to pages of other gardens, prefix redirects and [redirect rules](#redirect-rules). The change is refused while something of that kind is left, and the answer lists it (`conflicts`, at most 100 of `conflicts_total`). Remove or move it, then try again. Creating a garden checks the same.

### Redirect rules

A redirect rule (`/api/v1/redirects/external`) leads an address or everything below it (`/old/*`) to a complete `https://` address or to a path. A path starts in the garden of the rule. With `target_garden_id` it starts in that garden and follows it when the garden gets another address, so the same rule works on a test site and on the live site. `/*` as target passes the whole rest on: `/manuals/*` to `/*` in a garden leads `/manuals/pump` to the page `/pump` there. The account needs the right for redirects (`seo`) in the garden of the rule. A closed garden answers 404 there as everywhere. A garden with its own host has no address on this site, so use its complete address. A garden cannot be deleted while a rule leads into it.

## Configurable site limits

Site operators can tune operational, editorial, media, MCP, security, and cache ceilings from **Settings › Limits** (`GET/PUT /api/v1/settings/limits`) without rebuilding or restarting the server. Settings are validated against server-enforced safe bounds, persisted in `site_limits_settings`, applied live to in-process caches and concurrency gates, and synchronized across serving processes every five seconds. Media renditions support up to 4K (`4096 px` longest edge, `200 MP`, `2048 MiB` max upload), HTML and image-variant caches resize and evict live, and session/unlock/retention periods adjust on the fly.
