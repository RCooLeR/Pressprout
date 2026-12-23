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
pressprout import wordpress acf-locations \
  --acf acf-export.json \
  --post-type event
```

Compile supported ACF fields (including images, files, galleries, Post Object & Relationship fields) into a native Pressprout schema and WXR mapping:

```sh
# 1. Review coverage report & unsupported field issues
pressprout import wordpress acf-schema \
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
pressprout import wordpress acf-schema ... --emit definition > event-schema.json
pressprout import wordpress acf-schema ... --emit mapping    > event-mapping.json

# 3. Provision the native content type
pressprout migrate --type-file event-schema.json
```

---

## 3. Importing Terms, Content, Uploads, Menus & Comments

Pressprout imports everything through the exact same validation and sanitization pipeline used by the Desk — shortcodes, PHP snippets, and scripts are never executed; unresolved data is quarantined cleanly for editorial review:

```sh
# 1. Review what converts and what needs attention. Nothing is written.
pressprout import wordpress inventory \
  --wxr site.xml \
  --uploads-dir /path/to/wp-content/uploads \
  --mapping mapping.json

# 2. Match categories and tags to the destination vocabulary and complete the mapping
pressprout import wordpress term-map --wxr site.xml --mapping mapping.json \
  --site-id "$SITE_ID" --locale en --create-missing --emit mapping > mapping.terms.json

# 3. Import posts, pages and CPTs as drafts, with their uploads (preserves wp:is_sticky and excerpts!)
pressprout import wordpress apply \
  --wxr site.xml \
  --mapping mapping.terms.json \
  --uploads-dir /path/to/wp-content/uploads \
  --private-files-dir /var/lib/pressprout/private-files \
  --site-id "$SITE_ID" \
  --actor-id "$OPERATOR_ID"

# 4. Optional: promote selected ACF prose fields into native body blocks
pressprout content acf-body \
  --content-id "$CONTENT_ID" \
  --actor-id "$OPERATOR_ID" \
  --expected-version 1 \
  --fields-file promote-fields.json

# 5. Import navigation menus, redirects, and visitor comments
pressprout import wordpress menu --wxr site.xml --menu main --mapping mapping.terms.json \
  --site-id "$SITE_ID" --locale en > main-menu.json
pressprout import wordpress redirects --provider yoast --csv redirects.csv --source-origin https://old.example \
  --apply --site-id "$SITE_ID" --host-id "$HOST_ID" --actor-id "$OPERATOR_ID"
pressprout import wordpress discussion --wxr site.xml --apply --site-id "$SITE_ID" --source-key newsroom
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

These feeds, and the Event feeds below, keep serving after you turn the **Import** module off, so you can switch it off once the migration is done and keep your subscribers. The old comment feed addresses, such as `/comments/feed/`, redirect to the discussion feed only while both **Import** and **Discussion** are on.

For custom Event feeds, add `--events` and `--event-field-map event-fields.json` and configure `PRESSPROUT_WORDPRESS_EVENT_FEED_SOURCE`.

---

## 5. Native Content Packages (Staging → Production)

Between Pressprout installations, export and promote articles with conflict previews using `pressprout content package export`, `preview` and `apply` (or **Tools › Export** / **Tools › Import** in the Desk). A package holds at most 32 entries and creates or updates drafts; it never publishes. An exported article with a theme layout blocks the preview, see [Cross-site reuse and selective promotion](../editorial-workflows.md#cross-site-reuse-and-selective-promotion).
