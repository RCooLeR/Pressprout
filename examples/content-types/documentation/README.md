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

Configure the type's archive, permalink template and article layout through normal type and theme settings. A theme can organize published articles using these fields or use normal taxonomy terms for navigation. The `filterable` flags make the fields available to native content queries; they do not add arbitrary field filters to the public HTTP API.

## Import content with the existing tools

The schema artifact defines fields only. Transfer article bodies and values with **Content packages** in the Desk or `content package preview` and `content package apply`. Those tools already review destination mappings, preserve local edits through conflict resolution, and create or update drafts. Publication remains an ordinary editorial action.

Content packages and schema files are separate formats. The release documentation catalog under `docs/site` is also a different input format and cannot be passed directly to the content package importer. An optional source adapter must emit the native package format and explicit destination mappings; it should reuse the existing importer.
