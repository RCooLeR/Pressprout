# Release documentation bundles

Pressprout can validate and package release documentation without a database or running site. A bundle contains a topic inventory and independently authored language editions. Software release, documentation revision and source commit are separate fields so a documentation correction can describe the same software release.

The core repository owns the release documentation sources. A consuming site such as pressprout.org will import the resulting artifact. The commands below implement validation and deterministic packaging of one JSON input file. They do not yet assemble a source directory, resolve Git tags, import content, create menus or publish articles.

## Validate and package

From a built Pressprout executable:

~~~sh
pressprout docs validate --file documentation-source.json
pressprout docs bundle --file documentation-source.json --output documentation-bundle.json
~~~

Both commands validate the full input. The default authoring mode permits a subset of the shipped languages and missing editions. It still requires valid native content, declared topics and languages, matching facts pins, and an accepted review status on each supplied edition.

When preparing a complete language inventory, add the release gate:

~~~sh
pressprout docs validate --file documentation-source.json --release-ready
pressprout docs bundle --file documentation-source.json --output documentation-bundle.json --release-ready
~~~

The gate requires every shipped public interface language, currently 30, and an `approved` edition for every topic in every language. It does not derive completeness from English or infer that a translated interface includes authored documentation. The current executable supplies the language inventory.

Commands return a JSON receipt containing `software_release`, `docs_revision`, `source_commit`, `sha256`, topic/edition/language counts, `release_ready` and `review_basis`. The basis is `declared-statuses`: neither the validator nor its receipt verifies human review, the truth of a facts packet, correspondence with a Git tag, or language quality. These are release-workflow checks. Even without the flag, a structurally complete approved bundle reports `release_ready: true`.

The bundle command creates a new file and refuses to overwrite an existing destination, including its own input. It writes and syncs a private temporary sibling, then publishes it using a hard link that cannot replace the destination. The output filesystem must support hard links. An ordinary failure leaves the existing output untouched; a process crash can leave a temporary sibling for the operator to inspect. This is atomic file visibility, not a backup or a guarantee of directory durability after power loss.

Validation completes before any output is created. The commands do not need deployment credentials and do not make network calls.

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

Release preparation still needs to verify the source commit against the intended tag, validate facts and executable examples, gather technical and language reviews, and record provenance. An approved JSON status alone cannot do those things. Correct an older release with a new documentation revision and artifact digest; do not move its software tag.

The future importer must preserve local editorial changes, map portable identities into an installation, keep documentation separate from marketing content, and stage reviewable publication. That importer and the complete 30-language authored corpus are not provided by these two commands.
