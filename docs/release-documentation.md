# Release documentation bundles

Pressprout can validate and package release documentation without a database or running site. A bundle contains a topic inventory and independently authored language editions. Software release, documentation revision and source commit are separate fields so a documentation correction can describe the same software release.

The core repository owns the release documentation sources. A consuming site can prepare ordinary content packages from those sources and import them into a Documentation content type. Validation and packaging work offline; the existing content package importer saves native drafts. Publication remains an editorial action.

## Validate and package

From a built Pressprout executable:

~~~sh
pressprout docs validate --file documentation-source.json
pressprout docs bundle --file documentation-source.json --output documentation-bundle.json
~~~

Both commands validate the full input. The default authoring mode permits a subset of the shipped languages and missing editions. It still requires valid native content, declared topics and languages, matching facts pins, and an accepted review status on each supplied edition.

To check all the editions promised for this release, run both commands with the release flag.

~~~sh
pressprout docs validate --file documentation-source.json --release-ready
pressprout docs bundle --file documentation-source.json --output documentation-bundle.json --release-ready
~~~

Each topic must have an `approved` edition for every language in `required_locales`. Choose a nonempty set of supported languages and review that list as part of the release. An English-only catalog can pass once all English editions are approved. Adding `uk` makes a missing, stale or unapproved Ukrainian edition block that release. Files outside the catalog never enter the bundle. The languages available in Desk and on the public site remain independent of this choice.

Commands return a JSON receipt containing `software_release`, `docs_revision`, `source_commit`, `sha256`, topic/edition/language counts, `release_ready` and `review_basis`. The basis is `declared-statuses`: neither the validator nor its receipt verifies human review, the truth of a facts packet, correspondence with a Git tag, or language quality. These are release-workflow checks. Even without the flag, a structurally complete approved bundle reports `release_ready: true`.

The bundle command creates a new file and refuses to overwrite an existing destination, including its own input. It writes and syncs a private temporary sibling, then publishes it using a hard link that cannot replace the destination. The output filesystem must support hard links. An ordinary failure leaves the existing output untouched; a process crash can leave a temporary sibling for the operator to inspect. This is atomic file visibility, not a backup or a guarantee of directory durability after power loss.

Validation completes before any output is created. The commands do not need deployment credentials and do not make network calls.

## Author sources in the core repository

Keep the authored catalog, facts and editions under a source directory, for example `docs/site/`:

~~~text
catalog.json
facts/get-started.first-article.json
locales/en/get-started.first-article.json
locales/uk/get-started.first-article.json
~~~

The catalog lists every source file explicitly. This draft example requires English and Ukrainian but only lists the existing English edition; it can be assembled in authoring mode and fails the release gate:

~~~json
{
  "format": "pressprout.documentation-source",
  "version": 1,
  "software_release": "next",
  "docs_revision": 1,
  "required_locales": ["en", "uk"],
  "topics": [{
    "id": "get-started.first-article",
    "facts": "facts/get-started.first-article.json",
    "editions": [{"locale": "en", "file": "locales/en/get-started.first-article.json"}]
  }]
}
~~~

Each facts file has a strict shape:

~~~json
{
  "format": "pressprout.documentation-facts",
  "version": 1,
  "topic_id": "get-started.first-article",
  "facts": [{
    "id": "save-before-publish",
    "statement": "Save a draft before publication.",
    "evidence": [{"path": "docs/publishing.md", "locator": "Publishing"}]
  }]
}
~~~

Facts require unique stable IDs, nonempty statements and evidence references. Evidence paths identify relative repository files; locators identify the relevant symbol or section. The assembler checks their shape, not whether a file exists at a particular commit or proves the statement. Statements can contain newlines; evidence locators must be single-line. Each packet permits at most 256 statements and each statement at most 32 evidence entries.

Compute the exact facts pin before authoring or reviewing an edition:

~~~sh
pressprout docs facts --file docs/site/facts/get-started.first-article.json --topic get-started.first-article
~~~

The receipt reports `topic_id`, `facts_sha256` and `evidence_basis: "declared-evidence"`. An edition file has exactly the `Edition` shape shown in the bundle example below: `topic_id`, `locale`, `title`, `body`, `facts_sha256` and `status`. Copy the facts pin into that edition only after confirming its prose uses the corresponding facts. Changing a fact or its evidence makes previously pinned editions stale. Assembly fails instead of silently updating their pins.

Supply the exact 40-character lowercase software commit when assembling:

~~~sh
pressprout docs validate --source-dir docs/site --source-commit SOFTWARE_COMMIT
pressprout docs bundle --source-dir docs/site --source-commit SOFTWARE_COMMIT --output documentation-bundle.json
~~~

Use an actual hash in place of `SOFTWARE_COMMIT`; symbolic names such as `HEAD` are rejected. The software commit is a build input rather than a field in the checked-in catalog or facts packets. That avoids requiring sources to contain the hash of their own future commit, and keeps facts pins stable across unrelated software changes. The command records this declaration without resolving Git.

`--file` and `--source-dir` are mutually exclusive. `--source-commit` applies only to directory assembly, because a bundle already declares its source. Both forms support `--release-ready`. Both check the same declared topic and language inventory.

Paths must be portable relative JSON file paths confined to the source directory. Directory and file symbolic links, hard-link aliases, repeated paths, case aliases, nonregular files and unexpected JSON members fail validation. Assembly only reads the referenced files and writes nothing back. Use an immutable source snapshot while bundling; file changes detected during reading are errors.

Limits include 4 MiB for the catalog, 256 KiB per facts packet, 272 KiB per edition file, 4,096 referenced files including the catalog, and 64 MiB of total source bytes. Existing native body and final bundle limits still apply.

## Version 1 format

This minimal draft illustrates the format. Its hashes are placeholders; actual release preparation must compute the facts digest and verify the software commit.

~~~json
{
  "format": "pressprout.documentation",
  "version": 1,
  "software_release": "next",
  "docs_revision": 1,
  "source_commit": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "required_locales": ["en"],
  "topics": [
    {
      "id": "get-started.first-article",
      "facts_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    }
  ],
  "editions": [
    {
      "topic_id": "get-started.first-article",
      "locale": "en",
      "title": "Publish your first article",
      "facts_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "status": "draft",
      "body": {
        "format": "pressprout.blocks",
        "version": 1,
        "blocks": [
          {
            "id": "019ab080-0000-7000-8000-000000000001",
            "type": "core.paragraph",
            "version": 1,
            "attrs": {"text": "Create an article, save its draft and review it before publication."}
          }
        ]
      }
    }
  ]
}
~~~

| Field | Contract |
| --- | --- |
| `software_release` | `next` or a stable `vMAJOR.MINOR.PATCH` identifier. No prerelease suffix in version 1. This declares the software described; it does not create a tag. |
| `docs_revision` | Positive integer. Increment for a correction to the documentation for the same software release. |
| `source_commit` | Exactly 40 lowercase hexadecimal characters identifying the software source. The packaging command does not inspect Git. |
| `required_locales` | Nonempty, unique canonical locale tags from the executable's public catalog. The release gate requires the complete catalog. |
| `topics` | Between 1 and 1,000 unique topic IDs, each with a lowercase SHA-256 pin for its facts packet. IDs start with a lowercase letter and use lowercase letters/digits separated by dots or hyphens; maximum 96 bytes. |
| `editions` | Array of unique topic/locale pairs drawn from those inventories. A draft may have none. |
| `title` | Nonempty single-line plain text, at most 1,024 bytes, without leading/trailing whitespace or control characters. |
| `facts_sha256` | Must match the declared topic's facts pin. Changing the topic pin makes stale editions invalid until their source facts are reviewed. |
| `status` | `draft`, `technically-checked`, `language-reviewed` or `approved`. The release gate accepts only `approved`. |
| `body` | A supported native `pressprout.blocks` document, independent of every other edition's block structure. |

Topic identity connects equivalent content across languages. Paragraph count, examples, heading order and block IDs can differ. Do not mark literal translations as independently reviewed merely to satisfy the gate. Source authoring and its review workflow must supply the evidence behind statuses.

The initial portable body format accepts native paragraphs, headings, rich text and selected lists. Native parsing validates versions, links, identities and content limits. Lists must be selected by `list_blocks` as required by the native renderer. Unsupported block types, unknown attributes, ambiguous duplicate JSON members and blocks without a supported native presentation fail validation. Media references, shared sections, field rows and module blocks require an installation resolver and are excluded from this first format.

Limits are 64 MiB for the complete input/canonical artifact, 256 KiB per body, and 1,000 blocks per document before applying the native parser's own budgets. A bundle must use unambiguous JSON with no unknown members. The CLI accepts only a regular input file.

## Artifact identity and release ownership

Canonical packaging sorts language/topic/edition inventories and JSON object members while preserving authored block/list order. Numeric literals keep their representation. Whitespace and object member order do not affect the fingerprint; prose, facts pins, review status, release metadata or authored order do. This is the bundle format's deterministic encoding, not a claim that every numerically equivalent JSON spelling has the same hash.

The receipt's SHA-256 identifies the exact canonical bytes, without an appended newline. There is no self-hash inside the bundle. Keep the receipt with the release artifact and verify the bytes again before import.

For a complete stable release, check the canonical artifact against an existing local software tag:

~~~sh
pressprout docs verify-release --file documentation-bundle.json --repository PATH_TO_CORE_REPOSITORY --expected-sha256 BUNDLE_SHA256
~~~

Replace the repository and digest placeholders with the actual values. The command requires declared approvals for every required edition, exact canonical bytes, and a stable software release. It resolves `refs/tags/<software_release>` to a commit and requires that commit to equal `source_commit`. Both lightweight and annotated commit tags work. A missing tag, `next` release, mismatched commit or altered artifact fails without a success receipt. `--expected-sha256` is optional; when supplied it must match the exact artifact.

Verification only reads the local repository; it does not fetch, create or move tags, modify the checkout or inspect the caller's deployment credentials. Its receipt adds `software_tag` and `software_source_basis: "local-tag-target"`. This verifies the local tag target, not the origin or signature of that tag, the correspondence of every factual statement to code, or independent language review. Documentation corrections can live in a later source snapshot while still describing the same immutable software tag.

Release preparation still needs to verify the source commit against the intended tag, validate facts and executable examples, gather technical and language reviews, and record provenance. An approved JSON status alone cannot do those things. Correct an older release with a new documentation revision and artifact digest; do not move its software tag.

## Import ordinary documentation drafts

Use the [ordinary Documentation content type and content-package workflow](../examples/content-types/documentation/README.md). Import or configure the destination schema, export its active type and field definitions, and choose a stable repository namespace UUID. The optional `tools/docs-content` command prepares one topic at a time: first an anchor edition, then independently authored editions using the anchor's native apply receipt. It writes a new `package.json` and `targets.json`; preview and apply them with the existing `content package` commands or select equivalent destinations in the Desk. The import preserves native article, revision and language-group behavior and never publishes or assigns routes automatically.

The required `topic_id` and `software_release` fields are shared from the selected destination anchor. Other editions retain their own titles, bodies and block identities. A stale anchor revision or version requires a new reviewed destination precondition. Later source corrections and local Desk edits use the normal content-package preview and conflict choices. The operator-supplied receipt and repository UUID are not proof of site identity, source authorship or review. Packages apply separately; there is no atomic whole-release import.

After publication, build a version switcher with the [ordinary content filters](public-content-api.md#filter-ordinary-content-types). Start with `/_pressprout/api/v1/content?locale=en&type=site%2Fdocumentation&filter.topic_id=get-started.first-article`. Follow the pages and link each release to its published article URL. Append `&filter.software_release=v1.0.0` to select a single release. A draft correction leaves the published edition in place until an editor publishes the correction.

Set the optional integer `display_order` on articles and use `sort=display_order` for an ordered release index. To search one release, use `/_pressprout/api/v1/search?locale=en&type=site%2Fdocumentation&q=install&filter.software_release=v1.0.0` in keyword mode. These queries use the example type and public, filterable fields. The site supplies the switcher and order values. The legacy documentation resolver requires separate bindings.

The examples include exact commands, including `--source-dir` with `--source-commit` or `--bundle`, `--phase anchor` or `--phase editions`, `--anchor-receipt`, optional `--locales`, and the existing preview/apply request and plan preconditions. `--release-ready` checks the complete bundle's declared statuses; it does not verify evidence or independently establish human review.

## Legacy documentation import compatibility

The specialized `docs plan` and `docs apply` commands and their retained release bindings remain available for existing installations. Their workflow and public documentation selectors below describe those legacy bindings; generic content-package imports do not automatically create them. Continue preserving the original content IDs, published routes, receipts and purge history when operating an existing installation. Do not run both import workflows against the same drafts without an explicitly reviewed transition.

Run `pressprout migrate` on the destination with the running binary before importing. Choose an existing destination content type and an active site operator account with unrestricted site and editorial access. The type must accept a new article without required custom-field values and must use the ordinary translated field policy. Shared, copy-once and excluded translation policies are rejected by this importer. Provision that type through the normal schema workflow first.

Use one canonical bundle for the complete documentation revision. The release binding records its digest, destination type and software commit. Import topics separately, using the same bundle. Importing a subset of languages does not make a smaller artifact equivalent to the original revision.

~~~sh
pressprout --engine postgres --dsn-file destination.dsn docs plan \
  --site-id "$SITE_ID" --actor-id "$OPERATOR_ID" --type-id "$DOCS_TYPE_ID" \
  --file documentation-bundle.json --topic get-started.first-article
~~~

The JSON plan lists each selected edition's content ID, `create`, `update`, `unchanged` or `blocked` action, current revision/version, changes, local overrides and conflicts. It returns a `plan_sha256` bound to the bundle, destination, actor, choices and observed native state. Planning does not reserve IDs or save drafts.

Omitting `--locale` selects every supplied edition of that topic. Repeat it to choose a subset, for example `--locale en --locale uk`. An explicitly requested edition must exist. `--layout` chooses the initial layout for new articles; subsequent imports preserve each article's current layout. The site ID can be omitted when the installed identity selects the site unambiguously.

Review the plan, then apply with the exact same input flags and a new request UUID:

~~~sh
pressprout --engine postgres --dsn-file destination.dsn docs apply \
  --site-id "$SITE_ID" --actor-id "$OPERATOR_ID" --type-id "$DOCS_TYPE_ID" \
  --file documentation-bundle.json --topic get-started.first-article \
  --plan-sha256 "$PLAN_SHA256" --request-id "$REQUEST_ID"
~~~

Each topic batch is atomic: its selected drafts, source baselines and successful receipt commit together. An interrupted transaction leaves none of those partial changes. Retry an uncertain result with the same request ID and exact inputs to retrieve the committed receipt. Reusing that ID for different inputs fails. Permission is rechecked even on a receipt replay. A changed plan requires another review and a new request ID.

An edition's destination identity is derived from the installation, software release, topic and locale. Imports do not adopt an existing article by title or slug. Editions of one topic and release share a native translation group; different releases keep separate groups. The initial slug is derived from release and topic, and can subsequently be edited in the Desk. A later import preserves slug, layout, custom fields and the currently published revision while reconciling draft title/body. It does not assign routes, publish, change menus or change Reading settings. Literal links in the source remain literal links; portable topic-link and asset resolution are not part of this format.

### Resolve source and Desk edits

Reconciliation compares the incoming source, the last imported source and the current draft. Source-only changes can update the draft. Local-only edits remain local. Overlapping edits return conflicts instead of overwriting the draft. Native block IDs allow independent changes to different blocks to merge; changing those IDs changes the merge identity.

A choices file records an explicit decision for a path returned by the plan:

~~~json
{
  "en": {"title": "local"},
  "uk": {"body": "source"}
}
~~~

Pass `--choices-file choices.json` to both a new plan and its apply. `local` retains the Desk value; `source` accepts the incoming value, including explicitly resetting a local edit to unchanged source. Whole-body choices replace or retain the whole body. Other paths can address body order, metadata or individual block IDs. Unknown or inapplicable choices fail. Local overrides remain recorded for later corrections.

Advance `docs_revision` when changing a bundle for the same software release. A lower revision is rejected, as is a different digest at the same revision. Stable releases also reject a changed software source commit. The `next` stream can advance its software commit with a new documentation revision. Source declarations and review statuses are validated, but importing does not prove a tag or approve language quality; use release verification and editorial review separately.

### Recovery and retained identity

Native backups include release bindings, source baselines, override paths and request receipts. Restore checks their shape and native content/translation identities.
Purging an imported article clears retained source title/body and override payloads in the purge transaction. A tombstone reserves the identity so a subsequent import cannot silently recreate that article. Restore rejects a purged binding that retains source content or whose article has reappeared. Importing another release creates distinct identities and does not resurrect the old release.

The checked-in English articles remain drafts. Other language drafts stay in the source tree for future review. Release navigation, portable links/assets, coordinated publication and the complete reviewed corpus remain separate work.
