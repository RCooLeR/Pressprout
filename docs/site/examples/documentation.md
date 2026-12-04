# Prepare documentation for an ordinary content import

These examples accompany `documentation.authoring`. Run them from a Pressprout
source checkout. `pressprout` refers to the executable for the software you are
documenting; `go run ./tools/docs-content` runs the optional package adapter.
The shell examples use a POSIX shell. In PowerShell, put each command on one line
or use its native line continuation instead of `\`.

Replace uppercase placeholders with actual values. Store generated bundles,
schemas, previews and receipts outside the source tree. Preparation and validation
are offline; the final native preview and apply commands connect to the configured
destination database and use the named actor's permissions.

## Validate the sources

Read and check the facts packet, then obtain its canonical pin:

```sh
pressprout docs facts \
  --file docs/site/facts/writing.articles.json \
  --topic writing.articles
```

The receipt includes `facts_sha256`. An edition's pin must match after its prose
has been checked against those facts. A raw file checksum is not this fingerprint.

Select the exact software commit being described. If this checkout is that
software, `git rev-parse HEAD` gives its lowercase 40-character commit ID. Supply
that value explicitly:

```sh
pressprout docs validate \
  --source-dir docs/site \
  --source-commit SOFTWARE_COMMIT
```

Expected result: a JSON receipt with the topic, edition and locale counts, the
declared source commit and a bundle fingerprint. Current draft sources report
`release_ready: false`. Validation is not language approval.

## Create a new bundle

```sh
pressprout docs bundle \
  --source-dir docs/site \
  --source-commit SOFTWARE_COMMIT \
  --output /work/releases/documentation-bundle.json

pressprout docs validate \
  --file /work/releases/documentation-bundle.json
```

Choose a destination that does not already exist. The bundle command refuses to
overwrite it, and its filesystem must support hard links. Add `--release-ready`
only when all required editions have completed review and are declared approved.

## Prepare the anchor article

Export the real active `site.documentation` schema from the destination site
first. It must have the supported required shared-text metadata fields
`topic_id` and `software_release`. The exported IDs and field digest belong to that
destination. [The adapter contract](../../../internal/docpackages/docpackages.go)
defines the schema constraints.

Choose a stable, nonzero UUID as `SOURCE_UUID` for this repository's content
source. Preserve it across later documentation corrections. It is distinct from
the site, content type, article, and request IDs.

```sh
go run ./tools/docs-content \
  --bundle /work/releases/documentation-bundle.json \
  --schema /work/import/documentation-schema.json \
  --source-id SOURCE_UUID \
  --topic writing.articles \
  --anchor-locale en \
  --phase anchor \
  --output-dir /work/import/writing-anchor
```

Expected result: a new directory containing `package.json` and `targets.json`.
No site has been contacted and no article has been saved. The package selects one
English anchor edition for this topic and release.

## Preview, then apply the reviewed package

Use the destination installation's normal database configuration. `SITE_UUID`
selects that site and `ACTOR_UUID` names an account with the required editorial
authority. These are real destination identities, not generated placeholders.

```sh
pressprout content package preview \
  --site-id SITE_UUID \
  --actor-id ACTOR_UUID \
  --file /work/import/writing-anchor/package.json \
  --targets /work/import/writing-anchor/targets.json
```

Inspect the plan and resolve any reported conflict using the normal content
package workflow. Record its `fingerprint` only after reviewing it. Apply the same
files with that fingerprint and a new nonzero request UUID:

```sh
pressprout content package apply \
  --site-id SITE_UUID \
  --actor-id ACTOR_UUID \
  --file /work/import/writing-anchor/package.json \
  --targets /work/import/writing-anchor/targets.json \
  --expected-plan REVIEWED_PLAN_FINGERPRINT \
  --request-id REQUEST_UUID \
  > /work/import/writing-anchor-receipt.json
```

Check that apply succeeded before using the receipt file; shell redirection can
create an empty file even when a command fails. Preserve the complete successful
single-entry native receipt. It supplies the anchor's actual article ID, saved
revision, and item version for the next phase. The result is a draft, not a public
documentation page.

## Prepare additional editions when the bundle includes them

For the English-only catalog, stop after the anchor apply. Review the draft in
the Desk and repeat the anchor workflow for each topic. The following example
requires a later bundle that explicitly includes Ukrainian, German and Arabic
editions of this topic.

```sh
go run ./tools/docs-content \
  --bundle /work/releases/documentation-bundle.json \
  --schema /work/import/documentation-schema.json \
  --source-id SOURCE_UUID \
  --topic writing.articles \
  --anchor-locale en \
  --phase editions \
  --anchor-receipt /work/import/writing-anchor-receipt.json \
  --locales uk,de,ar \
  --output-dir /work/import/writing-editions
```

This example selects three non-anchor languages. Omit `--locales` to select the
available non-anchor editions of the topic. Preview and apply these new files
with a new reviewed fingerprint and request ID. The importer checks that the
anchor still has the recorded revision and version; obtain a fresh reviewed
precondition if it changed.

Open the resulting drafts in the Desk. Check the language relationships and
content, configure the site's ordinary routes and navigation, then publish each
intended edition. Repeat the topic workflow for the rest of the release.

## Screenshots and code examples

The [illustrated article guide](../illustrations.md) and the other files in this
directory are core-owned documentation assets. The current JSON bundle accepts
portable text, headings, rich text and lists; it does not package these Markdown
companions or resolve screenshot files into destination media IDs. When preparing
the website, upload the images through the normal media workflow and place them
in the corresponding ordinary documentation articles. Do not put a local path
or a fabricated media ID in an imported article body.
