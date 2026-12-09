# WordPress & ACF Migration Guide

Pressprout is a next-generation publishing platform, not a WordPress clone — yet migrating an existing WordPress site (including **Advanced Custom Fields (ACF)** layouts, uploads, taxonomies, menus, comments, redirects, and RSS/Atom subscribers) is a first-class, repeatable, rehearsable workflow.

Enable the **`import`** built-in module in **Settings › Modules** (or `--modules` on `site init`) before importing.

---

## 1. Migration Workflow Overview

1. **Export from WordPress**: WXR 1.2 XML (`site.xml`), ACF field-group JSON (`acf.json`, if used), `wp-content/uploads/` directory, and (optional) live RSS2 + Atom feed snapshots.
2. **Compile ACF schemas** (optional): Map ACF field groups & location rules into native Pressprout content type definitions + mapping JSON.
3. **Import media uploads & taxonomies** first so attachments and terms resolve cleanly.
4. **Rehearse & apply WXR content import**: Preview conflicts, unresolved shortcodes, and sticky posts before committing drafts.
5. **Preserve SEO & subscribers**: Import redirects, menus, comments, and bind WordPress RSS/Atom feed compatibility so zero subscribers or search rankings drop on cutover.

---

## 2. Compiling ACF Field Groups (`acf-locations` & `acf-schema`)

Inspect which ACF field groups match a WordPress post type and template:

```sh
pressprout import acf-locations \
  --acf acf-export.json \
  --post-type event
```

Compile supported ACF fields (including images, files, galleries, Post Object & Relationship fields) into a native Pressprout schema and WXR mapping:

```sh
# 1. Review coverage report & unsupported field issues
pressprout import acf-schema \
  --acf acf-export.json \
  --site-id "$SITE_ID" \
  --type-id "$EVENT_TYPE_ID" \
  --namespace imported \
  --key event \
  --label Event \
  --post-type event \
  --match-location \
  --map-attachments \
  --map-post-objects \
  --emit report

# 2. Emit native Pressprout schema definition & import mapping
pressprout import acf-schema ... --emit definition > event-schema.json
pressprout import acf-schema ... --emit mapping    > event-mapping.json

# 3. Provision the native content type
pressprout migrate --type-file event-schema.json
```

---

## 3. Importing Uploads, Terms, Content, Menus & Comments

Pressprout imports everything through the exact same validation and sanitization pipeline used by the Desk — shortcodes, PHP snippets, and scripts are never executed; unresolved data is quarantined cleanly for editorial review:

```sh
# 1. Import media uploads into --private-files-dir
pressprout import uploads \
  --site-id "$SITE_ID" \
  --dir /path/to/wp-content/uploads \
  --private-files-dir /var/lib/pressprout/private-files

# 2. Import categories/tags/custom taxonomy terms
pressprout import terms --wxr site.xml --site-id "$SITE_ID"

# 3. Import WordPress Posts/Pages/CPTs from WXR (preserves wp:is_sticky and excerpts!)
pressprout import wordpress \
  --wxr site.xml \
  --site-id "$SITE_ID" \
  --host-id "$HOST_ID" \
  --source-key newsroom

# 4. Optional: promote selected ACF prose fields into native body blocks
pressprout content acf-body \
  --content-id "$CONTENT_ID" \
  --actor-id "$OPERATOR_ID" \
  --expected-version 1 \
  --fields-file promote-fields.json

# 5. Import navigation menus, redirects, and visitor comments
pressprout import menu --wxr site.xml --site-id "$SITE_ID"
pressprout import discussion --wxr site.xml --site-id "$SITE_ID"
pressprout import redirects --file redirects.csv --site-id "$SITE_ID" --host-id "$HOST_ID"
```

> **Desk Upload Imports**: Operators can also upload WXR/package files directly in **Tools › Import** (staged cleanly in `--import-dir`) and monitor progress without SSH access.

---

## 4. Preserving WordPress RSS & Atom Subscriptions

Avoid flooding subscribers with duplicate "unread" posts on cutover by capturing the live WordPress RSS2 and Atom responses before switching DNS:

```sh
# 1. Offline preview matching feed GUIDs & Atom IDs against WXR post IDs
pressprout import wordpress feeds \
  --wxr site.xml \
  --rss original.rss \
  --atom original.atom

# 2. Bind captured feed identities to your destination site/host/type
pressprout import wordpress feeds \
  --wxr site.xml \
  --rss original.rss \
  --atom original.atom \
  --apply \
  --site-id "$SITE_ID" \
  --host-id "$HOST_ID" \
  --type-id "$POST_TYPE_ID" \
  --source-key newsroom
```

Set `PRESSPROUT_WORDPRESS_FEED_SOURCE=newsroom` (and `PRESSPROUT_WORDPRESS_FEED_BASE=/blog/` if WordPress lived in a subdirectory) on `pressprout serve`. Pressprout will then serve `/feed/`, `/feed/atom/`, `/?feed=rss2`, and `/?feed=atom` with exact original RSS GUIDs and Atom entry IDs.

For custom Event feeds, add `--events` and `--event-field-map event-fields.json` and configure `PRESSPROUT_WORDPRESS_EVENT_FEED_SOURCE`.

---

## 5. Native Content Packages (Staging → Production)

Between Pressprout installations, export and promote articles with full translation groups and conflict previews using `pressprout export` and `pressprout content package` (or **Tools › Export** / **Tools › Import** in the Desk).
