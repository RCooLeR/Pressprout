# Documentation as an ordinary content type

Import `schema.json` through the existing schema importer to create a normal `site.documentation` content type. Articles use the standard title, body, language, revisions, publication, routes and language groups. No documentation module is required for this content model.

## Import the schema

On an installed site, preview the new type:

```sh
pressprout --engine postgres --dsn-file destination.dsn schema import \
  --site-id "$SITE_ID" \
  --file examples/content-types/documentation/schema.json --preview
```

After reviewing the `create` plan, run the same command with `--expected-version 0` in place of `--preview`. Use the current destination version when updating an existing compatible type. The same artifact is accepted by the Desk's schema import.

The example retains stable type and field IDs. If another site in the same database already uses the type ID, pass a new `--target-type-id` on both preview and apply. Keep field IDs stable for subsequent imports. This is a new-type example: adding its required fields to an existing populated type needs a separate field migration and backfill.

## Model a release and its languages

| Field | Purpose | Language policy |
| --- | --- | --- |
| `topic_id` | Stable topic identity, such as `getting-started.installation` | Shared |
| `software_release` | Release described, such as `v0.1.0` or `next` | Shared |
| `section_key` | Optional navigation section identity | Shared |
| `display_order` | Optional ordering within the section | Shared |
| `summary` | Short introduction written for the edition | Independently authored |

Enter the topic and release when creating the first article. Create the other language editions through the normal article language action so they share the native language group. Each edition can have its own title, summary, body and slug. Shared metadata uses the existing shared-edition workflow; a change does not silently rewrite already published revisions in other languages.

Create a separate article group for a new software release. Correcting documentation for the same release creates ordinary draft revisions. These fields are metadata: the schema does not impose uniqueness on the release/topic pair or verify a Git tag.

Configure the type's archive, permalink template and article layout through normal type and theme settings. Use native ordered menus for documentation navigation. Use the [ordinary public API filters](../../../docs/public-content-api.md#filter-ordinary-content-types) with `filter.topic_id` to find published versions for a topic. Render a version switcher linking their individual URLs. Add `filter.software_release` to select a release or scope a keyword search. Supply integer `display_order` values for `sort=display_order`. Language links use the article's native language group within one release.

## Import content with the existing tools

The schema artifact defines fields only. Transfer article bodies and values with **Content packages** in the Desk or `content package preview` and `content package apply`. Those tools already review destination mappings, preserve local edits through conflict resolution, and create or update drafts. Publication remains an ordinary editorial action.

Content packages and schema files are separate formats. The release documentation catalog under `docs/site` is also a different input format and cannot be passed directly to the content package importer. The optional `tools/docs-content` command converts one topic at a time into an ordinary repository-source package and a separate targets array. It does not connect to a site or change content.

Export the **active destination schema** after importing or configuring the type. A schema example is not a substitute for this export: the adapter uses its actual type and field IDs and the importer's exact field digest.

```sh
pressprout --engine postgres --dsn-file destination.dsn schema export \
  --site-id "$SITE_ID" --type-id "$TYPE_ID" --output destination-schema.json
```

Choose a stable, nonzero repository namespace UUID and keep it for later corrections. First build the selected topic's anchor language. The source commit is a declaration supplied by the authoring workflow; it is not checked against Git by this command. Each output directory must not already exist.

```sh
go run ./tools/docs-content \
  --source-dir docs/site --source-commit "$SOURCE_COMMIT" \
  --schema destination-schema.json --source-id "$REPOSITORY_ID" \
  --topic documentation.authoring --anchor-locale en --phase anchor \
  --output-dir anchor-package

pressprout --engine postgres --dsn-file destination.dsn content package preview \
  --site-id "$SITE_ID" --actor-id "$ACTOR_ID" \
  --file anchor-package/package.json --targets anchor-package/targets.json
```

Review the preview and use its fingerprint in the normal apply command. Save the returned single-entry receipt for the next phase:

```sh
pressprout --engine postgres --dsn-file destination.dsn content package apply \
  --site-id "$SITE_ID" --actor-id "$ACTOR_ID" \
  --file anchor-package/package.json --targets anchor-package/targets.json \
  --expected-plan "$PLAN_FINGERPRINT" --request-id "$REQUEST_ID" > anchor-receipt.json
```

With the English-only catalog the anchor is the entire topic. Review the saved draft in Desk. For a catalog that also includes Ukrainian and Arabic for this topic, prepare those editions with the anchor receipt.

```sh
go run ./tools/docs-content \
  --source-dir docs/site --source-commit "$SOURCE_COMMIT" \
  --schema destination-schema.json --source-id "$REPOSITORY_ID" \
  --topic documentation.authoring --anchor-locale en --phase editions \
  --anchor-receipt anchor-receipt.json --locales uk,ar --output-dir edition-package
```

Preview and apply `edition-package/package.json` and `edition-package/targets.json` through the same content package commands. Omit `--locales` to include all available non-anchor editions for the topic, subject to package limits. Each edition retains its authored title, body and block IDs; it does not inherit the anchor's prose. Native translation rules copy the shared topic and release fields from the selected destination anchor.

A receipt is an operator-supplied file, not proof of a site or repository's identity. Use the receipt from this topic's anchor apply on the same destination; the importer rechecks the selected article, type, permissions, revision and version. If the anchor changes, obtain and review a new suitable receipt or destination precondition rather than silently reusing an obsolete one. Existing target adoption and local overrides remain governed by normal content-package preview and conflict resolution.

Alternatively use `--bundle documentation-bundle.json` in place of `--source-dir` and `--source-commit`. `--release-ready` checks the complete bundle's declared statuses using the existing validator; it does not independently verify a tag, facts, or human review. Without it, valid draft editions are accepted. Facts pins and statuses are not automatically turned into site fields. The adapter refuses schemas requiring unsupported additional values and does not infer summaries, navigation sections, ordering, publication or routes. Packages are bounded and imported independently, so a whole documentation release is not an atomic transaction. The Desk accepts `package.json`; its destination form does not import `targets.json`, so Desk users select equivalent targets and the anchor in the UI.
