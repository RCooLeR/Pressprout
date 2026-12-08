# Pressprout

Pressprout is a Go CMS for publishing multilingual sites. One executable serves public and password-protected articles, the browser-based publishing desk and private previews. Each installation can use PostgreSQL, MySQL or MariaDB. The bilingual demo contains linked English and Ukrainian articles.

[Install your first site](#install-your-first-site) · [Run the bilingual demo](#run-the-bilingual-demo) · [See tested compatibility and release scope](docs/compatibility.md#release-gates)

| What you want to do | Start here |
| --- | --- |
| Move an existing site | [Import WordPress content](#import-a-wordpress-export) · [Map ACF fields](#import-a-template-specific-wordpress-schema) · [Keep feed URLs](#keep-existing-wordpress-article-subscriptions) |
| Edit and publish | [Open the publishing desk](#open-the-publishing-desk) · [Set up site search](#enable-ranked-reader-search) · [Publish a News sitemap](#publish-a-google-news-sitemap) |
| Customize the site | [Use the visual theme editor](#design-a-theme-in-the-desk) · [Create a theme](#create-your-own-theme) · [Develop a module](docs/themes-and-modules.md) · [Package and import release documentation](docs/release-documentation.md) |
| Integrate an API client | [Admin operation catalog and current machine access](docs/api-operation-catalog.md) · [Personal integration keys](docs/personal-integration-keys.md) · [Public content API](docs/public-content-api.md) |
| Operate a site or network | [Manage access](#manage-a-teammates-site-access) · [Manage network sites](#manage-a-network-directory) · [Inspect diagnostics](#inspect-request-diagnostics) · [Back up and restore](#back-up-and-restore-an-installation) |

## AI integration

The publishing desk includes an optional editorial assistant that uses the selected interface language. Use a local Ollama model for writing and SEO, a configured image worker for generation, or connect an external LLM client through the Model Context Protocol (MCP).

| Task | Integration to enable | What the editor can do |
| --- | --- | --- |
| Write and edit articles | Local Ollama model with tool support | Start a draft from a brief, insert paragraphs and headings, or revise selected words. When revising linked text, the model receives the selected wording. The editor keeps the URL, new-tab setting, link relationships and emphasis. Include the site's writing guide and check names and dates before accepting a change. [Writing tools](#request-local-ai-writing-suggestions) · [Phrase review](#check-names-times-and-exact-wording-in-ai-suggestions) |
| Improve SEO | Same Ollama model | Compare the saved and proposed titles and descriptions for search, Open Graph and Twitter. Accept each field independently. [SEO workflow](docs/editorial-workflows.md#ai-editorial-assistant) |
| Find and place an existing image | Same Ollama model and an approved media collection | Search by filename or words from a library description. Preview the rendition and use it as the cover or append it to the article with its own alt text and caption. [Media recommendations](#find-an-existing-image-with-ai) |
| Generate and place an illustration | Local `stable-diffusion.cpp` server and Pressprout image worker | An operator starts a private job from the article or media library. Preview the result, approve its rendition and place it as the cover or between chosen blocks. [Image generation](#generate-an-illustration-while-editing-an-article) |
| Bring an external LLM client | Pressprout MCP over stdio | Share selected fields on one saved article. The client can propose a paragraph, a search description or an eligible cover. With image generation configured, an operator can also review a proposed artwork brief before queuing it. [Connect a client](#connect-an-external-ai-client-to-a-saved-article) |

Accepting text or placing an image updates the working draft. The editor can review several changes together and save one revision. A publisher chooses when readers see it. [MVP and follow-up work](docs/roadmap.md#ai-editorial-assistant-mvp)

For a writing-only installation, configure `--ai-text-model` on `pressprout serve`. To use an editor's own LLM client for text, search descriptions or library covers, turn on the [agents module](#turn-built-in-modules-on-and-off). For new illustrations, configure the image provider and private file storage on `serve`, which runs the image worker. Enable both the image provider and MCP if an external client should propose illustration briefs. [Writing setup](#request-local-ai-writing-suggestions) · [MCP setup](#connect-an-external-ai-client-to-a-saved-article) · [Image provider setup](#generate-a-private-image)

For example, an editor preparing a Ukrainian event announcement can share the saved article's text, search description and eligible covers with an external client. The client calls `read_draft` for the wording, `list_cover_images` for approved options and `submit_proposal` to suggest a description and a cover. The editor can keep the cover, rewrite the description and save both together. [Client setup and tool examples](#connect-an-external-ai-client-to-a-saved-article)

In a PostgreSQL trial, Qwen selected the intended cover from three eligible images but repeated the article's existing SEO description. The editor accepted just the cover. In a separate trial, the image worker generated a 512 × 512 illustration that an operator previewed and published first inline and later as the cover. These are workflows you can try with local models today. [Model and media trials](docs/roadmap.md#ai-editorial-assistant-mvp) · [Cover selection and publication](docs/compatibility.md#feature-ledger)

**Readers can search by meaning.** An optional local embedding model and a PostgreSQL or MariaDB vector index can find a published article whose wording differs from the query. Readers can choose keyword or ranked results and include the site's other reader languages. This works independently of the editorial assistant. [Enable ranked search](#enable-ranked-reader-search) · [Storage design](docs/storage.md#optional-semantic-search)

<a id="try-the-prototype"></a>

Built-in inbound firewall: [Aegrail Gate](docs/aegrail-gate.md).

## Build and install Pressprout

Run `pressprout version` to inspect a binary before installation. Its JSON reports the Go toolchain, target platform, required core schema, supported theme and extension APIs, and any embedded Git revision and worktree status. Add `--sha256` to identify the exact executable used for an upgrade or benchmark. The command works offline.

For a custom host, the Git revision describes the site executable. The optional `core_module` and `kit_module` records describe available dependency metadata; local replacements are explicitly marked unverifiable and their paths are omitted. Keep the source identities alongside the executable checksum. [Build provenance](docs/build-provenance.md) · [Independent custom-host example](examples/site/README.md)

To build from source, use Go 1.27.4 or newer. CI reads its Go version from [go.mod](go.mod). To install a site with a prebuilt or locally built executable, prepare a fresh database. Set `PRESSPROUT_DB_ENGINE` to `postgres`, `mysql` or `mariadb`. Set `PRESSPROUT_DB_DSN_FILE` to the path of a private file containing the pgx connection string or the go-sql-driver/mysql DSN for that database. The MySQL-family DSN must name the database. Keep this file outside the repository.

The checked-in desk bundles are embedded in the Go executable. To rebuild them, select Node.js 26 and run:

```sh
npm ci --prefix admin
npm test --prefix admin
npm run build --prefix admin
```

The shared web packages `@rcooler/react-admin`, `@rcooler/react-ui` and `@rcooler/tokens` come from npm at the exact version in `admin/package.json`; they take React as a peer dependency, so their components use the desk's React instance.

The stylesheet entry is `admin/styles/desk.scss`. Configure Bootstrap in that entry, edit the light and dark colors in `_palette.scss`, and keep a feature's screen rules in its partial under `admin/styles/features/`. `_admin-patterns.scss` maps the palette onto web-kit's admin patterns. The admin build compiles Sass, includes web-kit’s tokens and admin pattern styles, and writes the CSS, JavaScript, and license notices to `admin/dist`. Rebuild the Go executable to serve the updated desk.

For a standalone Linux executable, build with the bundled admin assets and the pure-Go database drivers. The same binary runs on glibc and musl systems of the selected architecture. The native backup and restore commands still use the corresponding database client tools.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/pressprout-linux-amd64 ./cmd/pressprout
/tmp/pressprout-linux-amd64 version --sha256
```

### Add a desk screen

Every desk screen has an address under `/admin/`, such as `/admin/media`, `/admin/articles/<id>` or `/admin/settings/reading`, so it can be reloaded, bookmarked and opened in a new tab. The server answers each such address with the desk page, and the desk shows the screen it names.

Screens belong to features. A feature module, `admin/src/features/<feature>/index.tsx`, declares its screens and the menu entries that open them:

```tsx
export const glossaryFeature = defineDeskFeature({
  key: "glossary",
  screens: [{
    id: "glossary", path: "tools/glossary", title: deskMessage(glossaryMessages, "Glossary"),
    visible: session => session.can_operate,
    render: ({setDirty, setBusy}) => <Glossary onDirty={setDirty} onBusy={setBusy}/>,
  }],
  menu: [{section: "tools", screen: "glossary", order: 30}],
});
```

List the module in `admin/src/desk/features.ts`: one import and one line. `section` names a top-level menu entry from `admin/src/desk/menu-sections.ts`, and a section opens its first visible entry. `visible` is the capability check: a screen it hides is neither in the menu nor reachable by its address. A screen, or the whole feature, can name the [built-in module](#turn-built-in-modules-on-and-off) it belongs to with `module: "forms"`; while that module is off the screen is hidden the same way. `render` receives the session, the content types, the article desk (`articles.open(id)`), and `setDirty` and `setBusy`, which make the desk ask before the reader leaves unsaved work.

Keep a feature's files together:

| What | Where |
|---|---|
| Screens and components | `admin/src/features/<feature>/` |
| Messages | A catalog in the feature folder that lists its English texts: `defineMessages("features/<feature>/<name>-messages", ["Delete permanently", …])`; translations in `admin/src/locales/<tag>.json` under the same namespace (see [Translate the desk](#translate-the-desk)) |
| Styles | `admin/styles/features/_<feature>.scss`, plus one `@use` line in `admin/styles/_features.scss` |
| Unit tests | `admin/test/<feature>-*.test.mjs`, run by `npm test` |
| Browser tests | `admin/test/<feature>-*.browser.mjs`, run by `npm run test:browser` |

Build list, edit and settings screens from web-kit's `@rcooler/react-admin`: `ScreenHeader`, `Notice`, `ListTable` with views, search, bulk actions, filters and pagination, `PostBox`, `FormTable` and `ScreenOptions`. `useAdminPatternLabels()` in `admin/src/desk/admin-pattern-labels.ts` supplies their texts in the desk's languages. Trash (`admin/src/features/content/trash.tsx`) and Reading settings (`admin/src/features/settings/reading.tsx`) use them.

### Install your first site

Point the database settings above at a new database. Keep the initial administrator's password in a private file readable by the operator. Choose at least 15 characters. Use the installed executable or replace `pressprout` with `go run ./cmd/pressprout` from the source tree.

```sh
pressprout site init --username owner --password-file /private/pressprout-owner.password
pressprout serve --admin-origin public --preview-origin public
```

Open [the publishing desk](http://localhost:8080/admin/) and sign in as `owner`. Choose **New article**, select **Post** or **Page** and a content language, then save a draft. Publish it and open its public path on `http://localhost:8080`. The library starts empty.

The installer migrates the database and records the site, publication host and both type IDs. Run `pressprout site show` to retrieve these IDs for integrations. Repeating `site init` returns the existing record and preserves edits, passwords and permissions. A new site starts with the `analytics` and `collaboration` [built-in modules](#turn-built-in-modules-on-and-off) on; add `--modules` to choose others. Manually configured sites, including the demo below, continue to use their explicit site and host IDs.

On an initialized site, `pressprout worker`, `pressprout backup` and `pressprout restore finish` also read the site ID from the database. The backup includes the installation record, so after recovery the same server command finds the restored publications.

### Run the site and desk from one container

One process can serve the public site, the desk and private previews on a single port. This suits a small site with one owner behind a reverse proxy, for example on a NAS. Use the static Linux executable from [Build and install Pressprout](#build-and-install-pressprout) and give the container these settings:

| Setting | Value |
| --- | --- |
| `PRESSPROUT_DB_ENGINE`, `PRESSPROUT_DB_DSN_FILE` | The database engine and a mounted private file that holds its DSN |
| `PRESSPROUT_LISTEN` | `0.0.0.0:8080`; the default `127.0.0.1:8080` is unreachable from outside the container |
| `PRESSPROUT_PUBLIC_ORIGIN` | The address readers use, such as `https://example.org` |
| `PRESSPROUT_ADMIN_ORIGIN`, `PRESSPROUT_PREVIEW_ORIGIN` | `public`, so the desk and previews share that origin |
| `PRESSPROUT_PRIVATE_FILES_DIR`, `PRESSPROUT_THEMES_DIR` | Directories on a persistent volume for private files and installed theme releases |
| `PRESSPROUT_TRUSTED_PROXIES` | Optional initial reverse-proxy network (e.g. `private`); can also be managed live in **Settings › Operations** |
| `PRESSPROUT_MAXMIND_LICENSE_KEY_FILE` | Optional private file with a MaxMind license key for 6-hour automatic GeoIP updates (non-secret GeoIP settings live in **Security › Status**) |

Run three commands in the container's entrypoint. `site init`, `worker` and `serve` automatically apply pending core and module migrations on startup (`--auto-migrate`, default `true`; set `PRESSPROUT_AUTO_MIGRATE=false` to require a separate `pressprout migrate`), serialized on the database migration lock. `site init` creates the owner on the first start; on later starts it upgrades the schema if needed and preserves existing data. The worker publishes scheduled articles, indexes semantic search and sends mail, including password reset links.

```sh
#!/bin/sh
set -e
pressprout site init --username owner --password-file /run/secrets/pressprout-owner
pressprout worker &
exec pressprout serve
```

Start the container with an init process, such as `docker run --init`, so the worker also receives the stop signal. The operations listener stays on `127.0.0.1:8081` inside the container; use `GET /healthz` and `GET /readyz` there for health checks.

Configure the reverse proxy to pass the original `Host` header and terminate HTTPS. The desk answers only for the configured origin: a request for another host name gets 404, and every desk write must carry an `Origin` header equal to `PRESSPROUT_PUBLIC_ORIGIN`. Over HTTPS the session cookie is `__Host-pressprout` with `Secure`; a plain `http://` origin, for a LAN test, uses a separate cookie without `Secure`. The shared desk reserves `/admin/` and `/api/v1/`, previews reserve `/preview/`, and the public site keeps every other path. Read the trade-off of a shared origin in [Open the publishing desk](#open-the-publishing-desk) before adding third-party scripts to the theme.

To let the owner reset a forgotten password by mail, also set `PRESSPROUT_ACCOUNT_RECOVERY_KEY_FILE`, `PRESSPROUT_ACCOUNT_RECOVERY_FROM` and the SMTP settings on both processes, as described in [Recover access to the publishing desk](#recover-access-to-the-publishing-desk). Without mail, an operator with shell access runs `pressprout user recover` in the container.

### Choose what readers see on the homepage

Open the public site at `http://localhost:8080/`. A fresh installation lists the latest English articles there, including when there are none yet. To change it, sign into the desk as a site operator and open **Reading settings**.

1. Add the languages readers can use on this host, by any BCP 47 tag (`uk`, `pl`, `pt-BR`), and select the default. For a bilingual site, keep `en` and add `uk`. The desk names each language in its own language and shows where it is served.
2. Under **Homepage content** for each language, choose **Latest articles** or **Published article or page**. Search by title and select the publication. You can use a static page in one language and the latest articles in another.
3. Select **Save reading settings** and visit the public root.

The default language is served at `/` and every other language below `/<tag>/`: with English as the default, `/` is the English home and `/uk` the Ukrainian one. The root does not guess a language from the browser. A path below `/uk/` belongs to Ukrainian, every other path to the default language, so an English article can be published at `/about` and its Ukrainian translation at `/uk/pro-nas`. Publication, schedules, campaigns, redirects and imports refuse a path outside its language's place; the permalink templates and the Publish box suggest one inside it.

Changing the default language or the languages changes where new paths go and what `/` shows, and refreshes cached pages. It never moves a published article: its route keeps working and it can republish there. To follow the new layout, publish it at the path the Publish box suggests; the old path redirects (308).

**General settings** also hold the site's **Timezone**, **Date format**, **Time format** and **Week starts on**, and an **Administration email address** shown to operators (no mail is sent to it). Dates on public pages, the months of the content list and the editorial calendar use the time zone; feeds, sitemaps and machine-readable `datetime` attributes keep UTC. The formats use WordPress's letters, for example `j F Y` for *28 листопада 2026* on a Ukrainian page or `F j, Y` for *November 28, 2026*; a fresh installation shows `Y-m-d` and `H:i` in UTC with weeks starting on Monday. Themes format dates with the `.Dates` helpers ([Theme data](docs/themes-and-modules.md#presentation-data-and-helpers)). Saving refreshes cached pages. The API is `GET` and `PUT /api/v1/site/general` (operator, `If-Match`).

Each language has its own **Site title** and **Tagline** in **General settings**, which also shows the public site address. For example, an English edition can use *Coast Journal* while its Ukrainian edition uses *Приморські записки*. The title accepts up to 120 Unicode characters and the tagline up to 280, each on one line. Clear a field and save to return to its default.

The language's main archive shows the site title as its heading and the tagline as its introduction. An article keeps its editorial headline and SEO description. Its public head supplies the site name for social sharing and structured data. Themes can display either field, and a private preview uses the values from when its link was issued. The localized article feeds use the title for the subscription, the tagline for the RSS channel description and the Atom subtitle. Renaming an edition preserves existing subscription and article IDs. [Theme data](docs/themes-and-modules.md#deterministic-selection-and-inheritance) · [WordPress General settings](https://wordpress.org/documentation/article/settings-general-screen/)

A home with **Latest articles** lists them in place, at `/` or `/<tag>`; the fixed address `/_pressprout/<tag>/archive` lists them too. A home with a selected publication sends the browser a temporary redirect to its current canonical URL; publish the page at `/` (or `/<tag>`) to serve it at the home itself. Moving the publication changes the destination. Making it private, password-protecting it or withdrawing it brings back that language's latest articles. The desk retains the selection for republication. Existing articles and redirects at a home address take precedence. Reading settings apply separately to each publication host.

Campaign links such as `/?utm_source=newsletter` carry their attribution parameters to the destination. Published archives keep a clean canonical URL.

To keep a static homepage and a separate blog, first publish two Pages, for example **Home** at `/home` and **Journal** at `/journal` in the default language. Select Home as the English homepage, select Journal as the English posts page, then save. Add Journal to your navigation menu so readers can reach it. Choose a separate Page for each additional language that needs a blog.

Journal keeps its published title and permalink. At that address the active theme lists the host’s public Posts in that language, with pinned Posts first, newest first within each group. Clearing the posts page selection restores the original Page content at the same address. Withdrawing the Page closes the public listing until the Page is public again.

Set **Posts per page** to a number from 1 to 100 (default 20). It controls the separate posts page, the latest-articles archive, content-type archives and category and tag archives on this host. Feeds and search results have their own limits. Each additional archive page has a shareable continuation URL.

In **Diagnostics**, a sampled visit to a home with a selected publication reports `homepage_redirect`. The trace shows the reading settings lookup and, when the host has selected articles, one batched lookup for public targets.

#### Pin a Post

Open a built-in Post in the article editor, select **Pin this post** (**Закріпити цей допис** in Ukrainian) and save the draft. Publishing that revision promotes it on the language's latest-articles archive and on its configured blog Page. Clear the checkbox and publish again to remove the pin. Each translation keeps its own setting. The visual editor opens prose in a single writing area. **Code** edits its supported HTML. **Add media** opens image insertion, and **Insert** offers additional content blocks. Articles containing extension blocks retain their structured controls.

The page size still applies when several Posts are pinned. Following **Older posts** continues from the last entry, including when the next page starts with another pinned Post. RSS, Atom, type and taxonomy archives keep chronological order. Search uses its own ranking. The bundled archive theme labels promoted Posts **Pinned** or **Закріплено**. Custom themes can use the same information. [Archive template data](docs/themes-and-modules.md#deterministic-selection-and-inheritance)

WordPress WXR import carries `wp:is_sticky` into a built-in Post. If a previous release imported the article, replay the original WXR and mapping to prepare the pin, then publish the reviewed revision. A Post mapped to a custom type retains the WordPress setting in its source block. The import receipt counts these under `inventory.unsupported.wordpress_sticky_source_retained`. [WordPress sticky Posts](https://developer.wordpress.org/themes/classic-themes/functionality/sticky-posts/)

### Choose what subscribers receive in RSS and Atom

In **Reading settings → Syndication feeds**, set **Feed items** to a number from 1 to 100 and choose **Feed content**. A fresh installation sends the 20 most recent public entries as **Links only**. **Excerpts** sends the published author's excerpt. When it is empty, Pressprout generates a preview from up to 55 words or 400 Unicode characters of the public article. **Full text** sends the same preview alongside the published text, including headings, paragraphs, lists and approved reusable sections. Choose **Save reading settings** to apply both choices to this host.

In the article editor, enter the localized **Excerpt** and save the draft. Publish the revision to update its public excerpt. Clearing the field and republishing restores the automatic feed preview. The excerpt accepts up to 16 KiB of UTF-8 plain text. The built-in archive and search results show it when present. An existing WordPress site's WXR can supply the excerpt. Reapply the original export with the same mapping to update an untouched import, review its draft, then publish. The importer reports a conflict if a local edit would be overwritten. [WordPress excerpt behavior](https://developer.wordpress.org/reference/functions/wp_trim_excerpt/)

Subscribe to `/_pressprout/en/feed.rss` or `/_pressprout/en/feed.atom`. Substitute `uk` for the Ukrainian edition. Each subscription includes public content types in that language, in publication order. The Page assigned to display the blog appears as a link. Media, dynamic module output and custom-field data stay on the website. Readers can follow the canonical link for the full layout.

Full RSS entries carry a short description and the complete text as HTML paragraphs in `content:encoded`. Full Atom entries carry the short preview in `summary` and complete plain text in `content`. Readers can display a compact subscription list and open the full entry. Republishing an edit updates the entry at its stable ID. Withdrawal removes it from the next response. Comment subscriptions have separate moderation and feed rules. [Comment subscriptions](#subscribe-to-comments-across-articles) · [WordPress Reading settings](https://wordpress.org/documentation/article/settings-reading-screen/)

### Keep existing WordPress article subscriptions

Before moving the site, save its main RSS 2.0 and Atom responses while both contain the same Posts. Keep a WXR 1.2 export with the original article permalinks. The import command matches each feed link to one WordPress post ID in the export. It preserves the original RSS GUID and its permalink flag, the Atom entry ID and the Atom feed ID. Article links can then point to new destination paths. [WordPress feed URLs](https://developer.wordpress.org/reference/functions/get_feed_link/) · [Atom identifiers](https://www.rfc-editor.org/rfc/rfc4287#section-4.2.6)

First run the offline preview. Check the counts for matched Posts and for password-protected Posts excluded from the public subscription. If publication changed the membership between captures, take both snapshots again. Duplicate or ambiguous identities must be reconciled before applying the capture.

```sh
pressprout import wordpress feeds --wxr site.xml --rss original.rss --atom original.atom
```

After importing the articles, apply the capture using the same source key and the destination type used for WordPress Posts. Each host binds to one source and one article type. Rehearse the binding on a restored copy before cutover. Replaying the same capture is safe. Further matching pairs of snapshots can add older entries from the same subscription.

```sh
pressprout import wordpress feeds --wxr site.xml --rss original.rss --atom original.atom \
  --apply --site-id "$SITE_ID" --host-id "$HOST_ID" --type-id "$POST_TYPE_ID" --source-key newsroom
```

Set `PRESSPROUT_WORDPRESS_FEED_SOURCE=newsroom` on each serving instance and restart it. For a subdirectory installation such as `/network/news/`, also set `PRESSPROUT_WORDPRESS_FEED_BASE=/network/news/`. Route the site's original host and path to this instance. Check the pretty URLs `/feed/` and `/feed/atom/` and the query forms `/?feed=rss2` and `/?feed=atom` under the site's base path. These URLs serve the captured subscription directly.

This mixed-language subscription includes captured public Posts and native public articles of the selected type, ordered by publication time. A WordPress import enters it once its original identity has been captured. Unpublishing an article removes it. The localized Pressprout feeds retain their existing IDs and membership. To disable the compatibility routes, clear the source and base settings on each serving instance and restart it. Category, author and per-article subscriptions each have a different membership and are outside this main-feed mapping.

**Event subscriptions.** Capture the Event RSS and Atom responses separately from Posts and add `--events` to the preview and apply commands above. Use the destination Event type UUID. To retain the source theme's RSS extensions, pass `--event-field-map event-fields.json` on apply. Its `fields` object maps names such as `start_date`, `status`, `venue_enabled` and `venue` to public destination field UUIDs. The optional `product_terms` and `training_category_terms` arrays specify eligible taxonomy term UUIDs in priority order. The first matching assigned term supplies its current label in the article language. A true venue toggle enables venue details. An open status enables a registration link to the current public article.

Set `PRESSPROUT_WORDPRESS_EVENT_FEED_SOURCE` to the import source key on every serving instance. Set `PRESSPROUT_WORDPRESS_EVENT_FEED_BASE` for a subdirectory installation. Check `/?post_type=event&feed=rss2` and `/?post_type=event&feed=atom` under that base. The reader sees published Events ordered by publication time. Each format keeps its own captured entry identifiers when an Event moves. Password-protected source Events are excluded.

### Run the bilingual demo

Use a separate local database for the sample resource library.

```sh
go run ./cmd/pressprout migrate
go run ./cmd/pressprout check
go run ./cmd/pressprout demo --locale en
go run ./cmd/pressprout demo --locale uk
```

The demo registers a resource type, creates linked English and Ukrainian items, publishes them, and renders the requested page to stdout. Repeated runs reuse the same identities. Run the following command with the demo's site and host IDs to serve both pages.

```sh
go run ./cmd/pressprout serve --site-id 019ac000-0000-7000-8000-000000000001 --host-id 019ac000-0000-7000-8000-000000000004
```

Open `http://localhost:8080/resources/field-guide` or `http://localhost:8080/uk/resources/polovyi-dovidnyk`: the demo serves English, its default language, at `/` and Ukrainian below `/uk/`. The public listener binds to `127.0.0.1:8080` by default. Use `localhost:8080` in the browser because the server matches the request's host and port against the public origin. The operations listener binds separately to `127.0.0.1:8081` and serves `/healthz` for liveness and `/readyz` for database/schema readiness. Probe readiness from a second terminal.

```sh
go run ./cmd/pressprout healthcheck
```

Use `--public-origin`, `--listen` and `--ops-listen` on `serve` to change the origin and listeners. If you change the operations address, pass the new readiness URL to `healthcheck --url`.

### Open the publishing desk

The publishing desk, built-in public pages and email templates ship with 30 interface languages.

Arabic, Bulgarian, Chinese (Simplified), Croatian, Czech, Danish, Dutch, English, Finnish, French, German, Greek, Hebrew, Hungarian, Indonesian, Italian, Japanese, Korean, Norwegian Bokmål, Persian, Polish, Portuguese, Romanian, Slovak, Spanish, Swedish, Thai, Turkish, Ukrainian and Vietnamese.

Choose **Interface language** on the sign-in screen or in the desk. **Browser default** uses the first supported language in the browser's preferences. An explicit choice is remembered across tabs on the same admin origin. Switching keeps unsaved edits in place. Arabic, Hebrew and Persian use right-to-left layouts. Some specialized tools and diagnostic details can still display English.

Set reader languages separately under **Settings → Reading**. Public pages use the language of their edition. Article text, custom schema labels and theme overrides use the wording supplied by the site.

#### Translate the desk

The desk is written in English. Each catalog lists its English texts under a namespace, by convention its path below `admin/src`:

```ts
export const trashMessages = defineMessages("features/content/trash-messages", ["Delete permanently", "{count} articles deleted permanently."]);
export const removed = definePlural("features/content/trash-messages", {one: "{count} article removed.", other: "{count} articles removed."});
```

Translations live in `admin/src/locales/<tag>.json`, one file per BCP 47 tag (`uk.json`, `pl.json`, `pt-BR.json`), grouped by namespace and keyed by the English text. A counted message is keyed by its English `other` form and lists the plural forms its language needs:

```json
{"features/content/trash-messages": {"Delete permanently": "Видалити назавжди", "{count} articles removed.": {"one": "Вилучено {count} статтю.", "few": "Вилучено {count} статті.", "many": "Вилучено {count} статей.", "other": "Вилучено {count} статті."}}}
```

To add a language, add its catalog file and run `npm run build` in `admin/`: the build lists the catalogs in `admin/src/desk-locales.json`, and the language appears under **Interface language**, named in its own language. A message a catalog does not translate falls back from a regional catalog to its language (`pt-BR` to `pt`) and then to English. The desk loads only the catalogs of the language in use. `npm test` checks message coverage, placeholders and plural forms for the bundled languages.

Branches written before this layout kept Ukrainian values and a `pl` object inside each catalog. After merging one, run `node scripts/convert-catalogs.mjs` in `admin/`: it converts those catalogs and merges their texts into the locale files.

The server follows the same rule: its texts are English in code, and each language adds catalog files named by its tag. Public pages, forms and download pages read `internal/i18n/locales/<tag>.json` (namespaces `public`, `forms`, `downloads`, and the month and weekday names under `dates`, which `node scripts/date-names.mjs <tag>` writes from CLDR); built-in mail texts read `internal/mail/templates/locales/<tag>.json` (`{"<notification>": {"subject": …, "body": …}}`; `node scripts/convert-mail-builtins.mjs` moves texts a branch added inline); the built-in theme reads `internal/rendering/locales/<tag>.json` and the visual design `internal/themes/visual/<tag>.json` in the theme catalog format. A missing text falls back from a regional catalog to its language and then to English.

For example, a Ukrainian-speaking editor can edit an English article, enter English alt text and publish the English URL. Its content language, permissions and translations follow the article. Choosing a different interface language leaves the calendar in its selected time zone. [Language behavior](docs/publishing.md#localized-and-shared-values)

After migrating and seeding the demo, put a password of at least 15 characters in a private file outside the project. Create the first account with the path to that file. The password stays out of the command line.

```sh
go run ./cmd/pressprout user bootstrap --site-id 019ac000-0000-7000-8000-000000000001 --username editor-admin --password-file /path/to/private/password
go run ./cmd/pressprout serve --site-id 019ac000-0000-7000-8000-000000000001 --host-id 019ac000-0000-7000-8000-000000000004 --admin-origin http://desk.localhost:8080 --preview-origin http://preview.localhost:8080
```

Open `http://desk.localhost:8080/admin/` and sign in. The desk lists drafts and publications visible to the account. Select an article, save a new draft and open a preview of its saved revision. Publishing selects an exact revision, path and visibility. Run a worker in a second terminal to process scheduled publications and record committed publication events.

Select **Export my account** next to **Sign out** to download `pressprout-account.json`. Any signed-in user, including a translator limited to one language, can download their own site ID, account ID, username, role, capabilities and grant restrictions. The file includes the number of active sessions and their earliest and latest expiry times in UTC. Changing a grant or recovering the account revokes existing sessions, so the user signs in again to get an updated export.

Site operators can attach private fields to a user profile. With `PRESSPROUT_SITE_ID` set, run `pressprout user fields define --key byline --file byline.json --expected-version 0`. Use the same JSON `title` and `fields` as a site options page. Open **Users**, select the account, then edit **Private profile fields**. One edition belongs to that account across all languages. To inspect the saved values, run `pressprout user fields show --key byline --user-id "$USER_ID"`. If another operator changes the definition or the values, reload and review the competing edit before saving.

Members can open **Export my profile fields** and download each saved group as a separate JSON file. The corresponding session API lists groups with `GET /api/v1/session/export/fields` and serves a group at `GET /api/v1/session/export/fields/{key}`. The list uses an `after` cursor. Erasing the account removes its saved values.

**Review an article.** Open **Editorial review** on a saved article, choose a reviewer and request review. The reviewer can open **Reviews → Assigned to me**, inspect the submitted snapshot, create its theme preview, add comments and approve or request changes. Each decision belongs to that revision. Once an article enters review, its next publication or scheduled publication requires approval for the selected revision. The previous public edition stays available during review.

**Recover unsaved changes.** Reopen the article in the same browser and account and choose a copy under **Recover unsaved edits**. If a colleague also edited a field or a native block, compare its original, saved and recovered values and choose which one to keep. Edits to separate blocks carry forward together. Competing changes to the block order, or an edit to a block the other author removed, open the full article body for comparison. Select **Save draft** to write the result to the server. Each tab keeps its own copy. Signing out clears the account's local copies.

**Edit an article with others.** Colleagues who open the same article appear as avatars in the editor header, with a marker on the title, block or field each one is in. Typing in a place holds it; a place someone else holds shows **Take over**, and the previous holder is told. When a colleague saves, the desk merges their revision into your open draft and asks only about places you both changed. To let one editor at a time change an article, turn on **Exclusive editing** under **Settings → Writing**: the server then refuses saves by other accounts, integration keys and agents while someone holds the article. Proxies in front of the desk must pass `GET /api/v1/content/{id}/live` as a server-sent event stream without buffering; it ends every 20 minutes and the browser reconnects. [Concurrent edits](docs/editorial-workflows.md#recover-work-and-coordinate-concurrent-edits)

**Check the calendar.** Open **Calendar**, select a time zone and date range, and use the locale and owner filters to find a publication. Open an entry to manage its schedule. At a daylight-saving transition the calendar displays the offset alongside the time.

**Set a publication window.** A publisher can schedule an exact revision to go live and enter an end time in the same operation. A successful launch arms the withdrawal for the edition it actually published. For an existing publication, the publisher can schedule a withdrawal or replacement. An intervening manual publication makes the old action stale. Other language editions keep their own schedules.

**Review media rights.** Open a version in **Media** to record the creator, credit, license, permitted use, territory and validity period. The expiration report accepts a date range. Each edit creates a new rights revision. Use **Where used** to find selected occurrences in drafts, scheduled revisions and public editions before replacing an asset.

**Assign quality findings.** Open **Content quality** or **Draft findings** on an article. The desk reports broken internal article links, informative images with empty alternative text, overdue review dates and stale translations. Mark intentional decoration on the image block itself. Under **Review date and translation source**, an editor can set a UTC deadline and inspect the source revision before acknowledging a translation. A scoped user can see that their translation needs review while source access follows the user's own grants.

Run a changed-only worker to check saved drafts after edits, imports and restores. Each batch uses the chosen account's draft read and edit grants. Set the same public origin and installed theme configuration used by the serving process.

```sh
pressprout quality sweep --site-id "$SITE_ID" --host-id "$HOST_ID" --actor-id "$EDITOR_ID" --public-origin https://library.example --changed-only --page-size 25 --every 1m
```

Without `--every`, the changed-only command processes one batch. The database keeps pending revisions across worker restarts, combines successive saves of an article, and retries incomplete checks with backoff. Each JSON receipt reports claimed and checked drafts, deferred retries, drafts superseded during checking, failed checks and unchecked links. Refresh **Draft findings** to see the current revision's queue status. Relative links without a public article path may remain unchecked until a path is available.

Run a periodic full sweep for issues that can appear without a save, such as an overdue review, an updated translation source or a changed link destination. Its cursor file lets an interrupted scan resume after the last complete batch.

```sh
pressprout quality sweep --site-id "$SITE_ID" --host-id "$HOST_ID" --actor-id "$EDITOR_ID" --public-origin https://library.example --checkpoint /var/lib/pressprout/quality-cursor.json --every 6h
```

```sh
go run ./cmd/pressprout worker --site-id 019ac000-0000-7000-8000-000000000001
```

The worker polls for newly available work. Add `--once` to process currently claimable work and exit on the first idle pass. After an interruption, another worker can reclaim a publication delivery when its lease expires and the database releases the previous transaction's row lock. A continuously running worker checks again on its next poll.

One hostname can serve the public site, desk and private previews. For a site at `https://example.org`, start with `pressprout serve --public-origin https://example.org` and add the options for the features you want.

| Features | Additional serve options | Addresses |
| --- | --- | --- |
| Public site only | None | `example.org/` |
| Public site and desk | `--admin-origin public` | Also `example.org/admin/` |
| Public site, desk and previews | `--admin-origin public --preview-origin public` | Also `example.org/preview/<token>` |

The value `public` reuses `--public-origin`. Either feature can also use an explicit origin, such as `--admin-origin https://desk.example.org` or `--preview-origin https://preview.example.org`. A shared desk reserves `/admin/` and `/api/v1/` on that origin. Shared previews reserve `/preview/`. Point each chosen hostname at the same listener and preserve the original Host header behind HTTPS.

A dedicated desk hostname isolates the editor's browser session from scripts on the public site. When the desk shares the public origin, trust every script the public site loads, including third-party scripts. Previews block scripts, send `private, no-store` and require a link issued by the desk. The link pins the revision and managed theme, expires within ten minutes and depends on the originating session. Omit `/preview/` paths from reverse-proxy request logs because they contain the temporary credential.

The `user create` and `user grant` commands accept built-in and site-defined roles. A role is a set of area capabilities, and each capability holds its whole area:

| Capability | Covers |
| --- | --- |
| `content` | Drafts of every type with all their fields, translations, block patterns and the text assistant |
| `seo` | SEO fields and focus keyphrases, site SEO settings, redirects and the 404 report |
| `publish` | Publishing, scheduling, Trash and permanent deletion |
| `media` | The media library, image descriptions and rights, and image generation |
| `menus` | Navigation menus and their locations |
| `taxonomy` | Categories, tags and their translations and aliases |
| `discussion` | Comment moderation and discussion settings |
| `forms` | Form entries |
| `themes` | Customizing, designing, previewing and activating installed themes |
| `analytics` | Site statistics and their settings |
| `downloads` | Protected downloads, their terms and the download log |
| `users` | Accounts, roles, sign-in security and IP lists |
| `settings` | Site settings, content types, modules, mail, writing guides, imports, backups and diagnostics |

Reading and previewing drafts come with `content`, `seo` or `publish`. An administrator holds every capability, an editor holds `content`, `seo`, `media`, `taxonomy`, `discussion` and `forms`, a publisher holds `publish`, and a translator holds `content` and `seo` within one required language. Content, SEO, publishing, discussion and forms work within a grant's language; the other areas need a grant without one. Add `--content-id` to scope a grant to an article. Define a custom role with `role set`, giving it a stable ID such as `custom:reviewer` and one `--capability` flag per capability. List a site's definitions with `role list --site-id "$PRESSPROUT_SITE_ID"`. A grant change or password recovery revokes that account's existing sessions.

The desk calls the versioned REST API on its own origin. Its machine-readable contract is available at `/api/v1/openapi.json`. A write to an existing draft uses the strong `ETag` from its last read as `If-Match`. A stale write returns 412 with the current version. [Editorial API specification](internal/httpapi/openapi.json)

For a separate website or application that reads published content, turn on the `headless-api` [built-in module](#turn-built-in-modules-on-and-off) with `pressprout module enable --module headless-api`. The public origin then offers locale and type discovery, paginated article summaries and a safe core presentation of each current public article under `/_pressprout/api/v1`. It uses the site's public Gate and IP rules and requires no desk session. For direct browser reads, explicitly allow each frontend with `--public-content-api-origin https://frontend.example`; credentials and private APIs remain separate. [Public content API guide](docs/public-content-api.md) · [Public OpenAPI specification](internal/httpserver/content_api_openapi.json)

### Manage the media library

Open **Media** as a site operator. The library shows one tile per file, its newest version, with a thumbnail for JPEG, PNG, GIF and WebP images. Switch to the list for a table with type, size, sharing, usage and date. Filter by type, by the month of the newest upload and to unattached files, which no article revision or download package uses, or search by the start of a filename. The address keeps these choices, so a filtered library can be bookmarked and reloaded.

To upload, choose **Add new media file** and select files, or drop them anywhere on the library. Each file shows its progress; a failed file can be retried. A file stays private until you share it with editors. Uploads are limited to 128 MiB per file.

Select a file to open its attachment details. Set its **Alternative text** and **Caption** for each content language: editors start from these texts when they insert the image, and each article keeps its own copy, so a later change here leaves saved articles untouched. The **Versions** tab uploads a replacement version and shows earlier ones; a replacement starts with the shown file's newest alternative texts, captions, description and rights, which you can then change without touching the earlier version; **Rights**, **Usage** and **Download package** apply to the version shown.

**Delete permanently** removes a file with all its versions, rights history, description, texts and prepared public images. Files that an article revision (including older revisions) or a download package uses are kept and reported; remove those references first. Choose **Bulk select** in the grid, or the bulk action in the list, to delete several files at once. The stored bytes remain in the private files directory until a media prune removes them.

### Prune unused media files

Deleting a media file, or withdrawing a prepared public image, keeps the stored bytes in the private files directory and its S3 mirror, because a database backup taken earlier may still name them. `pressprout media prune` deletes the originals and renditions that no record has named for a grace period. It is a dry run unless you add `--apply`, and it reports files and bytes for each store as JSON:

```sh
pressprout media prune --private-files-dir /srv/pressprout/private
pressprout media prune --private-files-dir /srv/pressprout/private --apply
pressprout media prune --private-files-dir /srv/pressprout/private --download-s3-config-file /run/secrets/download-mirror.json --apply
```

The default grace period is 30 days (`--grace 720h`, at least `24h`); keep it longer than the age of the oldest database backup you might restore without its files. A file is deleted only when no file version of any site and no prepared public image names it, and both its release time and its file time are older than the grace period. `deleted` counts what the run deleted (or would delete), `referenced` what live records still use, `waiting` what is still inside the grace period, and `unclocked` unreferenced files without a release time, such as leftovers from an interrupted upload; an applied run starts their grace period, so a later run removes them. With `--download-s3-config-file`, each site's copy in the mirror follows the same rules. Backup bundles and files that are not named by their SHA-256 digest are never touched. The command refuses to run while a restore is in progress. [Media prune](docs/storage.md#permanent-deletion-and-media-prune)

### Review an expiring image license

Open **Media rights** in the publishing desk. Select draft, scheduled or public usage, enter the UTC date range and optionally filter by territory. **Where used** lists the articles you can access that use that shared version in the selected stage. Operators find expiring terms across the whole library on the same screen and open a version's terms in **Media**.

For example, if a Ukrainian photograph's license expires before a scheduled release, a publisher can select the scheduled occurrence and compare its alt text, caption and approved image dimensions with a replacement, even if someone has since edited the draft. An editor can replace the selected occurrence in the working draft and save a new revision. Review and publish or reschedule that revision to change what readers see. [Media rights workflow](docs/editorial-workflows.md#media-rights-and-replacement)

### Manage a teammate's site access

To add a teammate, open **Users › Add user**, enter a username and choose the role. On a server that sends account recovery mail, **Email an invitation to choose a password** asks for their address: the invitation's link works once, within 72 hours, and the address becomes the account's recovery address. The account cannot sign in until the link is used. Otherwise choose **Set a first password now** and give the password to the teammate through a private channel.

Sign in as a site-wide administrator and open **Users**. Filter the list by role or search by the start of a username, choose **Edit** on the account, and review its current role and language. To limit an editor to Ukrainian drafts, select **Translator**, enter `uk` as the locale and choose **Save grant**. The list of roles includes the site's custom roles.

A changed grant expires the account's current sessions. The teammate signs in again with their existing password. Saving your own changed grant also requires signing back in. The site keeps at least one unrestricted administrator. If another operator updates the account first, **Reload current grant** shows their decision before you make a new one.

Open **Grant history** on an account to see who changed its access through the desk or managed-grant API, when it changed, and its previous and new scopes. An account added in the desk also shows its first grant. **Account activity** lists changes to how the account signs in or recovers access. [Access and languages](docs/publishing.md#example-site-roles)

To define a custom role, open **Users › Roles** and choose **Add role**. Name it, check its capabilities in the highlighted column of the matrix and choose **Add role** again; the ID (`custom:` and a lowercase name) cannot change later. **Edit** on a custom role's column changes its name and capabilities. A capability change signs out every account holding the role, so the desk asks first; a new name keeps them signed in. A role can be deleted once no account holds it. Built-in roles are fixed. An account with the `users` capability manages accounts and roles within its own capabilities; only an administrator hands out a capability it lacks or the Administrator role, or changes an administrator's account. **Role changes** lists who changed which role and when. The `pressprout role` commands remain for scripted setups.

### Recover access to the publishing desk

On a site with recovery enabled, choose **Forgot your password?** on the sign-in screen and enter your username. The link arrives in the interface language you used to request it. Open the email within 30 minutes, enter the new password twice, then sign in. Changing the password closes all existing sessions for that account. The confirmation email uses the interface language selected when you submit the new password.

To enable recovery, give the server and mail workers the same private key file containing 32 random bytes encoded as 64 hexadecimal characters. Set `PRESSPROUT_ACCOUNT_RECOVERY_KEY_FILE` on the server and each worker or `mail drain` process. On the server also set `PRESSPROUT_ACCOUNT_RECOVERY_FROM` to a sender accepted by the site's configured SMTP relay. The reset link uses the configured admin origin. On Unix, the following creates a private key file. Use a fresh filename in a trusted directory and distribute the same file to the processes.

```sh
(umask 077; set -C; openssl rand -hex 32 > pressprout-recovery.key)
```

Account holders set their own address: open **Profile**, then **Account recovery**, enter the new address and the current password, and open the confirmation link mailed to that address within 24 hours. The previous address stays in use until then; a newer request, or a password, authenticator or role change, cancels the pending one. **Remove the recovery address** also asks for the password. Alternatively, a trusted operator verifies the editor's mailbox and enrolls it explicitly. Put the bare address on one line in a private file and run the command against the intended site. Run it again with a replacement file to change the address. Use `--clear` in place of `--email-file` to remove it. Either change invalidates the outstanding link. After restoring a native backup, verify and enroll current addresses again.

```sh
pressprout user recovery-email --site-id "$PRESSPROUT_SITE_ID" --username "$PRESSPROUT_USERNAME" --email-file "$PRESSPROUT_RECIPIENT_FILE"
```

`pressprout user lookup` reports `recovery_address_enrolled`, which is true once the account has a confirmed recovery address; it never prints the address.

A site administrator can also open the account under **Users** and choose **Send password reset link**. It mails the same single-use link to the account's recovery address, in the administrator's desk language, and says when the account has no recovery address or an earlier link still works.

If the editor has lost access to the mailbox or the site has no recovery mail configured, a trusted operator can set a replacement password from a private file.

```sh
pressprout user recover --site-id "$PRESSPROUT_SITE_ID" --username "$PRESSPROUT_USERNAME" --password-file "$PRESSPROUT_PASSWORD_FILE"
```

The operator reset also closes existing sessions and invalidates outstanding links. [Identity and request context](docs/platform-services.md#identity-and-request-context)

### Share a private published article with a password

Publish the chosen article revision with **Private** visibility. In **Publication password**, enter a new password of at least 15 characters and select **Set password**. Share **Open reader link** and the password with the intended readers. They enter the password on the public site without a publishing desk account. Use an HTTPS public origin outside local development.

The password opens the selected published revision. Draft previews keep their separate access flow. Reader access lasts up to 24 hours. **Change password** and **Remove password** revoke access already granted to readers. Republishing requires setting a password for the new edition, even when the same revision is selected again.

The active theme displays approved featured, inline and gallery images when the server has a private files directory. The reader password grants access to these renditions on the article route. Original files and protected downloads use separate access controls. The article stays out of public search, feeds and sitemaps. [Publication behavior](docs/publishing.md#password-protected-articles)

### Request local AI writing suggestions

The publishing desk can ask an installed Ollama model to compose a new article from a brief or revise selected parts of a saved draft. Add `--ai-text-model granite4.1:8b` to the site's existing `serve` command and choose a locally installed model that supports tool calls. Accounts with the content capability can use it within their grant. Omitting all AI options leaves the assistant disabled.

Pressprout connects to `http://127.0.0.1:11434` by default. Set `--ai-ollama-origin` to reach Ollama elsewhere: plain HTTP reaches loopback, a private-network address (RFC 1918, such as `http://192.168.100.100:11434`, or an IPv6 unique local address) or a single-label container name such as `http://ollama:11434`; any other host needs HTTPS. A plain HTTP connection whose address resolves outside the private network is refused. Behind a gateway that wants a bearer key, such as an Llm gateway `llmk_` key, put the key in a private file and pass `--ai-ollama-key-file` (`PRESSPROUT_AI_OLLAMA_KEY_FILE`). The matching environment variables are `PRESSPROUT_AI_TEXT_MODEL` and `PRESSPROUT_AI_OLLAMA_ORIGIN`. Each editor-facing instance needs access to its local model. Pressprout checks the model's local weights metadata and tool support before sending editorial text. Ollama's `OLLAMA_NO_CLOUD=1` setting also disables cloud features for other clients of that daemon. [Ollama local configuration](https://docs.ollama.com/faq#how-do-i-disable-ollamas-cloud-features)

On **New article**, choose the content type and language, open **Compose with AI** and enter a brief. The local model receives the brief and the language. It proposes a title and up to eight paragraphs or headings. Select the parts you want and choose **Add selected text to form**. Accepted blocks follow your own blocks in the proposed order. Review the result, enter a slug if needed and use **Create draft**. Accounts restricted to an existing article can request suggestions on that article where permitted.

On a saved draft, use **Insert text with AI** to add a section. Choose the beginning, the end or a position after an existing root block, and describe the addition. The model receives the brief and article language. Select any proposed paragraphs and headings, then choose **Insert selected text into form**. The desk preserves the model's order and asks for a fresh proposal if the insertion point changes. **Save draft** records the additions.

Open **AI writing suggestions** to revise existing text. Choose up to eight fields from the article title, native paragraphs and headings, individual formatted text runs, inline image alt text and captions, or title and description overrides for search, Open Graph and Twitter. In a formatted heading or a rich-text block, you can select just the words of a link. The model receives those words. The desk preserves the destination, text styling and surrounding spaces. Search the field list to locate text in a long article.

To draft or revise image text, describe the details you have observed in the brief. Each suggestion belongs to one occurrence in the saved article. Decorative images can have a visible caption and keep an empty alt attribute. An empty SEO override sends an empty string even when a published preview inherits text from another field. The model may return a subset of the selected fields. The desk names fields that received no proposal, so you can request those separately. Review each proposal, use or dismiss it, then select **Save draft** to create a revision. A newer saved revision requires a fresh comparison.

You can combine tools in one revision. For example, insert a paragraph, accept a search description, then select a shared illustration with **Find an image with AI**. Edit the wording and alt text in the form and choose **Save draft** once. The current public version stays visible until a publisher releases the draft.

The local model has up to two minutes for a proposal, including cold start. A proxy in front of the desk should allow at least 130 seconds for these requests. Each application instance admits two concurrent proposals across composition, block insertion, text review and media recommendations and returns HTTP 429 when both slots are busy. Timeout or provider failure leaves draft editing available. The application logs the initiating account, site, operation and provider outcome, with the form and type IDs for composition or the article and revision IDs for a saved draft. [Editorial API](internal/httpapi/openapi.json) · [Ollama chat tools](https://docs.ollama.com/api/chat)

#### Site writing guides

Open **Writing guides** as a site operator, enter the language tag and load its current guide. Enter house terminology or other editorial instructions and save. Each language tag has its own text. For example, `uk`, `en` and `en-GB` can each have different guidance. The limit is 4096 UTF-8 bytes per guide. To clear an existing guide, save empty instructions. Operators can maintain guides while every AI provider is disabled.

When composing, inserting paragraphs or requesting writing and SEO edits, preview the guide for the article's language and select **Use this writing guide** to include it in that request. You can also send the brief on its own. If another operator changes the selected guide before the proposal returns, review the current wording and request a new proposal. Media search and illustration generation use their own briefs. [Editorial tools](docs/editorial-workflows.md#ai-editorial-assistant)

### Connect an external AI client to a saved article

Turn on the `agents` [built-in module](#turn-built-in-modules-on-and-off), which needs `api-keys`, in **Settings › Modules** or with `pressprout module enable --module agents`. An editor with read and edit access to an article can then share its saved revision with a Model Context Protocol (MCP) client. This works independently of the CMS's local model configuration. The external client controls which model receives the tool results.

1. Open the saved article in the publishing desk and expand **External editorial client**. Choose which saved fields to share. The client can propose a paragraph, a search description or an eligible library cover according to those choices. A site operator with image generation configured can also choose **Allow the client to propose an artwork brief**. Choosing only this option shares the article ID, language and revision identifiers. The text, SEO and media library each require their own permission.
2. Choose **Create external access token**. Copy the token displayed there into a local file readable only by your account. The connection lasts up to 15 minutes and ends earlier if the issuing session expires. Replacing the token discards its pending proposal.
3. Configure a standard-input/output server in your MCP client. For example, the Copilot user configuration (`~/.copilot/mcp-config.json` by default) accepts the entry below. Use the admin origin shown in the desk and the absolute path to your token file on the machine running the client. Set `command` to the full path to the Pressprout executable if it is outside that client's search path. Remote admin origins require HTTPS. Local development also accepts loopback HTTP. [Copilot MCP configuration reference](https://code.visualstudio.com/docs/agents/reference/mcp-configuration)

   ```json
   {
     "mcpServers": {
       "pressprout": {
         "type": "stdio",
         "command": "pressprout",
         "args": ["mcp", "--admin-origin", "https://desk.example.org", "--token-file", "/home/editor/.config/pressprout/article.token"],
         "tools": ["read_draft", "list_cover_images", "submit_proposal"]
       }
     }
   }
   ```

   In a native Windows client, use the full path to `pressprout.exe` and a Windows path for the token file. You can also launch a Linux installation through WSL. Set `command` to `wsl.exe` and prepend `["-d", "Ubuntu", "--", "/usr/local/bin/pressprout"]` to `args`. Substitute your distribution and installed binary path. The token file path and admin origin must be accessible inside that distribution.

4. Ask the client to use `read_draft`, optionally find an approved cover with `list_cover_images`, then send its selections with `submit_proposal`. For example, ask it to write one Ukrainian paragraph, suggest a search description and choose a cover from the shared library. A connection accepts one proposal, including an identical retry.
5. Return to the desk and choose **Refresh external proposal**. Compare the proposed wording with the article, including names, dates and times. Use **Preview proposed cover** to see the approved JPEG, then accept or dismiss each change. The preview also works for a translator whose grant covers the article's language. If an operator withdraws the image, you can still review its accompanying text and search description. **Save draft** records the staged changes in one revision. Publication remains a separate action. If another editor saves first, reopen the latest draft and create a fresh connection for it.
6. For new artwork, ask the client to submit an `artwork_brief` with a `brief` of up to 4096 UTF-8 bytes and a `placement` of `featured` or `inline`. Refresh the proposal and review both. **Dismiss artwork proposal** uses zero generation allowance. **Approve and generate image** reserves one job against the site's daily limit. Confirming in a second tab returns the same job. Preview the resulting private image, prepare its rendition and stage it in the article. For inline artwork, choose its exact position in the current draft before saving.

   For example, a client with artwork-only permission can call `submit_proposal` with these arguments. Giving a local model this shape can help it produce a valid tool call.

   ```json
   {
     "artwork_brief": {
       "brief": "Draw an oak leaf in ink on a plain background, with the veins visible.",
       "placement": "inline"
     }
   }
   ```

**Revoke external access** ends the connection immediately. Signing out, losing article access or changing the saved version also invalidates the token. To share another revision, write its fresh token to the file and restart the Pressprout MCP server in your client. Restoring a backup discards its connections and pending proposals. A previously queued artwork job enters the same recovery hold as other unfinished image requests, so an operator can reconcile it before another submission. [Image generation](#generate-an-illustration-while-editing-an-article) · [Editorial workflows](docs/editorial-workflows.md#ai-editorial-assistant)

For a pre-registered remote client, a separate opt-in OAuth flow lets an editor approve read-only access to one saved article and selected fields. The deployment must configure the client and canonical HTTPS origins explicitly. [Remote MCP setup and limits](docs/remote-mcp.md)

If a publisher changes the password on a private edition during an AI review, reopen the draft and issue a fresh connection. The article version changed even though the published revision stayed the same. Text and SEO accepted through the new connection can be saved together as a newer draft. Readers using the new password continue to see the edition the publisher selected.

### Check names, times and exact wording in AI suggestions

In a text proposal, open **Check exact phrases**. Enter one name, time or phrase per line. For example, enter the venue `Оберіг` and the time `14:30` on separate lines. Each suggested title, paragraph or SEO field shows which phrases it contains and which are missing. This also works when reviewing a new article or inserting blocks into a saved draft.

The comparison respects capitalization, spacing and whole words. A different grammatical ending is reported as missing, and canonically equivalent Unicode forms match. The phrases stay in the current browser review. You can accept an intentional inflection, correct the staged wording, or dismiss the suggestion before saving. Browsers with `Intl.Segmenter` support offer this control. [Editorial workflow](docs/editorial-workflows.md#ai-editorial-assistant)

### Find an existing image with AI

In **Media**, an operator can choose **Edit description** on a version and describe what the image shows. For example, describe `IMG_0142.jpg` as “Reading room inside the library” and `IMG_0143.jpg` as “Entrance to the library from the street”. Save each description and prepare the versions for the intended placement. A description belongs to that specific version and can be edited or cleared.

On a saved article, open **Find an image with AI**, describe the image you want, and choose **Featured image** or **Inline image**. Enter `library` under **Description search words** to let the local model compare both descriptions, or `reading room` to narrow the library results first. You can also supply a literal filename prefix. The search matches all supplied words in any order and ignores case. It takes up to eight distinct words and 256 UTF-8 bytes.

The local model receives the brief, article language, placement and up to 12 eligible filenames. Entering description search words also shares the matching library descriptions. Editors see shared versions with the chosen rendition approved. Operators can also choose eligible operator-only versions. An empty result completes without calling the model.

Preview the recommended JPEG in the article. Select **Use as featured image**, or supply alt text and an optional caption for this occurrence and choose **Append suggested inline image**. The article's alt text and caption are separate from the library description. **Save draft** records the placement. The usual publication workflow releases the revision. [Editorial workflow](docs/editorial-workflows.md#ai-editorial-assistant)

### Generate a private image

An operator can generate one 512 × 512 image from a brief in **Media → Generate a private image with AI**. This uses the native asynchronous API of a local `stable-diffusion.cpp` server. Configure the server with a recipe and installed component files, then put those catalog IDs in a small JSON file readable by Pressprout. For example, an SDXS installation with one checkpoint could use the following selection. Substitute the recipe and component IDs from your server. [Native image API](https://github.com/leejet/stable-diffusion.cpp/blob/master/examples/server/api.md)

```json
{"recipe":"sdxs","models":{"model":"checkpoints/sdxs-512.safetensors"}}
```

Add these options to the site's existing `serve` command, alongside `--admin-origin` and `--private-files-dir`. Generate a UUID once for the daemon and keep it across restarts. Use the same UUID only on instances that reach the same provider job catalog.

```sh
--ai-image-origin http://127.0.0.1:1234 \
--ai-image-model-file /etc/pressprout/image-model.json \
--ai-image-provider-id "$IMAGE_PROVIDER_UUID" \
--ai-image-daily-limit 10
```

The image server can run on another machine. `--ai-image-origin` follows the same rules as the editorial assistant's
Ollama origin, and `--ai-image-key-file` sends a bearer key from a private file.

The daily limit defaults to 10 new requests per site and accepts values from 1 to 1,000. Configure the same limit on each instance serving that site. They share one database counter. Each reservation counts for its UTC day, including jobs that fail or are cancelled. Keep an instance with the original provider identity and model selection running while its jobs finish. A job awaiting submission retains its brief in the database. An acknowledged provider ID lets a restarted worker resume polling. A lost submission acknowledgment appears as **Outcome uncertain**. Review that state before abandoning it or requesting a new image. An explicitly abandoned request may still have consumed provider resources.

When the job completes, choose **Preview generated image**. The media library contains one private JPEG for that request, with embedded source metadata stripped. Review rights, share with editors if needed, and prepare the featured or inline rendition. In the article draft, select the version as a **Featured image** or use **Add image** to supply contextual alt text and a caption. The normal release workflow controls public delivery. [Featured images](#featured-images) · [Inline images](#inline-images)

#### Generate an illustration while editing an article

On a saved article, an operator with edit access can open **Generate a private image with AI**. Enter a brief, choose **Illustration placement** and select **Generate private image**. Choose the featured image, either end of the article body, or a position after a particular block. Only the brief goes to the image provider. You can collapse the panel and continue editing while the request runs.

When the image is ready, open **Preview generated image** and review the result and its usage rights. Choose **Prepare featured rendition** or **Prepare inline rendition** if the intended public rendition still needs approval. For an inline image, enter contextual alt text or mark it decorative. The caption is optional. **Set generated cover** or **Insert generated image** updates the working draft. Use **Save draft** to record it and the ordinary publish action to release it.

The tab remembers the selected request ID for this account and article across a reload. Reopening a recovered image asks you to confirm its placement. Changing the saved revision, replacing the selected cover or editing the block order at the insertion point also requires a fresh choice. **Use this placement** reuses the completed image and its existing job.

### Erase a site account

A local operator can erase a person's site login and access. First look up the account on the intended site and check its immutable user ID. Use that ID for the erasure and keep the JSON receipt with the site's private recovery records.

```sh
pressprout user lookup --site-id "$SITE_ID" --username retiring-editor
pressprout user erase --site-id "$SITE_ID" --user-id "$USER_ID" --confirm-erasure
```

The operation clears the login name, verifier, account-name sign-in counter and grant, and revokes the account's sessions and draft previews. Review history retains the author ID and displays **Erased account**. The same command can be repeated by ID even if someone has since registered the old username. Erasing the site's last administrator requires creating another administrator first. A pending withdrawal owned by the subject must be completed or replaced by another publisher before erasure.

Unsaved browser edits live on the editor's device. A new account that takes the same login gets a different user ID and sees only its own recovery copies, even in the same browser profile. Signing out of the old desk clears that account's local recovery copies.

An earlier backup can contain the old login. Keep serving processes and workers stopped while restoring it. After migrating to a version that supports account erasure, replay later erasure receipts by site and user ID before reopening the site. Editorial text, visitor comments, form submissions and mail may carry personal information independently and require their own review. [Recovery procedure](#back-up-and-restore-an-installation)

### Manage a network directory

Use one installed site as the network directory. On that installation, look up the local account that will manage the directory and bind its user ID.

```sh
pressprout user lookup --site-id "$SITE_ID" --username network-manager
pressprout network enable --user-id "$USER_ID"
```

Sign in with that account and open **Network**. For each independently installed site, use its site and publication host IDs from `pressprout site show`. Enter a display name and the public and desk origins. Use the same URL in both fields for a shared hostname, or give the desk its own hostname. Browsers share host cookies across ports. HTTPS is supported for hosted sites and HTTP on loopback for local development. Open either destination from its directory entry. Each desk authenticates its own accounts.

Editing an entry changes its directory links. Configure DNS and serving origins on the corresponding installation. If another session edits the same entry, reload its current values before saving again. Running `pressprout network enable` with another account transfers the grant. Running `pressprout network disable` revokes access and retains registered entries.

To create a site, choose **Reserve a new site** in **Network**. Supply a short key, name and origins. The directory assigns the site and host IDs and holds both addresses. A pending site appears in the list while its database is prepared.

On the host, use the primary installation's usual database settings. Supply an empty destination database and the new site's initial administrator credentials through local files.

```sh
pressprout network provision --key journal --target-engine postgres \
  --target-dsn-file /run/secrets/journal-dsn \
  --username journal-owner --password-file /run/secrets/journal-initial-password
```

Refresh the directory to see the ready site. The command supports `postgres`, `mysql` and `mariadb`. An interrupted run resumes against the same logical database endpoint and preserves a previously created administrator. Use the destination's own database settings when starting its server and worker. Route the registered public and desk origins to that server.

### Route domains and upgrade network sites

For installations served on the same proxy host, `pressprout network routes --backends-file /etc/pressprout/backends.json` writes a Caddyfile to standard output. For every ready site, supply its actual site ID and the loopback listener for its Pressprout server. Add a preview origin when previews use an additional hostname. A site that shares an origin gets one Caddy block for that address.

```json
{"sites":[{"site_id":"019ac000-0000-7000-8000-000000000001","upstream":"127.0.0.1:8082","preview_origin":"https://preview.journal.example"}]}
```

Set the serving process's public, desk and preview origins to the corresponding hostnames. Point DNS to the proxy. Review the generated file and run `caddy validate --config ./Caddyfile --adapter caddyfile` before applying it through your normal deployment process. The proxy preserves the original Host. Pending installations receive routes after their databases are ready. [Caddy site addresses](https://caddyserver.com/docs/caddyfile/concepts) · [HTTP reverse proxy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)

To upgrade the network, back up each installation, upgrade the primary first and run `pressprout check`. Give the local host operator a targets file with one entry per ready secondary. Each absolute `dsn_file` identifies the database for that site.

```json
{"sites":[{"site_id":"019ac000-0000-7000-8000-000000000001","engine":"mariadb","dsn_file":"/run/secrets/journal-dsn"}]}
```

Run `pressprout network upgrade --targets-file /etc/pressprout/upgrade-targets.json`. The command checks each destination's installed site and host IDs before upgrading. Its JSON report identifies each site as `already_current`, `upgraded` or `failed`. An incomplete run exits with a failure status. Correct the reported problem and repeat the command with the same targets to resume.

### Share a login across sites

A network can use one OpenID Connect identity provider for its editorial desks. Register each desk's exact callback address at the provider, for example `https://desk.journal.example/api/v1/federation/callback`. Assign each person an ordinary local account and role on each site they may use. The same person can publish on one site and translate on another.

Start each server with `--oidc-config-file /etc/pressprout/journal-oidc.json`. Supply that client's settings and a separate secret file. A relative secret-file path resolves against the JSON file's directory.

```json
{"issuer":"https://accounts.example.org","client_id":"journal-desk","client_secret_file":"/run/secrets/journal-oidc-client"}
```

On each site, obtain the provider's exact subject identifier for that client. Write it to a private file with no final newline. Some providers issue a different subject per client or sector. Link the subject to the intended user's immutable local ID.

```sh
pressprout user lookup --site-id "$SITE_ID" --username journal-editor
pressprout federation link --site-id "$SITE_ID" --user-id "$USER_ID" \
  --issuer https://accounts.example.org --subject-file /run/secrets/journal-editor-subject
```

An account holder can also link their own identity: open **Profile**, then **Linked sign-in** › **Link an account**, enter the current password and finish signing in at the provider within five minutes. The link applies only to that account, only while its password and the session that started it are unchanged, and never to an identity another account already holds. Linking signs the account out everywhere, so sign in again afterwards.

Choose **Sign in with your organization** at the desk. Pressprout verifies the identity token, then applies that site's existing grants. A provider outage leaves local password login available. To withdraw shared access, run `pressprout federation unlink` with the same options. It revokes existing sessions for that user on this site. [OpenID Connect subject identifiers](https://openid.net/specs/openid-connect-core-1_0.html#SubjectIDTypes)

When someone opens a linked desk, it can check for an existing provider session using a top-level OpenID Connect request with `prompt=none`. A visitor with a central session goes directly to their linked local account. A visitor without that session sees the ordinary local form and the organization sign-in button. Each project registers its own client ID, client secret and exact callback. Access follows the account's role on that project. Local sign-out ends the desk session; the central account has its own sign-out.

For an installation using the central RCooLeR Go SSO service, the issuer remains `https://sso.rcooler.dev/realms/rcooler`. Register each desk in the service's `SSO_CLIENTS_FILE` with a unique `id`, exact `redirect_uris` and a `secret_env` naming its client-secret environment variable. Use the signed token's exact subject when linking an account; new Go subjects begin with `go:`. An email address alone does not establish a link. A team using Kit in another Go project can use the same relying-party package. [Kit SSO integration](https://github.com/RCooLeR/kit/tree/main/webauth/oidcsso)

### Offer social sign-in on the publishing desk

Configure each social provider once in the central RCooLeR Go SSO service using its `SSO_<PROVIDER>_CLIENT_ID` and `SSO_<PROVIDER>_CLIENT_SECRET` settings. Each participating desk keeps its own registered OIDC client and can offer a different set of sign-in buttons. Add `social_providers` to that desk's `--oidc-config-file` in the order editors should see them. See `docs/social-login.md` in the central service checkout for provider registration and callback details.

```json
{
  "issuer": "https://sso.rcooler.dev/realms/rcooler",
  "client_id": "journal-desk",
  "client_secret_file": "/run/secrets/journal-oidc-client",
  "social_providers": ["google", "apple", "facebook", "github"]
}
```

Include only provider names enabled and tested in the central service. Omit `social_providers` to keep the standard organization and password buttons. The selected button sends `identity_provider=<provider>` to the Go authorization endpoint. The provider's OAuth application returns to `https://sso.rcooler.dev/realms/rcooler/broker/<provider>/endpoint`; the central service then returns to the desk's registered `/api/v1/federation/callback`. Keep the social application's credentials at the broker.

Link the editor's **central issuer and exact subject** to their Pressprout user with `pressprout federation link` as described above. To add a social sign-in method to an existing central account, sign into that account, complete any enrolled central MFA and use **Link** at `https://sso.rcooler.dev/realms/rcooler/account` within five minutes. Complete consent in the same browser session; a provider already linked to another central account is refused. This preserves the central subject and the existing Pressprout role. A matching social email address grants no desk access. A desk that requires central MFA sets `required_acr` to `2` and verifies that exact signed claim issued by the Go service.

When replacing Keycloak with the Go service, the issuer URL stays the same but the `go:` subjects are distinct. Existing Keycloak account IDs and social links are not migrated automatically. Verify the editor's new central identity, run `pressprout federation unlink` using their old issuer and subject, then `pressprout federation link` with the new exact issuer and `go:` subject. Pressprout refuses replacing a different existing binding directly; unlinking revokes that user's existing site sessions. Keep the same local Pressprout user to retain its roles.

### Enable an authenticator for a local account

Provision a dedicated AES-256 key for the installation. All serving replicas need the same key. Keep a recovery copy apart from database backups. For example, generate the key on the host with `(umask 077; openssl rand -base64 32 > /private/pressprout-authenticator.key)` in a new file. Pass its path to `pressprout serve --authenticator-key-file /private/pressprout-authenticator.key` or set `PRESSPROUT_AUTHENTICATOR_KEY_FILE`.

Sign into the desk, open the account menu and choose the authenticator option. Enter the displayed setup key in your authenticator app and confirm with your current local password and the six-digit code. The setup expires after ten minutes. Successful enrollment revokes existing site sessions. Use the next code at sign-in. Password reset preserves enrollment, and all replicas share the counter that prevents reuse of an accepted code.

Enrollment shows ten recovery codes once. Copy or download them and keep them apart from the device. If the device is unavailable, choose **Use a recovery code** at sign-in and enter one in place of the six-digit code. Each code works once, in capitals or not and with or without its hyphen. **Profile** › **Two-step sign-in** shows how many codes are left and warns when two or fewer remain. **Make new recovery codes** replaces the whole set after your password and a fresh authenticator code, and the old codes stop working. Pressprout stores only keyed digests made with the authenticator key, so a copy of the database cannot be used to test codes. Turning the authenticator off, or an operator resetting it, removes its codes.

**Profile** › **Sessions** lists where the account is signed in. **Sign out** next to another session ends only that one, and **Sign out everywhere else** ends all but this browser. This browser's session ends when you sign out. The session API is `DELETE /api/v1/session/sessions/{id}`, with the `id` from `GET /api/v1/session/sessions`.

For a lost device, a site-wide administrator who has an authenticator of their own opens the member's account under **Users**, then **Two-step sign-in** › **Reset authenticator**, and confirms with their own password and a fresh code. The member's sessions end, and a notice goes to the member's recovery address if one is set. A trusted operator can also verify the member's identity and run `pressprout user authenticator-reset --site-id SITE_UUID --username LOGIN`. This clears that member's factor and revokes their sessions so they can enroll again. An enrolled local account continues to require its factor if a server starts without its encryption key.

To accept central MFA for a locally enrolled account, set `required_acr` in that desk's OIDC config to the exact authentication context its issuer enforces for MFA. Kit requests that context and verifies the signed claim. With no trusted context configured, the member uses their local password and authenticator. Projects that use the central identity provider's own optional OTP policy can leave local enrollment off.

### Protect the site from the Security section

Site operators find these screens under **Security** in the desk, in every build:

- **Status**: the Aegrail Gate mode and policy revision (when the server runs Gate), the newest firewall events, and counts of blocked networks, current lockouts and accounts with an authenticator. Each count opens its screen.
- **IP lists**: the site's own allow and block lists. A blocked address or CIDR network gets 403 on the public origin and on the admin origin's sign-in, password recovery and linked sign-in start; signed-in sessions keep the desk, so an operator can remove a mistaken entry. An allowed network is exempt from every block entry and from the per-address sign-in limit; account limits still apply. Blocking a network that includes your own address asks for confirmation. Networks broader than IPv4 /8 or IPv6 /16 are refused, and each list holds up to 256 entries. The serving process applies a change at once; other processes of the site reload the lists within 15 seconds. Refusal counts belong to each server process and restart with it.
- **Rate limits**: the built-in attempt limits, listed read-only, with no per-site setting. Password sign-in allows 10 failed attempts per account name and 40 per client address; a sign-in that succeeds, including its authenticator or recovery code, does not count, as with Aegrail Gate's brute-force guard, which counts failed sign-ins per address. Password recovery allows 5 reset requests per account, 30 per address and 40 new-password submissions per address. Every limit counts in a 15-minute window that is also the longest lockout. Linked sign-in and password-protected articles and downloads have their own limits in the same list. With Aegrail Gate, the screen also edits Gate's request rates.
- **Login security**: the accounts locked out now (with **Clear** to let one try again at once), counts of other exhausted limits, and authenticator adoption per role with the operators who have none. Client addresses are stored only as digests and are never listed.
- **Traffic**: Gate's live traffic and sanitized rule events, and **Refused requests**: the requests the site's block list, its per-address sign-in and recovery limits and its account lockouts refused, with the full client address, the attempts and the first and last refusal. Each server process collects a run from one address into one row for ten minutes; the worker forgets events after 14 days. Filter by kind or address, and **Block for 24 hours** adds a temporary block. Visit statistics are not part of Security.

A block entry can be temporary: choose 1 hour, 24 hours or 7 days when you add it. It stops applying when it expires and the worker removes it. If a block shuts you out of the desk, remove it on the server:

```sh
pressprout security ip-rules list --site-id "$SITE_ID"
pressprout security ip-rules remove --site-id "$SITE_ID" --network 203.0.113.0/24
```

Running servers apply the removal within 15 seconds.

With Aegrail Gate configured (`--aegrail-gate-state`), the same screens also edit Gate's allow and block lists, request rates and brute-force settings through its versioned policy. Traffic lists Gate's live requests (address, method, route label, status and Gate's decision, refreshed every five seconds while the screen is open; **Pause** stops it) and can block an address in Gate's list; Login security lists the addresses Gate has locked out for a while and can release one. Gate keeps both only in the memory of the serving process. **Security → Aegrail Gate** opens Gate's own panel for the rule catalog, exceptions and policy history. [Aegrail Gate](docs/aegrail-gate.md)

### Inspect crawler readiness

Site-wide operators can open **SEO → Crawler readiness** to inspect this server's public API and agent-index configuration alongside saved SEO settings. Search indexing, AI reading and model training are shown separately; the screen performs no external checks and makes no crawler-compliance claim. [Crawler readiness](docs/crawler-readiness.md)

### Install a theme and switch it live

Run `pressprout theme capabilities` to discover supported template contracts. Before installing a prepared package, `theme inspect --source DIRECTORY` verifies its requirements and exact parent closure without writing files or changing the site. [Theme compatibility and preflight](docs/theme-compatibility.md). To install only the reviewed bytes, pass the inspection release digest with `theme install --expected-digest SHA256`. [Reviewed-byte installation](docs/theme-installation-integrity.md)

The standalone executable includes **Starter 1.3.0**. It renders authored heading levels, inline marks, nested lists, approved images, breadcrumbs, the primary menu and the publication date, and declares design tokens (colors for light and dark schemes, reading width, fonts, title alignment, text sizes and spacing) that **Appearance → Customize** changes. Its [design scale](docs/themes-and-modules.md#design-scale) gives blocks a **Design** tab in the editor (see [Manage content types and field groups in the desk](#manage-content-types-and-field-groups-in-the-desk)). A site on Starter 1.2.0 keeps it until 1.3.0 is activated; pages without design settings look the same in both. Use the same persistent theme directory for the installer, backup command and every server serving this site. Set `PRESSPROUT_THEMES_DIR` to that directory and `SITE_ID` to the UUID returned by `site init`. Installation makes a release available for preview. Activation changes what readers see.

```sh
pressprout theme install --starter
pressprout theme status --site-id "$SITE_ID"
pressprout theme activate --site-id "$SITE_ID" --id pressprout.starter --version 1.3.0 --expected-generation 0
```

Generation zero applies to a new site. On an existing site, use the generation from `theme status`. To switch back, run `pressprout theme rollback --site-id "$SITE_ID" --expected-generation N` with the generation returned by activation. `theme list` returns the installed ID, version and digest in ID and version order. If the result includes `next`, pass it to `--after` to read the next page.

The [original parent](themes/starter) and [Starter Child 1.1.0](themes/starter-child) are a separate inheritance example. To run it from a checkout, install each with `theme install --source DIRECTORY`, parent first. The child pins parent version 1.0.0 and supplies its own generic article and resource templates. Both parent releases can coexist in the same installation.

On a saved draft, choose **Preview an installed theme**, select a release and create a preview link. The private link pins the article revision and theme release. An editor with preview access can compare the result with the public article before a site-wide change.

To inspect one Flexible Content row, save your changes, expand **Preview this row** beside the row, and choose **Create row preview link**. Open the link to see the selected row in the active managed theme, or select an installed release before creating the link. Each link stays on its saved revision and can be revoked independently. The field, selected layout and their ancestors must allow theme access. [Flexible Content theme partials](docs/themes-and-modules.md#flexible-content-row-partials)

To place a row between paragraphs in an article, add the row under **Custom fields**, choose it under **Flexible row to insert** in the body editor and select **Add flexible row block**. Move the block into position, then save the draft. The reference follows the row's identity when you reorder the fields. Removing the row leaves a placeholder in the editor. Preview and public rendering omit an unavailable row. Publishing selects the saved body and field values together. Custom themes can render the same row with their layout partial through `renderBlocks`.

To switch the live site in the desk, open **Appearance → Themes**. Each installed theme is a card with its screenshot, name, author and number of releases; the active theme comes first. **Theme details** shows the description, the releases with their digests, the parent of a child theme, which package supplies each template and partial, the menu locations with their labels, the layouts and the languages. **Live preview with an article** creates a private preview link for a saved article in that release. Choose **Activate** on a card or a release, review its digest and confirm **Activate this release**. If another operator changes the selection meanwhile, the desk loads the new state for review. **Review rollback** restores the preceding selection. After the first activation, that selection is **Default theme**. **Activation history** lists every generation newest first, with the account and time of desk changes, and can activate an earlier release again. Name, description, screenshot and location labels come from the theme's manifest ([manifest fields](docs/themes-and-modules.md#description-screenshot-and-menu-location-labels)).

Administrators can delegate this workflow with a custom role that holds the `themes` capability, assigned at site scope: it customizes, designs, previews and activates installed themes. Previewing a theme with real articles also needs a capability that reads drafts. Installation uses the trusted local `theme install` command. Each serving instance checks the SQL selection before rendering and keeps the compiled release in memory. For development, `--theme-dir` selects a local theme and disables managed switching in the desk. Add `--watch-theme` to reload it on requests while retaining the last valid renderer if an edit fails. [Local theme development](docs/local-theme-development.md) For a prepared package with declared assets, use `--theme-source DIRECTORY --watch-theme`. [Prepared package preview](docs/prepared-theme-preview.md) [Theme authoring workflow](docs/themes-and-modules.md#assets-styles-and-editor-workflow)

To try archive templates, install [the archive example](themes/archive-demo) followed by [its child](themes/archive-demo-child) and activate `pressprout.archive-demo-child` at version `1.1.0`, using the site's current generation. The child overrides category archives. The parent's template for the `field-notes` category still takes precedence over that broader child template. The parent also supplies a resource-type archive.

### Design a theme in the desk

Open **Appearance → Site design** with site-wide theme design or management access. Set the accent, page and text colors, content width, typeface and site header. The live preview beside the settings updates as you edit, shows the article or archive sample at desktop, tablet or phone width and reports the contrast of text and accent against the page color. Choose **Save a version for preview** to create a release owned by this site. The public site keeps serving its current theme while you try the saved release on a real article with **Live preview with an article**.

Choose **Review activation of saved design** when you are ready. Saved versions appear under **Themes** as **Site design**; **Edit design** reopens one, and **Review rollback** restores the previously active theme. Leaving with unsaved changes asks first. The release reference on an existing preview continues to identify the design it was created with.

Under **Shared site parts**, enter English and Ukrainian versions of the header message and footer note. Select a managed menu and place it in the header or footer. The sample illustrates the placement. Preview a saved release on an article to see its actual links in the article's language. Articles and archives share these parts.

In the article and archive templates, move a block up or down to change where it appears. For example, move the featured image before the title on articles, or place search above the list of archive results. Change the order of site identity and navigation in the shared header to apply it on both screens. The editor keeps the authored article, menu links, search results and SEO metadata attached to their original content.

### Customize the active theme

Open **Appearance → Customize** with theme design or management access. The screen lists the design tokens the active theme declares, grouped as colours, sizes, fonts and options, beside a live sample that uses the values the theme most likely applies to its page, text, links, fonts and width. Each changed field shows the theme's own value and **Reset**; **Use the theme's values** resets them all. Choose **Save customization** to install a release with only the changed values on top of the theme: the public site keeps its theme while you preview the saved customization with a real article. A theme manager then chooses **Review activation of the customization**; a designer without that grant sees who activates it. Saved customizations appear under **Themes** as **Customized theme** with **Edit customization**, and the active one reopens with its values. A theme without tokens, the default theme and the site's own visual design explain what to use instead. [Design tokens](docs/themes-and-modules.md#design-tokens)

### Create your own theme

Generate an editable package in a new directory under an existing parent. The command works offline with the standalone executable.

```sh
pressprout theme scaffold --id studio.journal --output ./journal-theme
```

Edit `journal-theme/templates/single.html` for article markup and `journal-theme/assets/reading.css` for presentation. Keep `{{renderBlocks .Content.Blocks}}` where the article body belongs. The generated manifest gives your theme its own ID and version `1.0.0`. Install the edited directory and verify the packaged release.

```sh
pressprout theme install --source ./journal-theme
pressprout theme validate --id studio.journal --version 1.0.0
```

In the article desk choose **Preview an installed theme** and select your release. Open **Themes** to activate it. For subsequent edits, change the version in `theme.json` before installing again. An older release stays available for pinned previews and rollback. [Authoring and inheritance](docs/themes-and-modules.md#assets-styles-and-editor-workflow)

### Inspect request diagnostics

Open **Diagnostics** in the admin desk to see the latest 50 sampled requests on that instance. Expand a request to fetch its details. An article trace shows the published revision, cache decision and template used. An HTML archive trace shows the listing query and template. An installed theme's template path identifies the exact release that supplied the file, including an inherited parent release. With `--theme-dir`, an article reports `live_theme` and the template's relative path.

A sampled Desk module action shows the registered module and hook, duration in microseconds, and whether it completed, timed out, was canceled or failed. The trace records the final request outcome separately so an operator can distinguish a hook result from a subsequent failure to record its receipt. Only a hook that actually ran contributes a sample. Arguments, returned content and raw error messages are excluded.

For a rendered article, archive or themed 404, the trace lists the candidate filenames in order through the winner, the installed releases from child to parent, and the shared templates reachable from that entry. For example, if a parent supplies `single-resource.html`, a child can override it by supplying that same filename. The trace also shows the page locale and available message catalogs in fallback order. Each translated message can come from a different catalog. A cache hit shows the entry that produced the reused HTML.

The default samples one in sixteen eligible requests and retains up to 200 traces for fifteen minutes. Configure the server with `--trace-every` (zero disables capture), `--trace-capacity` (1 to 4,096 records) and `--trace-retention` (a positive duration such as `30m`). The corresponding environment variables are `PRESSPROUT_TRACE_EVERY`, `PRESSPROUT_TRACE_CAPACITY` and `PRESSPROUT_TRACE_RETENTION`.

Each trace's JSON link requires a current operator grant on the same site and serving instance. Behind a load balancer, direct the desk session to one instance to inspect its traces. A link expires when the record ages out, newer requests displace it or the process restarts.

Expand a trace to see the first 16 instrumented SQL calls in order. When the same storage operation executes the same parameterized SQL more than once, the desk shows its fingerprint, execution count and cumulative duration. Calls with different argument values can share a fingerprint. The trace counts every instrumented call and reports how many fell outside the retained groups.

**Module block renders** lists the compiled module, block and version, with the call count, failures, total time and longest call. The desk puts the longest call first. Each trace groups up to 16 distinct renderers and counts calls outside that limit. Timing starts when the hook is invoked and ends when the request receives its result or cancellation. A failed invocation counts even if the page can still render its other blocks. An unknown block, an unavailable target or a disabled module can be omitted before invocation. An article served from the HTML cache has no renderer calls for that request.

For an editorial assistant request, the operator can see how long Ollama took to inspect the model and return an inference response, the HTTP status when available, and whether the proposed edit passed validation. This covers writing a draft, revising text, inserting blocks and recommending a library image. The trace records operation names and outcomes. Prompts, draft text, model names and provider response bodies stay private. Public search queries are excluded from this collection.

The Pressprout `restore` command rotates the shared cache epoch automatically. For a database snapshot recovered using external tools, give each server the same fresh `--cache-epoch`.

#### Follow a publication into the worker

After publishing, withdrawing, or moving a published article to Trash, an operator can select **View publication event** in the desk. The event identifies the article, the affected revision and the publication generation. A completed schedule also links to its event. A draft moved to Trash has no withdrawal event.

The mutation receipt contains `publication_event_id` in both the editor API and the `content` CLI. Paste that UUID into **Diagnostics → Publication events**, or bookmark the event in the desk. Its consumer deliveries are read from the site's database, including when request sampling is off, the serving process has restarted or the request reaches another instance. A sampled editorial response also carries `Pressprout-Trace-ID` for its short-lived, instance-local timing record.

Use **Refresh event** to see which consumers have claimed the event. An empty list means that no delivery row exists yet. A delivery shows its state, attempt count and recorded time. For `ready`, the time is its next eligible attempt. For `leased`, it is the lease expiry. For `completed` and `failed`, it is when the worker recorded that outcome. A completed publication-journal delivery confirms that consumer recorded the transition. Other consumers have their own outcomes.

For the same view from the CLI, run `pressprout outbox event --site-id "$PRESSPROUT_SITE_ID" --event-id "$EVENT_ID"`. A page contains up to 32 consumers. Pass its `next_after` value to `--after` for the next page. An authenticated site operator can also read `GET /api/v1/diagnostics/events/{id}`.

### Find and fix missing article links

The 404 monitor is a desk setting: an account with the `analytics` capability turns it on or off in **Analytics › Analytics settings**. It is on by default, and every serving instance applies a change within 15 seconds. A site operator can open **404 report** in the publishing desk to see the 100 most frequently requested missing article paths on this host, their hit counts and their last observed times. Choose **Create redirect**, select a public destination article, review the prefilled source path and save. Old observations remain visible until they age out, so their last-seen time helps distinguish historical misses from new ones.

The report combines observations from all enabled instances over today and the preceding 29 days, counted as calendar days in the site time zone from the General settings. Anonymous GET and HEAD misses are grouped by normalized path. Query strings, cookies, authorization headers, IP addresses, referrers and user agents are excluded from storage. Requests carrying credentials and requests to built-in services are skipped. Use the site's `worker` command to remove expired rows, including after the monitor has been turned off. The desk continues to show unexpired history while the monitor is off.

Use the CSV download to export every retained path for this host, including those below the first 100. The columns are `path`, `hits` and `last_seen`. Times use RFC 3339 in UTC. The authenticated download is also available at `/api/v1/reports/not-found.csv` on the admin origin.

Counts are best effort. An instance flushes pending hits every 15 seconds and during graceful shutdown. It holds up to 4,096 distinct pending keys. The database admits up to 2,048 distinct paths per host and site day and continues counting those paths at capacity. A crash, failed batch or full buffer can leave some visits uncounted.

### Read site statistics

The desk's **Analytics** section shows first-party statistics: views of published articles per day and language (pages from the public HTML cache and `304` revalidations included), views of listing pages (the home page, the archive, the posts page, content type listings and category and tag pages), the host names of referring sites with their category (search engine, social network or other), site search terms and the 404 report's last 30 days, with a date range and CSV downloads. Entrances are the views that arrived directly or from another site; referrer counts cover article and listing views. Site operators, editors and publishers with a site-wide grant can read it; operators turn collection on or off with the `analytics` [built-in module](#turn-built-in-modules-on-and-off) (on for a new site) and the 404 monitor in **Analytics › Analytics settings**. A serving instance applies a change within 15 seconds. The public server counts on its own, without a script or cookie. It never stores IP addresses, user agents, cookies, full URLs or visitor identifiers, so the reports show views, not unique visitors. Requests with `DNT: 1` or `Sec-GPC: 1`, prefetches and bots are not counted. A search term appears only after 3 searches in the selected range, and terms with an `@` or six or more digits are never kept. Daily totals, article views, listing views and referrers are kept for 730 days and search terms for 90; the site's `worker` removes older rows. Each host keeps at most 500 listings per day, busiest first; the rest count only in the listing total. Days are calendar days in the site time zone from the General settings, not UTC. A day already recorded keeps its date if the time zone changes later.

The same reports are available at `/api/v1/analytics/overview`, `articles`, `articles/{id}`, `listings`, `referrers`, `searches`, `not-found`, `settings` and `export.csv?report=days|articles|listings|referrers|searches` on the admin origin; `/api/v1/analytics/summary` returns the last seven days for a dashboard widget.

Operators can optionally enable [consent-gated GA4 measurement](docs/measurement.md) for eligible public articles; it needs the `consent` built-in module, and native statistics remain independent.

### Verify public addresses after a change

`verify-urls` checks an operator-supplied baseline through the installation's public HTTP handlers. A receipt identifies each check by its operator-defined ID and reports the observed status, redirect and final language. The command exits unsuccessfully if any expectations differ. Use the same host, theme and file configuration as the serving process. An authorized private download check uses a normal audited HEAD request.

```json
[
  {"id":"legacy-guide","path":"/old-guide","status":301,"redirect_to":"/uk/guide","final_status":200,"locale":"uk"},
  {"id":"retired-guide","path":"/en/retired-guide","status":404}
]
```

```sh
pressprout verify-urls --site-id "$SITE_ID" --host-id "$HOST_ID" --public-origin https://library.example --baseline routes.json
```

Add separate checks for anonymous and authorized access to the same `/download/{grant-id}` path. Set `"with_download_grant":true` on the authorized check and pass the existing private token via `--download-token-file`. The baseline supports up to 4,096 paths within 1 MiB. It exercises application routing and installed themes locally. DNS, TLS and reverse proxy behavior require a deployment check.

To assign address mismatches, include the editorial `content_id` on each check and pass `--record-quality-as "$EDITOR_ID" --baseline-id cutover`. The account must be able to edit each target. Rerunning a subset closes only the named checks that now match. The queue retains the baseline and check names for lookup in the receipt.

### Image sitemaps

When article image delivery is configured, open `/robots.txt` on the public host and follow `/sitemap-images.xml`. Each entry pairs the article's canonical URL with approved cover, inline or gallery image URLs from its published revision. The same image used several times at the same rendition URL appears once per article.

### Publish a Google News sitemap

On a site that uses the built-in Post type for news, start `pressprout serve` with `--news-publication-name "Example Daily"`. Use the name shown for the publication in Google News, omitting parenthetical text. The public site's `/robots.txt` then advertises `/sitemap-news.xml`. Each news entry uses the published headline, article language, canonical URL and original publication time. Public, indexable Posts remain eligible for 48 hours. Editing a headline or bringing an old post back online preserves its original date. Pages, private posts and posts of unknown age are omitted. [Google News sitemap reference](https://developers.google.com/search/docs/crawling-indexing/sitemaps/news-sitemap)

### See which Google searches lead to an article

An operator with read access to the site's root URL-prefix property in Google Search Console can request a report for a public article. Save a current OAuth access token with the `https://www.googleapis.com/auth/webmasters.readonly` scope in a private file. Use the same public origin as the serving site and dates in Pacific time. [Search Analytics API](https://developers.google.com/webmaster-tools/v1/searchanalytics/query)

```sh
pressprout seo search-console --public-origin https://news.example \
  --path /uk/vydannia --start-date 2026-03-01 --end-date 2026-03-31 \
  --limit 25 --token-file /run/secrets/search-console-token
```

The JSON report identifies the article and its current canonical URL, followed by Google's top query rows with clicks, impressions, click-through rate and average position. A former article path resolves to the current URL. The command requests finalized web-search data when invoked. Search Console can return fewer rows than the specified limit. [Search Analytics API](https://developers.google.com/webmaster-tools/v1/searchanalytics/query)

Each report uses one bounded 20-second request with redirects disabled. Responses
are limited to 16 MiB and 1,000 rows; malformed or ambiguous data produces an error
instead of a partial report. This command supports root URL-prefix properties
and a deployment-supplied access token. It does not connect a Google account,
refresh tokens, submit URLs for indexing or install browser tracking.

To exclude a translation's images from discovery, set `noimageindex` in its crawler settings and publish that revision. The article can still appear in the ordinary sitemap. To withdraw access to a particular rendition, change its media approval. [Publication and crawler controls](docs/publishing.md#routes-seo-and-cache-correctness)

### Import a WordPress export

The WXR inventory reports source passwords as `unsupported.source_password_protection`. Such records stay as drafts, including with `--publish`. Review the imported Article, publish it with **Private** visibility and set a new publication password if readers need access. [WordPress WXR exporter](https://developer.wordpress.org/reference/functions/export_wp/) · [Reader password workflow](#share-a-private-published-article-with-a-password)

Inventory the WXR and optional ACF JSON first. The example mapping pairs source types and ACF fields with stable Pressprout IDs. Review it for the destination site before applying.

```sh
go run ./cmd/pressprout import wordpress inventory --wxr testdata/wordpress/export.xml --acf testdata/wordpress/acf.json
go run ./cmd/pressprout import wordpress apply --wxr testdata/wordpress/export.xml --acf testdata/wordpress/acf.json --mapping testdata/wordpress/mapping.json --site-id 019ac000-0000-7000-8000-000000000001 --actor-id 019ac000-0000-7000-8000-000000000003
```

Register the destination types first, including the [example book definition](testdata/resource-type.json) for this mapping. The default apply creates drafts. To publish eligible records, pass `--publish` and `--host-id` after reviewing the reconciliation report. Re-running the same import resumes by source identity. Locally edited drafts are reported as conflicts. The report counts every outcome and prioritizes the earliest conflicts and rejections when retaining up to 1,000 item details.

To publish source-public records the mapping gives no `publish_path`, add `--path-templates` to `--publish`: each such record is published at the path its destination type's permalink template suggests from its WordPress slug and publication date ([Choose permalinks and type archives](#choose-permalinks-and-type-archives)). Paths in the mapping always win, and the report counts `suggested_paths`.

A site operator can run the same import in the desk under **Tools › Import**. **Check export** uploads the WXR and an optional ACF Local JSON file and shows the inventory without writing anything. Add the mapping file and, to bring images, featured images and other attachments, a ZIP of the WordPress `wp-content/uploads` folder (up to 4 GB; a leading `wp-content/uploads/` or `uploads/` folder is removed). Choose **Publish eligible articles on this site** and, if wanted, **Publish articles without an approved path at their type's permalink**, then select **Import articles**. The upload becomes a background job: the server's import worker unpacks the ZIP into the job's folder, checking every name, refusing links, duplicates and sizes over the limits, and imports as the command does, as the signed-in operator and publishing to the serving host. The job keeps running when the desk closes; the screen shows its progress whenever you come back, then the outcome counts, the items that need review and a downloadable report. **Recent imports** lists the last 20 jobs with **Stop**, **Resume** (it continues from the importer's checkpoints) and **Discard** (it removes a stopped or failed job's files). A server that stops during a job resumes it on its next start. Jobs run one at a time per site. Attachments need `serve --private-files-dir`; uploads wait in `serve --import-dir` (or `PRESSPROUT_IMPORT_DIR`, a private folder that should survive restarts; by default a folder in the system temp directory) until their job completes or is discarded. The endpoints are `POST /api/v1/import/wordpress/inventory`, `POST /api/v1/import/jobs` (multipart `wxr`, `mapping`, optional `acf` and `uploads`, and the fields `publish` and `path_templates`), `GET /api/v1/import/jobs`, `GET /api/v1/import/jobs/{id}` and `POST /api/v1/import/jobs/{id}/stop|resume|discard`. The streaming `POST /api/v1/import/wordpress/apply` still imports within one request of at most 30 minutes, without attachments.

To preserve editorial ownership, add an `authors` object to the mapping file. Use the exact WXR `dc:creator` login as the key and the UUID of an existing user on this destination site as its value. For example, `"authors": {"maria": "019ac000-0000-7000-8000-000000000042"}` assigns Maria's imported articles to that user. A missing, ambiguous or unmapped creator produces an item conflict when the object is present, including when it is empty. Omit the object to create new items under the import operator and retain existing ownership on replay. The revision history shows the mapped author and records the operator as the editor. Account provisioning and role grants are separate operations.

For source posts with status `publish`, archives, RSS and article structured data use the original UTC `wp:post_date_gmt`. A missing or all-zero date preserves any previously imported date. Without one, publication uses the local publication time. A malformed or contradictory date holds the draft for review even with `--publish`. Inspect the reconciliation report's `attribution.historical_publication_held_ids` for up to 100 affected source IDs. A draft-only correction leaves the public article and sitemap unchanged until the corrected revision is published. Atom and sitemap expose the time of that local publication as the update time. [WordPress WXR exporter](https://developer.wordpress.org/reference/functions/export_wp/)

The inventory accepts the HTTP and HTTPS WordPress WXR 1.2 namespaces. If a positive source post ID occurs more than once, the command finishes counting the export, writes the receipt and exits with an error. Inspect `unsupported.duplicate_post_ids` for the total number of extra occurrences. The first 100 examples in `duplicate_post_id_examples` identify the source post ID and both one-based item positions. Reconcile those records before applying the export. Import preflight rejects ambiguous identities before writing articles.

The inventory's `discussion` section counts exported comments by approval state and type, replies and discussion settings. Unknown or malformed values have dedicated buckets. The article import counts these records in `unsupported.comments` because discussions have their own import and replay receipts. WordPress core normally excludes comments marked as spam when writing a WXR. [WordPress exporter](https://developer.wordpress.org/reference/functions/export_wp/)

#### Convert WordPress Classic articles with images

Open an imported draft that contains only the retained WordPress source. Expand **Convert WordPress Classic text** and select **Preview Classic conversion**. If the article contains supported images, the desk lists each occurrence in source order with its filename, original alt text and any plain caption.

If a token blocks conversion, the desk can name the tag, the attribute and the source line. For example, a link with two `href` attributes stays in manual review so the editor can identify its intended destination. Choose **Inspect WordPress source at line …** to select that line in the read-only original. On an already converted draft, open **Inspect original WordPress source** on its retained source block. These controls also work in Ukrainian.

1. Choose a destination media version for each occurrence. Two images with the same filename can use different versions. The source URL is never fetched by the editor.
2. Select **Preview mapped conversion**. Each mapped image becomes a separate block. Check its position in the surrounding paragraphs. The theme supplies its layout and the approved rendition supplies its dimensions.
3. Select **Use converted blocks**. You can edit the alt text, caption and formatted quotations before **Save draft**. An explicit empty source alt starts as **Decorative image**. Clear that choice to supply meaningful alt text. Missing source alt leaves the image available for description.
4. Reopen the draft to review it, then publish the selected revision. An operator must prepare the inline rendition in **Media** for the image to appear on the site. Saving the conversion retains the original WordPress source block and its ID.

The converter supports standalone images, images in their own paragraph, simple figures with a plain caption, and centered top-level WordPress images next to prose. Linked images, complex figure captions and mixed inline layouts can require manual review. The desk holds the whole article when it cannot represent a fragment. [Supported workflows and corpus results](docs/compatibility.md#classic-articles-with-images-and-quotations)

#### Convert selected ACF text into article blocks

A WordPress theme can build a page from custom fields even when the post body is empty. On a saved imported article, an unrestricted site operator can turn selected fields from the retained WordPress source into editable article blocks. Check which field the original theme displays for that article, including any conditions that choose between fields.

1. Open **Convert WordPress ACF text**. Enter the concrete WordPress meta key and its ACF field key for each value, in reading order. For a repeater, use the key for the individual row. Select up to 32 values per review.
2. In a WXR, the companion meta entry normally gives the field key. For example, `_intro` can contain `field_intro` while `intro` contains the prose. If the companion is absent, attach the original **ACF Local JSON file**. Pressprout checks the field definition and the stored repeater counts or Flexible Content layouts along its path. A conflicting companion or missing source text requires review. [ACF field references](https://www.advancedcustomfields.com/resources/update_field/) · [ACF Local JSON](https://www.advancedcustomfields.com/resources/local-json/)
3. Select **Preview ACF text** and check the blocks and any formatting note. **Add blocks to draft** adds them to the working copy. **Undo added blocks** reverses that step. **Save draft** records the new revision. Publish it separately when the public page and search should use it.

The preview preserves supported paragraphs, lists, links and inline emphasis, including partially emphasized headings. In this selected ACF text workflow, a heading entirely wrapped in a single bold mark becomes a plain heading at the same level. The preview reports how many headings it normalized. Supported Bootstrap font sizes and emphasis colors give way to theme styling. Media, shortcodes and unsupported markup hold the selection together for review. Existing article blocks and the original import are preserved.

The same workflow is available for previously imported articles through the CLI. Save the ordered selection as `fields.json`, for example:

```json
{"fields":[{"meta_key":"intro","field_key":"field_intro"}]}
```

Use the current version from `content status` for both commands. Add `--acf group.json` to both if the source lacks a companion. Preview prints a receipt with the block count or reason for a hold. Apply saves a draft only if the article is still at that version.

```sh
pressprout content acf-body --site-id "$SITE" --content-id "$ARTICLE" --actor-id "$OPERATOR" \
  --expected-version "$VERSION" --fields-file fields.json
pressprout content acf-body --site-id "$SITE" --content-id "$ARTICLE" --actor-id "$OPERATOR" \
  --expected-version "$VERSION" --fields-file fields.json --apply
```

### Export to WordPress

Write a WordPress eXtended RSS (WXR 1.2) file of the site's articles for WordPress or another Pressprout site:

```sh
pressprout export wordpress --site-id "$PRESSPROUT_SITE_ID" --public-origin https://example.org --status all --types post,page --output site.xml
```

`--status publish` exports published articles at their published revision, `--status draft` only drafts that were never published, and `all` (the default) both. `--types` limits the export to content type keys. Bodies are HTML in the built-in theme's block markup; featured and inline images of published revisions are exported as attachment items whose URLs are their approved public renditions, so WordPress can fetch them. Categories and tags travel with each item, and each article's locale and translation group are recorded as `_pressprout_locale` and `_pressprout_translation_group` post meta. Dates use the site's time zone, with UTC beside them. Reusable sections and the trash stay out. An operator can download the same file from **Tools › Export → WordPress (WXR)**, or from `GET /api/v1/export/wordpress?status=&types=`.

### Import and moderate WordPress discussions

Validate the export offline, import the articles, then run the discussion command with the same destination site and `source_key` as the article mapping. Applying it makes approved comments immediately readable on articles already published on the public host. Discussions of drafts become readable when the article is published.

```sh
pressprout import wordpress discussion --wxr site.xml
pressprout import wordpress discussion --wxr site.xml --apply --site-id "$SITE_ID" --source-key library
```

Validation checks the complete export before the first database write. Each reply must have a parent in the same exported article. The importer accepts parents later in the file. Duplicate IDs, missing parents, reply cycles, unknown statuses or comment types, and missing or invalid GMT timestamps stop validation and identify the source record to reconcile. It preserves the public display name, original text, UTC timestamp, status, comment type and reply relationship. The 64 MiB export limit applies to the whole file. The article payload and each direct WordPress comment have separate 512 KiB limits, so one post can carry a large thread. Receipts contain counts and source post IDs. The importer discards source email, IP, URL, account ID and comment metadata.

Each mapped article commits its comments and inherited open/closed setting together. Replaying the command leaves matching entries unchanged, retains comments omitted from a later export and preserves local moderation and policy decisions. The receipt reports preserved moderation decisions and entries awaiting article mapping. A nonzero exit with `unmapped_comments` or `target_conflict` identifies records to reconcile before retrying. [Visitor comments](#accept-visitor-comments)

Open **Discussion** in the article editor to filter comments, read replies and approve, hold, mark as spam or move them to Trash. Admins and editors have access. A custom role can grant the `discussion` capability, limited to the grant's language when it has one. Two moderators reviewing the same comment must refresh after the first decision commits.

The built-in public theme links to open discussions and to closed discussions with approved comments. Readers see the newest entries first and can continue to older entries. A hidden parent’s identity stays private when its reply is approved. The discussion page always checks current publication and moderation on its public host. Installed themes can customize it through `templates/discussion.html`. [Theme contract](docs/themes-and-modules.md#public-discussion)

List the menus in a WordPress export to find classic menu slugs and the IDs and titles of published block menus. Choose a source and a destination locale. Use the same site ID and mapping as the article import so each post link follows its destination article. Conversion runs offline and writes a native menu document to standard output.

```sh
pressprout import wordpress menus --wxr testdata/wordpress/navigation.xml
# Select a classic menu by term slug.
pressprout import wordpress menu --wxr testdata/wordpress/navigation.xml --mapping testdata/wordpress/navigation-mapping.json --site-id "$PRESSPROUT_SITE_ID" --menu main-menu --locale uk > classic-menu.json
# Or select a Gutenberg navigation by its wp_navigation post ID.
pressprout import wordpress menu --wxr testdata/wordpress/navigation.xml --mapping testdata/wordpress/navigation-mapping.json --site-id "$PRESSPROUT_SITE_ID" --navigation-id 701 --locale uk > menu.json
```

Review the generated document, import its articles, then save it against the destination menu's current version. Classic and block menus can link to a localized category or tag, including an empty archive. Supply the taxonomy mapping from `term-map`. A dynamic Page List still needs editorial review. [Manage navigation](#manage-navigation)

ACF Local JSON can be inspected before a WXR export is available. The inventory counts groups, layout variants, field kinds, nested fields and clone targets. The schema compiler builds a destination type and a matching import map in memory. By default it reports how much of the source it can represent. Use a stable destination type UUID across runs so edits to a field name preserve its identity.

Include referenced groups and fields in the same Local JSON bundle when importing ACF Clone fields. The compiler resolves local targets for seamless clones and for grouped clones with block presentation, including clones inside repeaters. Each occurrence gets its own stable destination field IDs. The import map accounts for the source name-prefix setting. Review reported missing, ambiguous or cyclic references and unsupported presentation or conditional rules before applying the schema. In the Desk schema editor, **Copy as optional group** creates a separately editable snapshot of the selected group.

```sh
go run ./cmd/pressprout import wordpress acf-inventory --acf /private/acf.json
go run ./cmd/pressprout import wordpress acf-locations --acf /private/acf.json --post-type page --post-template templates/resource.php
go run ./cmd/pressprout import wordpress acf-schema --acf /private/acf.json --site-id "$PRESSPROUT_SITE_ID" --type-id "$TYPE_ID" --key resource --label Resource
```

Before assigning fields to a destination type, run `acf-locations` for each source editing screen you plan to migrate. It reports `matched`, `excluded` or `needs_review` for each group by its position in the export. For a type in ACF's template registry, use the selected source template slug or `default` for the ordinary template. ACF always includes `page` in this registry, even with no custom page templates. Use `--no-post-templates` for a different post type with no registry entry. Omit both flags when you only know the post type. The report can still decide a group when another rule settles the result. [ACF template registry](https://github.com/AdvancedCustomFields/acf/blob/master/includes/acf-post-functions.php)

The check evaluates `post_type` and `post_template` location rules with `==` and `!=`. An explicitly inactive group is excluded. Custom rules that require PHP can leave a group in review. [ACF field group location rules](https://www.advancedcustomfields.com/resources/custom-location-rules/)

#### Import a template-specific WordPress schema

Add `--match-location` to `acf-schema` to compile the groups for a source editing screen. Supplying `--post-template` or `--no-post-templates` also selects this behavior. With only `--post-type`, the compiler keeps its original behavior of exporting every supplied group. The field and layout IDs for a given destination type remain stable across these choices. An unresolved group or a screen with no matching groups stops generation before any artifact is written to stdout.

For example, the following commands prepare one destination type for pages using a landing-page template. Use the same screen, destination type UUID and field-mapping options for both artifacts.

```sh
pressprout import wordpress acf-schema --acf groups.json --site-id "$SITE_ID" --type-id "$TYPE_ID" \
  --key landing --label Landing --source-key old-site --post-type page --post-template templates/landing.php \
  --emit definition > landing.type.json
pressprout import wordpress acf-schema --acf groups.json --site-id "$SITE_ID" --type-id "$TYPE_ID" \
  --key landing --label Landing --source-key old-site --post-type page --post-template templates/landing.php \
  --emit mapping > landing.mapping.json
pressprout import wordpress inventory --wxr export.xml --acf groups.json --mapping landing.mapping.json
pressprout migrate --type-file landing.type.json
pressprout import wordpress apply --wxr export.xml --acf groups.json --mapping landing.mapping.json \
  --site-id "$SITE_ID" --actor-id "$ACTOR_ID"
```

`inventory` and `apply` both report source counts under `acf_screens` for each scoped post type. Use `matched` and `excluded` to check coverage. `invalid_template` and `excluded_approved_paths` identify items that need review, with up to 20 example source IDs. A missing or empty `_wp_page_template` selects the default. A named template matches the stored identifier exactly. Use the complete original ACF JSON for both commands. [WordPress template metadata](https://developer.wordpress.org/reference/functions/get_page_template_slug/)

To import several templates of the same post type, generate a definition and mapping for each destination type. Give each type its own UUID, use the same `--source-key` and register the definitions with `migrate --type-file`. For example, generate the ordinary page mapping with `--post-template default` and the landing page mapping with `--post-template templates/landing.php`. Supply both files in one run:

```sh
pressprout import wordpress inventory --wxr export.xml --acf groups.json \
  --mapping page.mapping.json --mapping landing.mapping.json
pressprout import wordpress apply --wxr export.xml --acf groups.json \
  --mapping page.mapping.json --mapping landing.mapping.json --site-id "$SITE_ID" --actor-id "$ACTOR_ID"
```

The inventory's `acf_screens.page.matched_by_type` counts matches by destination type UUID, including zero for a configured type with no pages in the export. An exact template match takes precedence over an optional type-wide mapping. Conflicting template metadata requires review even when a fallback exists. Repeating the same template or assigning conflicting values to one item override stops the command before it writes. Together the input mapping files may occupy up to 16 MiB.

The importer resolves native ACF Post Object and Relationship links across the selected templates. If two new pages link to each other, it saves the drafts and any individually approved publications in one database transaction. Reversing the mapping files on a retry preserves article identities. If a later export moves a page to a different destination type or a requested public path is taken, the linked cycle keeps its previous revisions and publications. Independent articles can still advance. Publication requires `--publish`, a host and an approved path for each page.

Use the same repeated `--mapping` flags with `menu` to resolve links across templates and with `term-map` to prepare their vocabulary. A completed `term-map --emit mapping` document can be supplied as one file. It records the exact template choices under `template_types`, keyed by source post type and template identifier. Explicit external `post_objects` bindings are shared by ACF field key across the supplied mappings.

Pass `--emit issues` to locate individual fields or layouts that need review. Each entry gives a zero-based source path, category and reason. For example, `groups[0].fields[2].layouts[1].fields[0]` identifies the first subfield of the second layout in the third field of the first group. Keyed layouts follow their order in the JSON file. Use the same options as the intended import, including `--map-attachments` when supplying a media mapping.

For `unsupported_scope`, `path` identifies the affected field or layout and `controller_path` identifies the first controller the importer could not bind. Follow both paths in the source JSON. If the controller belongs to another repeated layout, two rows can hold different values. To use one shared value for that condition, place its controller on a common ancestor and regenerate the schema and mapping.

Add `--emit definition` to export the JSON accepted by `migrate --type-file`. Add `--emit mapping --source-key library --post-type post --locale en` to produce a WXR mapping. Write these named artifacts only to a destination intended for the site's schema. Review unsupported field kinds and conditional rules before cutover. Flexible rows carry one selected layout, and nested repeater rows remain ordered. Actual post values and media relationships require the corresponding source data.

The report includes `tabs_declared` and `tabs_renderable`. Named, unconditional tabs with mapped fields appear in the editor in their source order. In nested repeaters, each row keeps its own selected tab.

The report counts accepted static defaults in `editor_defaults_retained` and defaults needing review in `editor_defaults_unresolved`. For a static button group or plain single select that disallows an empty selection, the compiler can reproduce WordPress’s first-choice editor fallback when the configured token is invalid. The report counts these cases in `editor_default_fallbacks` and keeps the warning. In the desk, **Add** starts fields with their editor defaults. Each repeater row gets its own selection. Opening an article uses its saved values, including an empty selection or an omitted field. WXR import preserves the values in the export. Use `--emit issues` to locate defaults that need attention.

To choose a starting value from the editor's other selections, open **Conditional editor defaults** on a text, boolean or ordered choice-list field in the schema designer. Add up to eight rules and place the most specific first. For example, an article can start its label as “Bulletin” when its “Urgent” checkbox is selected and “News” otherwise. A condition can inspect a sibling in the same repeater row or a controller higher in that row's ancestry. The first matching rule supplies the value on **Add**. If none match, the field uses its static default or its usual initial value. Changing a checkbox later preserves what the editor already entered.

To repair a choice default in the destination, open the type in **Schema**, enable **Use editor default** on the field, choose an available option and save the schema. For a choice list, add the options in the order to store in a new field. Clearing **Use editor default** removes the setting. A configured false, empty text or empty list remains an explicit default.

Types with more than 50 fields show one page of field editors at a time. Use **Find fields by label or key** to locate a definition. Edits on different pages are saved together. Clear the lookup to reorder fields against the full schema. Parent selection still includes containers from every page.

The compiler reports the number of flexible layouts with an individual row bound in `layouts_with_limits`. The editor shows which layout needs another row and enforces limits independently in nested lists.

For an opaque ACF Color Picker, import the Local JSON definition and mapped WXR values, or choose the color editor on a new text field in **Schema**. Editors can use the native picker or type a six-digit RGB value such as `#AbC9eF`. Saving preserves its spelling, and clearing an optional field keeps it empty on reopen. Import reports identify transparency, unsupported return formats and source picker settings that need review. [ACF Color Picker](https://www.advancedcustomfields.com/resources/color-picker/)

#### Edit ACF WYSIWYG fields

To create one in Pressprout, open a type in **Schema**, add a text field, and set **Text editor** to **Rich text (WYSIWYG)**. The same control switches an existing free-text field between single line, multiline, rich text and code. ACF imports set the rich-text editor automatically. Changing the editing control preserves the field ID and its saved strings.

In **Articles**, select the field's formatted preview. Use **Text style** to choose a paragraph or heading level, or **Block quote** to quote text. The toolbar supports bold, italic, strikethrough, inline code, superscript, subscript, line breaks and links. Choose a bulleted or ordered list, then use **Indent list item** and **Outdent list item** to change its nesting. Enter splits the current item. In an ordered list, **List start** accepts a signed 32-bit number, including zero.

**HTML source** shows the exact stored string. Opening a field or switching modes leaves it untouched. A visual edit writes normalized HTML for that occurrence. Undoing back to the original document while the editor is open restores the original spelling, including entities and whitespace. Tables, custom styling, shortcodes and other unsupported markup open in source mode.

The visual editor accepts up to 256 KiB of HTML, 8,192 content nodes and 32 nested tags per field. An edit that crosses a limit leaves the previous content and selection in place. You can make a smaller edit or switch to **HTML source**. Larger saved values and read-only reviews open in source mode.

For public delivery, enable **Public in themes** on the field and its containers. In an article template, `{{renderField (index .Content.Fields "story")}}` displays supported formatting for the published revision. [Theme field rendering](docs/themes-and-modules.md#presentation-data-and-helpers)

#### Import ACF images and files

Add `--map-attachments` when generating both the ACF definition and its mapping. To import the original files with the articles, supply a local copy of the WordPress uploads directory. The private files directory must already exist. Use the same destination and source key on retries.

```sh
pressprout import wordpress inventory --wxr export.xml --acf fields.json --uploads-dir ./uploads
pressprout import wordpress apply --wxr export.xml --acf fields.json --mapping mapping.json \
  --site-id "$PRESSPROUT_SITE_ID" --actor-id "$ACTOR_ID" \
  --uploads-dir ./uploads --private-files-dir "$PRESSPROUT_PRIVATE_FILES_DIR"
```

Inventory checks whether each attachment's `_wp_attached_file` opens as a regular file of 1 byte through 128 MiB inside the supplied directory. Read `uploads.outcomes` and `uploads.details` for missing or rejected files. This check needs only the source files. Applying the export reads the bytes, computes SHA-256, detects the media type and registers private versions before importing dependent articles. Attachment URLs are never fetched. [WordPress attached-file metadata](https://developer.wordpress.org/reference/functions/get_attached_file/)

For a recovery check, compare the imported version's detected type and SHA-256 with the local original. An attachment can enter the private library without any article using it. An article can use the same version as both a featured and inline image, with separate publication approvals. Confirm each intended occurrence in a pinned preview. Test protected delivery separately if readers should download the original bytes.

Apply reports attachment results under `attachments`, keyed in the detail list by the WordPress attachment ID. A missing file leaves its article pending while independent articles can import. Restore the missing file and repeat the command. The same ID, filename and bytes reuse the original version. Changed source bytes or a renamed file produce a conflict and preserve the existing selection. Both reports count the whole export and retain up to 1,000 attachment details. When that limit is reached, the earliest attachments needing review take priority over successful entries.

An optional `attachments` object in the mapping lets an operator select versions already in the destination library. Each key is a WordPress attachment ID and its value is an immutable media **version** UUID. Explicit entries take precedence over the uploads copy and can identify attachments omitted from the WXR. Two posts can reference the same version. Cross-site mappings fail preflight. An image field that resolves to a non-image leaves its article pending reconciliation.

In **Media**, an operator can upload a file or add a replacement version. **Share with editors** makes that version's filename, detected type, size and identifier available to accounts that can read drafts on the site; when the version also has a prepared public featured or inline image, editors see that image as its thumbnail in the media pickers, never the original. Existing versions and new replacements start private. An operator can select a private version directly. Access to file bytes still requires the configured delivery permissions.

In the article editor, search by a case-sensitive filename prefix. Results show the detected type, size and version ID. Saving pins that version even after a newer one is uploaded. **Retract from editors** removes it from future editorial selections. Someone editing a draft that already contains it can keep its UUID, replace it with an available version, or clear an optional field.

On a previously imported type, open its fields under **Content types** › **Field groups** and set the reference field's **Reference editor** to **Image version picker** or **File version picker**. In a schema file use `"reference_editor":"image"` or `"reference_editor":"file"`. If the source defines extra upload restrictions, `--emit issues` identifies the field and rule that need review. [ACF Image](https://www.advancedcustomfields.com/resources/image/) · [ACF File](https://www.advancedcustomfields.com/resources/file/)

#### Ordered image galleries

In **Schema**, add a reference field and choose **Ordered image gallery**. Set the minimum and maximum number of images if needed. In **Articles**, search the media library, add image versions, move them into order and save the draft. Each repeater row has its own selections. Replacing a file in the library leaves existing revisions pinned to their original versions.

For an ACF Gallery, generate the definition and mapping with `--map-attachments`, then supply the WXR and the uploads directory or an explicit attachment map. Pressprout preserves the source order and checks the selection count. A missing attachment, a duplicate selection or a non-image holds that article for review. Resolve the reported entry and rerun the import. Check `--emit issues` for any source library, MIME or image-size restrictions that need review. [ACF Gallery settings](https://www.advancedcustomfields.com/resources/gallery/)

Imported galleries start private. To display one, enable **Public in themes** for the field and its containing fields, then save an article revision using that schema. In **Media**, choose **Prepare public inline image** for each selected version. A custom theme can then render the approved images in order. A pinned preview can show the draft's selection before publication. Revoking an image or removing theme access from a parent takes effect on the next request, including requests to a previously issued image URL. [Theme example](docs/themes-and-modules.md#ordered-image-galleries)

#### Featured images

To import WordPress featured images, pass `--featured-images` to `import wordpress apply` together with `--uploads-dir` or an explicit attachment map. Pressprout resolves the article's `_thumbnail_id` to one immutable image version. A missing attachment or a file with a non-image media type leaves the article pending. On an opted-in source update, an absent or zero ID clears the selection. [WordPress featured image ID](https://developer.wordpress.org/reference/functions/get_post_thumbnail_id/)

In **Articles**, choose **Featured image** and save the draft. Each translation and revision has its own selection. To make the cover available to themes, a site operator opens its exact version in **Media** and selects **Prepare public featured image**. This generates a JPEG of at most 1,280 pixels on the longer edge from a JPEG, PNG, GIF first frame or decodable WebP of up to 24 megapixels. Transparent pixels are drawn on white. The JPEG contains the rendered pixels without source metadata or trailing bytes.

To inspect a private image first, open **Media** and select the file. Its attachment details show the newest version at up to 480 pixels on the longer edge; the **Versions** tab opens an older one. An operator can review it before any article uses it. **Share with editors**, **Prepare public featured image** and **Prepare public inline image** are separate decisions.

The preview link can show the prepared cover for its pinned revision while the article is still a draft. Publishing makes that revision's cover available at its article-specific URL. Selecting a replacement in a newer draft leaves the published cover in place. **Revoke public featured image** withdraws that version from every article using it. Withdrawing one article disables that article's image URL. The public image and its HTTP validator are checked against the current publication on every request.

Custom article templates receive `.Content.FeaturedImageURL`. The default theme displays it, and the public article head includes it in Open Graph, the social card and Article JSON-LD. [Theme presentation model](docs/themes-and-modules.md)

#### Inline images

In the article body, choose **Add image**, select a media version and enter alt text and an optional caption. Each occurrence keeps its own text and position, including when two blocks use the same version. A decorative image can have empty alt text.

In **Media**, select the file and choose **Prepare public inline image** for the version to display, on the **Details** or **Versions** tab. A private preview then serves the prepared JPEG for its pinned revision. Publishing serves the version in the published revision. **Revoke public inline image** removes its image blocks from public pages and private previews on their next request. An operator can approve the same version separately as a featured image. Run the serving instances with access to the shared private files directory.

Pass `--inline-images` to `import wordpress apply` to convert simple top-level Gutenberg image blocks into editable blocks. The importer uses each WordPress attachment ID to select an immutable image from the uploads copy or the explicit attachment map. Alt text and plain captions survive the conversion. An unmapped attachment or a non-image version leaves the article pending. Blocks without a source ID and blocks with links, formatting or other unsupported structure stay in the original source for review. The importer never fetches the original URLs.

#### Edit a formatted heading

In the article editor, choose **Add heading**, set **Heading level** (H2 through H6) and select **Heading text**. You can link a phrase, emphasize a word, or set an individual character as a superscript or subscript. Enter inserts a line break within the heading. For an existing plain heading, choose **Add heading formatting** to enable the same controls. The heading keeps its block ID when you change its level or formatting. Save the draft and publish it when readers should see the change.

WordPress import recognizes supported formatted Gutenberg headings automatically. Reapplying the WXR can prepare a new draft for an untouched earlier import. Locally edited articles receive a conflict for review. To convert a Classic article, use its retained source preview. On a multi-instance installation, update all servers and workers before saving the first formatted heading.

#### Import and edit Gutenberg lists

Run `pressprout import wordpress inventory --wxr ./site.xml --lists` to count convertible lists before writing. Pass `--lists` to `import wordpress apply` with the same WXR and mapping. Each top-level list counts once, including its nested items. The receipt records successful conversions in `blocks.converted_lists` and lists needing review in `unsupported.lists_unconverted`. When publication is requested, inspect `lists_publication_held_ids` for affected posts. The previous public revision stays available while you correct the source or review the draft.

In **Articles**, add a list or open an imported one. Choose bullets or numbering, set the first number, use letters or Roman numerals, or count backwards. Items can be moved with their children. A document supports eight levels and 1,000 list items across all lists.

Select **Item text** to edit one list item, or **Rich text** to edit a formatted block. Select a word or phrase and use the toolbar for bold, italic, strike, inline code or a link. Links accept HTTPS and relative destinations. For CO₂, type `CO2`, select the digit and choose **Subscript**. For m², select the exponent and choose **Superscript**. Selecting the other control switches the position and keeps any link or emphasis. In a rich-text block, Enter starts a paragraph and Shift+Enter inserts a line break. In a list item, Enter inserts a line break and **Add item** creates another item. Undo and Redo apply within the open editor. Escape returns to the text preview. **Save draft** writes the article revision.

In **Edit link**, use **Open link in** to keep the browser default or choose the current or a new tab. **Link relationship** accepts space-separated tokens, including `nofollow`, `sponsored`, `ugc`, `me` and portable WordPress extension tokens. Editing the destination retains these options. For new-tab links the public renderer adds `noopener`. An ACF WYSIWYG field exposes the same controls for supported HTML.

Set `"convert_lists": true` in the mapping to keep this choice across scheduled imports, or repeat `--lists` on each apply. A checkpoint protects earlier conversions and publication holds if the choice is accidentally omitted. WordPress saves list text and order without persistent item IDs. Pressprout compares a changed export with the last usable imported revision to retain IDs across identifiable moves and edits. Ambiguous replacements receive new IDs. The original WordPress markup remains in the draft. Custom styling, HTML anchors, per-item numbering overrides, and lists embedded in unsupported container blocks require review. [WordPress List block](https://developer.wordpress.org/block-editor/reference-guides/core-blocks/core-blocks-text/core-block-list/)

#### Import Yoast or Rank Math metadata

Run `pressprout import wordpress inventory --wxr ./site.xml --seo-provider yoast` to preview conversion. Choose `rank-math` for a site using Rank Math. The `seo` receipt counts reconciled metadata rows, affected articles and articles with publication blockers. It includes up to 1,000 source post IDs with reason codes. Metadata rows from an inactive plugin stay in the original source.

Add `"seo_provider":"yoast"` or `"seo_provider":"rank-math"` to the import mapping to repeat that choice on every apply. Alternatively, pass `--seo-provider` to each apply. Once a checkpoint records a provider, omitting it on a later run produces a conflict. To change plugins, explicitly select the new provider. Article updates still check for intervening local edits.

The selected provider also supplies the translation’s private editorial focus. For Yoast, the importer keeps the main keyphrase and each related keyphrase with its own synonyms. For Rank Math, the first keyword becomes the main phrase and subsequent keywords become separate targets. Reapplying the same WXR and mapping populates articles imported without these phrases. The `seo_focus_updated` count records committed private changes. If an editor has changed a focus selection, a conflicting source update is reported for review. Removing all source phrases clears only a selection the importer still owns. Invalid, ambiguous or oversized focus settings leave the saved selection intact and appear as advisories. The original WordPress metadata remains in the retained source block. [Yoast metadata format](https://github.com/Yoast/wordpress-seo/issues/10374) · [Rank Math keyword order](https://github.com/rankmath/seo-by-rank-math/blob/master/includes/modules/database-tools/class-update-score.php)

Pressprout imports supported per-post titles, descriptions, Open Graph and Twitter text, and crawler directives. The post-title variable can use the WXR title. Unknown variables, social image overrides and other source-only fields appear in the receipt. A canonical matching the source permalink follows the approved destination route. A different canonical or unresolved crawler restriction holds the article as a draft. If an approved publication was held, apply reports `seo_publication_held` and exits with an error. Any previous public revision stays live. Correct the source settings and retry the same mapping.

Review site-wide and post-type SEO settings separately during cutover. A WXR may omit a restriction inherited from a plugin setting. It also omits plugin-owned redirect tables and computed SEO indexes. [WordPress export](https://developer.wordpress.org/cli/commands/export/) · [Yoast post metadata](https://github.com/Yoast/wordpress-seo/blob/trunk/inc/class-wpseo-meta.php) · [Rank Math page metadata](https://github.com/rankmath/seo-by-rank-math/blob/master/includes/frontend/paper/class-paper.php)

#### Manage and import redirects

Open a public article in **Articles**, then open **Redirects** in its publication panel. Enter an old local path and choose 301, 302, 307 or 308. An account with the `seo` capability manages paths in the article's locale; with `seo` on a grant without a language, it can also claim an older unprefixed path. The article must be public on the selected host. Moving its canonical URL updates every alias immediately. The previous canonical becomes a 308 and appears in the same list. Withdrawing the article or moving it to Trash releases its paths. Making a publication private stops its redirects from being served.

Preview a CSV from Yoast SEO Premium or Rank Math PRO without a database. Supply the original WordPress origin when the export contains absolute URLs.

```sh
pressprout import wordpress redirects --provider yoast --csv redirects.csv \
  --source-origin https://old.example
```

Use `--provider rank-math` for Rank Math. Pressprout accepts exact, case-sensitive redirects that lead to a public article. Multiple old paths can lead to the same article. The preview follows permanent intermediate redirects to the final destination. Duplicate source paths, cycles, temporary intermediate hops, regular expressions, case-insensitive matching, external destinations, query strings and terminal 410 or 451 rules appear under `review`. Inactive Rank Math rules are skipped. Receipts show CSV record numbers, counting the header as record one. They retain up to 1,000 details and give review items priority. [Yoast CSV format](https://yoast.com/help/import-redirects/) · [Rank Math CSV format](https://rankmath.com/kb/how-to-manage-redirects-via-csv/)

If the old destination already matches the public canonical on the new host, the importer resolves it directly. Otherwise supply `--targets targets.json`, a JSON object mapping old destination paths to published article UUIDs, for example `{"/old-guide":"019ac000-0000-7000-8000-000000000051"}`. The preview includes explicitly mapped UUIDs. Add `--apply` and the site, host and audit actor to write the eligible rows.

```sh
pressprout import wordpress redirects --provider yoast --csv redirects.csv \
  --source-origin https://old.example --targets targets.json --apply \
  --site-id "$PRESSPROUT_SITE_ID" --host-id "$PRESSPROUT_HOST_ID" --actor-id "$ACTOR_ID"
```

A run with unresolved rows reports them and exits with a nonzero status. Each accepted row commits separately. Repeating the command recognizes identical rules. An existing path belonging to another article, a manually changed status or an explicitly removed rule requires review. A publisher can deliberately add a removed path again in the desk.

#### Manage subtree redirects

When a whole section moves, a site operator can map a language-prefixed subtree to another on the same public host. This rule maps `/en/library/manuals` to `/en/guides/manuals` if that destination is a current public article.

```sh
pressprout seo pattern-redirects set --source '/en/library/*' --target '/en/guides/*' --status 308 --expected-version 0
pressprout seo pattern-redirects list
```

The rules apply on `serve` and in `verify-urls` as soon as they exist. Each prefix must end in a single `/*`. The redirect preserves the remaining path segments and drops the query string. Exact routes and password gates take precedence. Among overlapping rules, only the longest matching prefix can supply a destination. If that article is unavailable, the reader gets the site's normal missing-page response. Existing exact redirects continue to use their own status.

To change or remove a rule, use the version returned by `list`, for example `pressprout seo pattern-redirects remove --source '/en/library/*' --expected-version 1`. Unpublishing or trashing an article protects its former canonical path and aliases from subtree redirects.

In the desk, a site operator manages these rules under **Tools › Redirects › Prefix redirects**, and the same screen's **Article redirects** lists every exact article redirect on the host with its destination, status and language. Adding a redirect there picks a public article; changing or removing one uses the article's current version through `/api/v1/content/{id}/redirects`. Moving an article keeps its former address as a 308 redirect, and withdrawing it removes its redirects. API clients list the host's redirects with `GET /api/v1/redirects` and manage prefix rules through `/api/v1/redirects/patterns`.

#### Import WordPress categories and tags

Run `term-map` against the destination to see which localized terms an export would use. It reads assignments from the post types and locale selected by your article mapping. The initial command only reads the vocabulary.

```sh
pressprout import wordpress term-map --wxr site.xml --mapping articles.json \
  --site-id "$PRESSPROUT_SITE_ID" --locale en
```

Check `counts` and the per-slug details. `existing` means the normalized slug and display label match. `missing` means a new term is needed. `review` identifies conflicts such as two source categories normalizing to the same slug. Pressprout stores a flat vocabulary. For a child category, or a category whose ancestry the export omits, supply an explicit destination UUID or pass `--flatten-categories` to accept direct assignments. A child then appears in its own public archive. Its parent receives only articles assigned directly to the parent.

```sh
pressprout import wordpress term-map --wxr site.xml --mapping articles.json \
  --site-id "$PRESSPROUT_SITE_ID" --locale en --create-missing --emit mapping > articles-with-terms.json
pressprout import wordpress apply --wxr site.xml --mapping articles-with-terms.json \
  --site-id "$PRESSPROUT_SITE_ID" --actor-id "$ACTOR_ID"
```

Use a separate output filename so the shell preserves the input mapping. Vocabulary registration can resume after an interruption. A complete mapping preserves existing article and field settings. Use that file as input when preparing the next locale. This mapping fragment binds the source category `wildlife` to an existing local term whose slug or label can differ.

```json
{"taxonomies":{"category":{"kind":"category","locales":{"en":{"wildlife":"019ac000-0000-7000-8000-000000000061"}}}}}
```

`term-map` handles `category` and `post_tag` by default. A mapping entry can also direct a custom source taxonomy to native `category` or `tag`. In a managed locale, applying an article replaces its **entire native term selection** with the distinct UUIDs from its mapped domains. An empty selection clears it. A missing binding in a managed domain leaves the article pending. An unmanaged locale retains its previous selection. The importer checks term site, locale, and kind in the article transaction. It preserves older revisions and detects a local edit made after the last import. `mapped_term_assignments` counts resolved source assignments before the write. The article outcome records whether the transaction committed.

WordPress can export display names with HTML character references inside XML. During term registration Pressprout decodes one display layer, so an ampersand appears as `&` and a deliberately literal `&amp;` stays visible as that text. If an existing destination slug has a different label, review the mismatch or supply its confirmed UUID. The preview also flags a source slug reserved as a historical address. An explicit destination UUID keeps a confirmed mapping valid across renames. A menu keeps its own label when you later edit a term.

When preparing an export with menus, add `--menu` with one classic menu slug or `--navigation-id` with one block navigation post ID. This includes terms used only as menu destinations alongside article assignments in the chosen locale. A missing, conflicting or wrong-taxonomy source ID appears in the report before registration. To prepare more menus, pass each completed mapping as the next input.

```sh
pressprout import wordpress term-map --wxr site.xml --mapping articles.json \
  --site-id "$PRESSPROUT_SITE_ID" --locale en --menu main-menu --create-missing --emit mapping > menu-terms.json
pressprout import wordpress menu --wxr site.xml --mapping menu-terms.json \
  --site-id "$PRESSPROUT_SITE_ID" --locale en --menu main-menu > menu.json
```

#### Import ACF post objects

Add `--map-post-objects` to both `acf-schema --emit definition` and `acf-schema --emit mapping` to import ACF Post Object and Relationship fields. Multiple selections keep their WordPress order, including inside repeater rows and flexible layouts. Each selected article keeps the same occurrence ID if a later export changes its position. A native selection can refer to another mapped post in the same WXR by its numeric WordPress ID. A cycle, including a self-reference, commits all its drafts, approved publications and checkpoints in one transaction. If a member fails, the report identifies the affected posts so the operator can correct the export and retry. [ACF Post Object](https://www.advancedcustomfields.com/resources/post-object/) · [ACF Relationship](https://www.advancedcustomfields.com/resources/relationship/)

A custom single-post selector can store its own source identity. Pass `--post-object-type custom_selector` alongside `--map-post-objects` and add the field's exact stored WXR values to `post_objects` in the generated mapping. This example maps a selection from blog 3 and post 17 to an existing article. Obtain both destination UUIDs from Pressprout and the source post type and status from the source system.

```json
{
  "post_objects": {
    "field_related_article": {
      "3_17": {
        "content_id": "019ac000-0000-7000-8000-000000000023",
        "type_id": "019ac000-0000-7000-8000-000000000007",
        "post_type": "post",
        "post_status": "publish"
      }
    }
  }
}
```

The mapping is specific to the field key. Supply `post_status` when its source definition restricts statuses. Pressprout validates the declared source type and status against the field and verifies the destination site, type and Trash state. Private articles and drafts retain their visibility. An explicitly empty optional selection becomes null and a missing selection stays absent. A malformed list, duplicate destination or unmapped selection leaves the source article pending reconciliation. The schema compiler reports bidirectional relationships and multiple selections on custom field types for review.

For a native Post Object or Relationship with an ACF taxonomy restriction, include the selected WordPress posts and their term assignments in the WXR. A direct term assignment can establish a match. A parent filter can also match a descendant when the export supplies the hierarchy. Post Object requires a match in every configured taxonomy. Relationship accepts a match in any configured taxonomy. Within one taxonomy either field accepts any configured term. An explicit destination article UUID still requires evidence for the source selection. This check runs during import independently of native term binding. After import, the article picker follows Pressprout's editorial permissions. [ACF Post Object query](https://github.com/AdvancedCustomFields/acf/blob/master/includes/fields/class-acf-field-post_object.php) · [ACF Relationship query](https://github.com/AdvancedCustomFields/acf/blob/master/includes/fields/class-acf-field-relationship.php)

Mapped post objects use the desk's **Article picker**. An editor can search by words in the title or body, see the title and locale, and replace the selection. Search includes active drafts within that account's site, locale and article permissions. If an existing selection is outside those permissions, the desk shows its saved UUID and the editor can keep it when saving other changes. **Clear article** records an explicit null for an optional field. **Remove value** removes the occurrence. The WordPress type and status filters apply during import. New editorial choices use Pressprout permissions.

To enable the picker on a previously imported reference, open the type under **Content types** › **Field groups**, choose the field, set **Reference editor** to **Article picker**, and save the schema. A schema file uses `"reference_editor":"article"` on a field whose `kind` is `reference`. The field ID and saved UUIDs carry over.

To add an ordered selection to an existing content type, create a **reference** field and choose **Ordered article list**. Set **Maximum articles** if the list needs a limit. A required list or a positive minimum belongs in the type's initial definition. Editors can add, replace, move or remove articles within each row. Enable **Public in themes** on the list and its enclosing fields to make eligible links available to a custom theme. [Theme template example](docs/themes-and-modules.md#related-article-fields)

Imported references are private by default. To expose a list from the first publication, set `public` on the list and its ancestors in the compiled definition before registering it. If a revision already exists under a private schema, enable theme access, save a new revision and publish it. Revoking access hides the links on the next request.

### Define a localized site options page

An options page holds settings shared by the installation. Its field definitions belong to the page, and each language has its own values. A site-wide operator can edit private scalar fields, choices and ordered containers. Field IDs and row IDs stay stable when labels or keys change.

Save this definition as `newsroom-options.json`. Keep the same field UUID when revising the definition.

```json
{
  "title": "Newsroom settings",
  "fields": [
    {"id":"b8386e67-a2d4-4d0c-9b4e-50072c58ee6d","key":"contact_line","label":"Newsroom contact","kind":"text","max_length":160}
  ]
}
```

```sh
pressprout options define --key newsroom --expected-version 0 --file newsroom-options.json
pressprout options list
pressprout options show --key newsroom --locale uk
```

Open **Site options** in the desk to edit a language edition. A new edition starts empty. Saving checks both the definition version and that edition's value version. To revise the definition, pass the version returned by `options list` to `options define`. If existing values in any language would become invalid, the command identifies the conflicting edition. Option values are available to authenticated operators through the CLI and editorial API.

### Check focus phrases while editing

Open the **SEO** panel below the article. **General** previews the search title and description, **Social** edits social and Twitter metadata, and **Advanced** controls crawler directives. On a saved article, expand **SEO focus phrases** to review the draft. Enter a primary phrase and up to five word forms or synonyms. For a Ukrainian article, you might enter *відкрита бібліотека* and add *відкритої бібліотеки* to count the genitive form. The desk uses the article's language for word boundaries and case, including when you switch the interface language.

Choose **Add related phrase** to track a second topic, such as *читацький клуб*. You can track up to 32 related phrases, with up to 256 UTF-8 bytes per phrase. Each has its own variants and match counts, so an occurrence of *читацький клуб* counts toward the reading club topic independently of the library topic.

With more than five related targets, use the target selector to edit a phrase and inspect its counts. Saving retains every group, including those outside the current view.

The counts update as you type in the title, slug, search metadata, headings and native body text. The search title falls back to the article title. A dash for the description means the article has no override. Custom fields, theme output and retained WordPress blocks are outside the analysis. The checks run in your browser without a model.

Expand **SEO readability** to review the working article in its own language. The desk shows excerpts for sentences or headings over 25 words, paragraphs over 100 words, and runs of three sentences in one paragraph with the same first two words. Counts update while you type. Editors decide whether a passage needs rewriting.

Choose **Save focus phrases** to share the ordered list with editors who can read that article. Each translation keeps its own list. Article text and search metadata follow the usual **Save draft** and publication steps. [Editor behavior](docs/publishing.md#routes-seo-and-cache-correctness)

### Set the site's SEO defaults

The desk's **SEO** section (`/admin/seo/dashboard`) opens on a dashboard that counts the drafts you can edit: those without their own search description or focus phrases, hidden from search engines, or published with unpublished changes, and their open quality findings. For site-wide operators it also checks the site's defaults and links to **Redirects** and the **404 report** under Tools and to the public sitemaps.

Operators edit the defaults in **SEO settings** (`/admin/seo/settings`), one form on six tabs: **General** (the title pattern, such as `{title} {sep} {site}` where `{site}` is the site title in the page's language and `{sep}` the chosen separator, and the search description of articles without their own), **Titles & Meta** (per content type: a title pattern and description falling back to General, robots directives such as **No index**, which also keeps the type out of sitemaps, feeds and language alternates and sends `X-Robots-Tag`, and the structured data type), **Social** (Open Graph and X title and description, a default image, the X account for `twitter:site`), **Schema** (the organization named as publisher in structured data, its logo and its profiles on other sites as `sameAs`), **Webmaster tools** (verification codes for Google, Bing, Yandex, Baidu, Pinterest and Naver, pasted as the code or the whole meta tag and written into every public article and archive head) and **robots.txt** (the site's rules; `/robots.txt` adds the sitemap addresses after them). **Save changes** saves every tab together. Public pages use the change at once on every server. A default image or logo must be an image version whose public rendition is turned on in the media library; public pages link it under `/_media/site/`. The same versioned settings are `pressprout seo show --site-id "$SITE_ID"` and `pressprout seo set --site-id "$SITE_ID" --expected-version 3 --file seo.json`, where the file holds the complete settings object; the API is `GET` and `PUT /api/v1/site/seo`. [SEO settings API](internal/httpapi/openapi.json)

### Edit SEO across drafts

Open **SEO** › **SEO drafts** in the publishing desk (the earlier address `/admin/seo` still opens it). Use **Content type** and **Locale** to narrow the list to the articles you want to work on. Editors see the drafts their account can read and edit. **Load more drafts** adds another page to the workspace.

Edit each article's **Search title** or **Search description** directly. Expand **Social metadata and crawler directives** to edit its Open Graph or Twitter title and description, or set `noindex` and `nofollow`. Empty text restores the published site's normal fallback for that field. Older bodies without editable native metadata appear read-only.

To apply the same change to several articles, select their rows, choose an **SEO field** and a value, then apply it to the selection. **Clear selected override** stages a return to the default. Review the individual rows and choose **Save changed drafts**. Each changed article gets its own revision. Published metadata updates when a publisher releases that revision.

If another editor saves during the batch, the other articles can still save. The conflicting row shows its previous values, the newer saved values and your proposal. Choose which changes to keep, then save again. [Editorial API](internal/httpapi/openapi.json) · [Draft and publication behavior](docs/publishing.md#routes-seo-and-cache-correctness)

### Manage category and tag addresses

Open **Categories** or **Tags** under **Articles** in the publishing desk with a site-wide operator account (`/admin/taxonomies/category`, `/admin/taxonomies/tag`). As in WordPress, the form on the left adds a term and the table on the right lists the terms of one language, with search, sorting, pages, quick edit and bulk delete. The language tabs switch languages (`?locale=uk`). A category can have a parent category, and all its languages share that hierarchy. Each language has its own name, slug and description. **Count** shows the articles published in that language with the term and links to the article list filtered by it. A slug change updates native menu links and keeps the previous archive address working. After any number of renames, an old address redirects directly to the current one with HTTP 308. A valid archive pagination cursor survives the redirect.

A category or tag can also carry private editorial fields for each of its languages. Define a group using the same JSON `title` and `fields` structure as a site options page. For example, define a research contact group with `pressprout taxonomy fields define --kind category --key research-contact --file contact-fields.json --expected-version 0`. Open the category in **Categories**, choose its language tab and save the group's values under **Term fields**. Use `taxonomy fields show --kind category --key research-contact --term-id "$TERM_ID" --locale uk` to read that edition as an operator. Create the term localization first. Tags can use their own definition under the same group key. Public archives show the term's published label and slug.

If another operator saves the same localization while you are editing, the desk shows the current name, slug and description alongside your changes. Review them before saving again. Fields you left untouched keep the other operator's changes.

To add another language, open the term: under **Languages**, each site language without a translation has a row for its name and slug, and that language's tab opens a form with the description too. The add form also takes names in the site's other languages. Open an existing translation from **Languages** to edit it. All editions share the term ID. Each keeps its own name, address and rename history. If someone has already created that language, the desk keeps what you entered for review.

**Delete** removes one language of a term, as WordPress deletes a term: its name, slug, description, archive addresses and private fields in that language go, and so does the term from the articles and menus that use it in that language. The confirmation says how many articles get a new revision without it, how many of them are live on the site, how many pending scheduled publications get a new version without it, and how many menu items are removed. Each article gets a new draft revision without the term; a live article also gets a copy of its live revision without the term, published at the same address, so the site changes at once. A pending scheduled publication whose revision has the term is copied the same way, and the copy carries the source revision's approval; a replacement or withdrawal schedule that expected the old live edition now expects the republished copy. Only the revision and expected edition change, so each schedule keeps its due time, zone, actor and window and runs when due. A menu item that links to the term goes, and its child items move up. Earlier revisions keep their assignments, and restoring one leaves the deleted term out with a notice instead of failing. If an article cannot be republished (for example, its live revision embeds a section revision that is no longer approved), the term stays and the desk links to the articles that still use it. When a category loses its last language, its subcategories move up to its parent. The API counts the changes with `GET /api/v1/taxonomy/terms/{id}/usage?locale=en`.

You can also create and list editions from the CLI. The `translate` command creates a localization once. A second call for the same term and locale returns a conflict. Listing uses an exclusive locale cursor in `next`.

```sh
pressprout taxonomy translate --site-id "$PRESSPROUT_SITE_ID" --term-id "$TERM_ID" --locale uk --label "Польові нотатки" --slug "польові-нотатки"
pressprout taxonomy translations --site-id "$PRESSPROUT_SITE_ID" --term-id "$TERM_ID" --limit 50
```

In the built-in theme, a translated archive's first page links to the other language editions. English and Ukrainian menus can select the same term and display their respective archive addresses. When importing translated WordPress articles, map each language's source slug to the same confirmed destination term ID.

Each previous slug belongs to its original term within the site, language and taxonomy. You can rename that term back to an earlier slug. To give the address to a different term, select the historical slug in the desk and confirm its release. The address returns 404 until someone claims it again. Reusing it will send existing bookmarks to the new owner.

The CLI can page through historical slugs or release one by its exact name. The optional `next` value is the decoded slug to pass as `--after` on the next call.

```sh
pressprout taxonomy aliases --site-id "$PRESSPROUT_SITE_ID" --term-id "$TERM_ID" --locale uk --limit 50
pressprout taxonomy release-alias --site-id "$PRESSPROUT_SITE_ID" --term-id "$TERM_ID" --locale uk --slug old-name
```

### Manage navigation

Open **Appearance → Menus** in the publishing desk with a site-wide operator account (`/admin/menus`). The language pills switch between the site's languages: each language has its own menus. Choose a menu in **Select a menu to edit**, or **create a new menu** with a name and a permanent key (lowercase letters, digits and hyphens; themes and locations refer to it). Rename a menu in its **Menu name** field and save; **Delete menu** removes it in that language after you confirm.

Add items from the column on the left: one section per content type (Pages, Posts and your own types) with **Most recent**, **View all** and **Search**, then **Categories**, **Tags** and **Custom links**. An article item follows the article's current public URL; withdrawing the article hides the item and its sub items. A category or tag item follows the term's archive in the menu's language, also after a slug change. A custom link keeps the local path, section link such as `#details`, or HTTPS URL you enter; local paths can include a query and fragment. Drag items into order, and drag right or left to change their level (up to four levels). Each item's settings also move it with the keyboard: **Up one**, **Down one**, **Under** the previous item, **Out from under** its parent and **To the top**. Changes apply when you save the menu.

A custom link marked as a group heading has no link and gives its sub items a heading. A group appears on the site when at least one sub item is visible. An article, term or custom link can carry a title attribute, relationship tokens such as `external` or `nofollow`, and an option to open in a new tab. The default theme includes `noopener` when opening a new tab. Every item, groups included, can carry **CSS classes**: class names such as `menu-cta is-new`, separated by spaces (up to 160 characters, each starting with a letter, an underscore or a hyphen). Themes read them as `.Class`; the built-in navigation puts them on the item's list element. A WordPress menu import keeps the classes of its items.

Themes ask for menus by key, and each key a theme uses is a menu location; the built-in templates use `primary`. **Manage locations** lists the active theme's locations and lets you choose, per language, which saved menu each one shows; the **Display location** boxes under a menu do the same from the menu's side. A location without a choice shows the menu whose key is the location, so sites that keep a `primary` menu need no setup. Choices for locations the active theme does not use stay listed until you clear them.

Operators can read or replace the same menu from the command line. A new menu has version zero. Read the current version before replacing a saved menu.

```sh
pressprout navigation list --site-id "$PRESSPROUT_SITE_ID" --locale uk
pressprout navigation show --site-id "$PRESSPROUT_SITE_ID" --locale uk --key primary
pressprout navigation save --site-id "$PRESSPROUT_SITE_ID" --locale uk --key primary --actor-id "$ACTOR_ID" --expected-version 0 --file menu.json
```

The file contains the ordered entries. A child uses the same shape as its parent. Saving an empty entries array clears the menu.

For an archive link, supply `term_id` with the site's term UUID and a label. The menu language must have a localization for that term.

```json
{"entries":[{"label":"Каталог","url":"/uk/catalog","children":[{"label":"Довідка","url":"https://example.org/help"}]}]}
```

### Arrange pages in a tree and give a section its own look

Open **Pages → Page tree** (`/admin/pages/tree`). Every language shares one tree: a row is a page in all its languages, with one state per language (published, changed since publication, draft, scheduled, in Trash or not translated). **Titles in** chooses the language the rows are named in. Drag a row to reorder it and drag it right to place it under the row above, up to eight levels; the move buttons do the same from the keyboard. Each move saves at once. Moving a page never changes its address. **Pages outside the tree** lists the pages not placed yet; **Add to tree** puts them at the end of the top level.

A site section gives a page and everything below it their own layout family, token set (colours and other design tokens) and navigation, such as a microsite with its own header and menu. Site sections are the `sections` [built-in module](#turn-built-in-modules-on-and-off), which is off by default: turn it on in **Settings › Modules** or with `pressprout module enable --module sections`. The page tree itself is always on. While sections are off, the desk shows the tree without section settings, pages render with the ordinary theme templates, and saved sections stay for when you turn them on again. Choose **Make site section** on a row, or **Pages → Site sections → Add site section**, pick the root page and a permanent key, then choose:

- **Layout**: a layout family the active theme declares (`section_layouts`), or **Inherit**.
- **Token set**: a token set the theme declares (`token_sets`), or **Inherit**; the colour swatches preview it.
- **Navigation**: **Pages in this section**, a **Saved menu** by key (its version in each page's language), **None**, or **Inherit**.
- **Member types**: types whose articles belong to the section even outside the tree, such as researcher profiles.

**Effective values** shows what the section's pages get and where each value comes from: this section, an enclosing section, the layout's token set or the theme default. Sections nest, and a page keeps its own article layout when it has one.

Reading the tree needs content, SEO or publishing access in any language. Changing the tree and sections needs content access for every language, because all languages share them. Choosing, changing or removing a saved menu for a section also needs the menus capability; the other navigation choices need content alone. Theme authors read the result as `.SiteSection`, `.PageTree` and `.TokensURL` ([site sections](docs/themes-and-modules.md#site-sections)).

### Browse published collections

The English latest articles are listed at `/_pressprout/en/archive` and, unless the home shows a selected publication, at the English home (`/` while English is the default), with RSS at `/_pressprout/en/feed.rss` and Atom at `/_pressprout/en/feed.atom`. Substitute `uk` for the Ukrainian edition. System addresses under `/_pressprout/` always name the language. A content type with published articles gets a scoped listing at `/_pressprout/{locale}/archive/{namespace}/{key}`. For example, publishing an English book from the sample schema makes `/_pressprout/en/archive/library/book` available. The listing disappears when its last public member on that host and locale is withdrawn. Assign localized categories and tags in the publishing desk to include the published revision in a term archive such as `/_pressprout/terms/en/category/research`. Draft edits to a term assignment take effect on the next publication.

Articles in the built-in theme link back to their language's archive and their content type's archive. A page placed in the page tree links through its parent pages instead, and a type claimed by a site section through the section's root page; such a trail starts at the language's homepage when Reading settings choose one. The final breadcrumb shows the published article title. To add the same trail and search-engine markup to a custom theme, place `{{renderBreadcrumbs .Breadcrumbs .Locale}}` in the article template. [Theme example](docs/themes-and-modules.md#presentation-data-and-helpers)

Select **Search articles** in the English archive or **Пошук статей** in the Ukrainian archive. For example, `/_pressprout/uk/search?q=ЄС` finds published titles and body text containing that whole word on the current host. Additional words narrow the result. A saved draft becomes visible to readers when its revision is published.

Editors can use **Search drafts** in the desk or pass `q` to `GET /api/v1/content`. The navigation article picker searches drafts in the menu's locale. Both use the editor's existing article permissions.
### Enable ranked reader search

Hybrid search returns links to published articles. A local embedding model encodes article passages during indexing and the reader's query at search time. The vector database compares them. The editorial LLM, a cloud account and a text-generation service are all optional. [Ollama embeddings](https://docs.ollama.com/capabilities/embeddings)

Keyword search works on every installation without a model. Readers can match words in a published title, authored excerpt or visible article text. The desk searches the corresponding draft. For hybrid search, create a separate database for the rebuildable vectors. It can share a server with the main CMS database. Choose the vector engine independently of whether the site uses PostgreSQL, MySQL or MariaDB.

For a Flexible Content row placed in the article body, its schema can explicitly include public plain-text fields in reader search with `"searchable": true`. Only selected rows and fields allowed by both the revision and the current schema contribute text. After changing a field's search policy, run the normal worker to refresh affected keyword documents and the search indexer to refresh their vectors. Old matches stop qualifying as soon as the policy changes.

Readers can also ask definition questions such as “what is tubeless” or “що таке безкамерна шина”. Word search checks all the words first. If no published article in that scope matches them all, it searches for the subject after `what is`, `what are` or `що таке`. Following **More results** continues that selection. Ranked search still sends the full question to the embedding model.

For sites offering ranked results, `pressprout worker` automatically refreshes passage indexes across all configured host languages when the search environment variables are set and the `semantic-search` module is enabled (every `5m` by default, configurable via `--search-index-interval` / `PRESSPROUT_SEARCH_INDEX_INTERVAL`, or `0` to disable, plus an incremental refresh shortly after publication events). You can also run `pressprout search index` manually for all configured languages (or pass `--locale <tag>` for one language). Until a language’s passage index is ready, readers receive keyword results.

| Vector database | Configuration |
| --- | --- |
| PostgreSQL with pgvector | The default is `PRESSPROUT_SEARCH_VECTOR_ENGINE=postgres`. Install the `vector` extension in the `public` schema. The indexer needs permission to create its `pressprout_semantic` schema and temporary tables. A separate serving account needs schema usage and read access to the index tables. [pgvector setup](https://github.com/pgvector/pgvector#enabling) |
| MariaDB with native vectors | Set `PRESSPROUT_SEARCH_VECTOR_ENGINE=mariadb` on both the indexer and the serving process. On MariaDB Community 12.3 you can create a second database on the same instance and put a go-sql-driver/mysql DSN naming that database in the credential file. Grant the indexer `CREATE`, `CREATE TEMPORARY TABLES`, `SELECT`, `INSERT` and `DELETE` on that database. A separate serving account needs `SELECT`. Community 11.4 can use an external vector database. [MariaDB native vectors](https://mariadb.com/docs/server/reference/sql-structure/vectors/vector-overview) |

Install a supported embedding model in local Ollama and record the full digest returned for its tag by `GET /api/tags`. The default model is `qwen3-embedding:0.6b` with 1,024 dimensions; the explicit `4b` and `8b` Qwen3 tags are also accepted. Put the secondary database DSN in a private file. Set the following variables alongside the usual Pressprout database, site and host settings. [Ollama model digests](https://docs.ollama.com/api/tags) · [Embedding endpoint](https://docs.ollama.com/api/embed)

```sh
export PRESSPROUT_SEARCH_VECTOR_DSN_FILE=/private/search-postgres.dsn
export PRESSPROUT_SEARCH_MODEL_DIGEST='replace-with-the-full-installed-model-digest'
# Indexes all configured host languages sequentially (or pass --locale en for one language)
pressprout search index
```

Ollama can serve the embeddings from another host. Set `--search-ollama-origin` (`PRESSPROUT_SEARCH_OLLAMA_ORIGIN`) under the same origin rules as the editorial assistant, and `--search-ollama-key-file` for a bearer key. Pin the digest that host reports for the model.

To use EmbeddingGemma, set `PRESSPROUT_SEARCH_MODEL=embeddinggemma:300m` and pin that installed model's digest. When `PRESSPROUT_SEARCH_DIMENSIONS` and `--search-dimensions` are absent, Pressprout selects 768 dimensions for Gemma. Explicit values of 128, 256, 512 or 768 are supported. Remove an inherited Qwen3 value of 1,024 before switching. Pressprout adds the model's retrieval instructions to queries and passages. These instructions, the digest and the dimension count identify a separate index profile; existing Qwen3 profiles remain unchanged. [EmbeddingGemma model card](https://gemma.ai/models/embeddinggemma/model-card-v1/)

Build the new profile for each served language before switching the serving process. The existing threshold of 0.64 was calibrated with Qwen3; evaluate Gemma on the site's questions before choosing its threshold. Searches start in the requested language; readers explicitly choose whether to include other site languages. Provision models, credentials and the vector database through the operator flags or environment; the desk controls which provisioned profile readers may use.

A site-wide operator can open **Settings → Search settings**. **Use server configuration** follows the deployment's own settings. **Keyword only** disables vector retrieval for that public host, including bookmarked hybrid searches. **Ranked search** saves the exact profile currently provisioned on the server. If that profile later changes or disappears, readers receive keyword results until an operator deliberately selects the available profile. Saved choices apply across serving processes sharing the primary database.

The screen shows the requested mode, effective mode and index readiness for each configured reader language. Readiness describes the vector index; model failures, timeouts and busy requests still fall back to keywords. Concurrent saves require a review of the latest settings. This first admin contract selects one deployment-provisioned profile; it does not download models, expose credentials or build multiple candidate profiles in the desk.

Both `search index` and `serve` use the site and publication host recorded by `site init`. For an existing manually configured site, pass its `--site-id` and `--host-id` to both commands.

Start `pressprout serve` with the same search profile, open the localized archive and choose **Search articles → Rank results by relevance**. To try a direct request, open `/_pressprout/en/search?q=sidewalk+shade&mode=hybrid`. Each ranked match links to its current public edition. **Browse keyword results** retains the query and gives access to further pages. A busy or unavailable model, a missing index, or a vector query exceeding `--search-timeout` returns keyword results.

On a host with several languages configured in **Reading settings**, select **Include other site languages** to search their public editions together. This choice works with keyword search and independently of **Rank results by relevance**. The URL uses `scope=all`, for example `/_pressprout/en/search?q=shade&scope=all&mode=hybrid`. Each result names its actual language and links to its current canonical address. Published translations in the same translation group occupy one result; when a matching edition in the reader's language is among the retrieved candidates, that edition is preferred. Articles with the same title but different translation groups remain distinct.

All-language search shows up to 20 results by default, with `limit` accepting 1–50. It has no next-page cursor and rejects `after`. **Browse keyword results** keeps the all-language scope; **Search this language only** returns to ordinary keyword search for the reader's edition. Ranked retrieval encodes the question once across all ready language indexes. If some indexes are unready, the page says so and includes keyword candidates from every configured language. When the model or index is unavailable, the fallback keeps that same language scope. Keyword matching uses the entered words; cross-language meaning matches depend on the selected embedding model and the site's measured coverage.

All-language search has no documentation-release filter. Published content currently has no documentation-version identity for search, so separately published releases can both appear. Search groups only recorded translations and does not infer a release or translation relationship from a title or path.

For a site with more complete coverage in one language, set `PRESSPROUT_SEARCH_FALLBACK_LOCALE=en` or pass `serve --search-fallback-locale en`. On an empty first page, a reader can follow a link to search that edition of the same site. The link preserves the original question, including a question written in another language, and the selected search mode. Leaving the setting empty disables the link.

On articles with published translations, the built-in theme opens **Choose a language** on the article itself. Selecting a language takes the reader to that edition's canonical address. Custom themes receive the language choices in `.Content.Translations` and control how and where to show them. [Article language choices for theme authors](docs/themes-and-modules.md#article-language-choices)

To offer a fallback for missing translations, choose the reader languages in **Reading settings** and set `serve --content-fallback-locale en` or `PRESSPROUT_CONTENT_FALLBACK_LOCALE=en` on each serving instance. Include the fallback language among the host's reader languages. The choices identify which language will open and mark an edition unavailable when neither it nor the fallback is public and indexable.

Use `--search-max-distance` to tune which semantic matches qualify. The default cosine distance is 0.64. A lower value accepts fewer passages. Test representative questions in each supported language and also try questions the site cannot answer. [Bilingual calibration](docs/roadmap.md#hybrid-reader-search)

`pressprout worker` automatically runs periodic passes across every language configured in **Reading settings** (default `--search-index-interval 5m`, or `0` to disable) and triggers a debounced refresh when publications commit; you can also run `search index --every 5m` standalone (for all languages, or with `--locale` for one). A successful pass prints how many articles it embedded or reused. Changed editions become eligible for semantic matches on the next completed pass. A withdrawal or password change removes the old match immediately. To change models, build the new profile for each locale before restarting serving instances with the new digest and dimensions. The secondary database is a rebuildable index. After restoring the main database, rebuild it for the restored installation. Using a fresh secondary database for a model rotation or restore also lets the operator retire the old database once its readers have moved.

### Evaluate search on your site's questions

A search is scoped to one site and publication host. By default each judgment searches its `locale` edition. Add `"scope":"all"` to evaluate all configured reader languages together, keeping `locale` as the reader's preferred edition. Use that site's current published paths when judging results. A product name may mean something different on a different site. If the reader follows an alternate-language link, evaluate the destination edition on the same host separately.

When you have a reader's question but no expected article yet, try the exact wording in the public search form. On a site with ranked search, select **Rank results by relevance**, then use **Browse keyword results** to compare the paths in the same scope. Record whether **Include other site languages** was selected. Ask an editor which published paths actually answer the question before adding it to the scored set. A missing translation and a question the site cannot answer are different judgments.

Ask an editor to list questions readers actually bring to the site and the published articles that answer each one. Include names and identifiers, paraphrases, and questions the site cannot answer. Save the judgments as UTF-8 JSON. Each case needs a canonical locale and an explicit list of canonical public article paths. Use `[]` only when the reviewer expects no answer. For example, a synthetic bicycle repair site could use the following file.

```json
{
  "queries": [
    {"locale":"en","query":"how do I repair a puncture","relevant_paths":["/en/fix-a-flat"]},
    {"locale":"uk","query":"як залатати камеру","relevant_paths":["/uk/remont-kamery"]},
    {"locale":"uk","scope":"all","query":"як залатати камеру","relevant_paths":["/uk/remont-kamery","/en/fix-a-flat"]},
    {"locale":"en","query":"lunar eclipse calendar","relevant_paths":[]}
  ]
}
```

```sh
pressprout search evaluate --judgments-file /private/reader-judgments.json
```

Run the command with the same database and optional vector settings as `serve`. It reads the current public editions for the selected site and host. The input accepts up to 250 queries, 32 relevant paths per query and 1 MiB in total. The report identifies each case by its one-based input position, lists up to five returned paths in display order and includes summaries for each language.

An all-language case records `scope: "all"`; a ranked observation with incomplete index coverage records `partial_languages: true`. Model failures still appear as `keyword_fallback`. The report's `dimensions` uses the selected model's effective default when no dimension option is supplied: 768 for EmbeddingGemma, 1,024 for Qwen3. Aggregate and locale summaries include every supplied scope; `scopes.same_language` and `scopes.all_languages` provide separate scope totals. Because translations collapse into one result, `recall_at_5` across several acceptable translated paths measures path coverage, not distinct-topic coverage. Review the returned canonical paths and first-hit measures alongside it.

Compare `hybrid` with `paired_keyword` for the same cases. `keyword` covers every case, including languages whose vector index is unavailable. `fallbacks` counts ranked requests served by keyword search. For answerable questions, `hit_at_5` measures how often the first five included any relevant article, `mrr_at_5` rewards placing the first relevant article near the top, and `recall_at_5` averages the share of expected articles found per question. `returned_precision_at_5` is the number of matched paths divided by the number of displayed positions across answerable cases. Include all relevant paths known to the reviewer. The report counts expected-empty cases separately and uses `null` when a ratio has no denominator.

For a model comparison, use `complete_hybrid` and `complete_paired_keyword` to exclude both fallback and incomplete language indexes from the paired sample. `partial_languages` counts ranked observations with incomplete language coverage, including any such fallback. These counts do not prove that all 30 supported languages have judgments: review the supplied locales and questions. Add `--require-complete-vectors` to fail with no report as soon as any case lacks complete vector coverage. The ordinary report retains partial results for diagnosing a deployment.

To compare distance thresholds, rerun the same judgments with `--search-max-distance` and the same published content. `judgments_sha256` identifies the exact input bytes; `profile_id`, model digest, dimensions, distance, runtime epoch and UTC start/finish times identify the run. The query text is omitted, but the digest is not anonymization and returned public paths can still be sensitive. A restore epoch change or maintenance state prevents a successful report. Ordinary publishing is not frozen across these sequential reads, so keep the corpus stable during a comparison. `p95_us` measures retrieval in sequential CLI calls, including the encoder when used. HTTP rendering, concurrent traffic, memory and indexing delay need separate measurement. Qwen's existing 0.64 distance is not a calibrated Gemma recommendation.

Developers can run an opt-in contract against an already installed local model. Set `MODEL_DIGEST` to the exact digest reported by that Ollama installation. The test does not download models or change site settings. It calls the production encoder for query and passage prompts, checks every supported Gemma dimension (128, 256, 512, 768), and exercises six query languages against three synthetic English passages. Other supported Qwen profiles use their normal default width. A wrong digest or unavailable model fails the test.

```sh
PRESSPROUT_TEST_LIVE_EMBEDDINGS=1 \
PRESSPROUT_TEST_EMBEDDING_MODEL=embeddinggemma:300m \
PRESSPROUT_TEST_EMBEDDING_DIGEST="$MODEL_DIGEST" \
go test ./internal/semantic -run '^TestLocalEmbeddingProfile$' -count=1 -timeout 11m -v
```

The default encoder origin is `http://127.0.0.1:11434`; `PRESSPROUT_TEST_EMBEDDING_ORIGIN` may select another permitted origin. The test is skipped during ordinary offline checks. Its tiny corpus proves encoder compatibility and basic cross-language discrimination; it does not test the SQL index, publication filtering, public HTTP latency, all 30 languages, or site relevance. Use the judged `search evaluate` workflow for those acceptance decisions. The prompt and dimension contract follows the [EmbeddingGemma model card](https://huggingface.co/google/embeddinggemma-300m).

A second opt-in contract, `TestLocalEmbeddingPublicSearch` in `internal/app`,
joins the installed encoder to native publication, a disposable pgvector index,
and public HTTP search. It uses questions in all 30 interface languages against
three synthetic English articles. It checks explicit cross-language selection,
saved profile enable/disable, partial versus complete language indexes, private
and draft exclusion, withdrawal without reindexing, Arabic RTL and the strict
CLI evaluation report. Its permissive distance of 2 checks ranking and wiring;
it is not a recommended production threshold or a representative relevance benchmark.

Provision two separate empty, disposable databases first, installing the
`vector` extension in the PostgreSQL secondary. Set `PRESSPROUT_TEST_LIVE_SEARCH=1`,
`PRESSPROUT_TEST_DISPOSABLE=1`, `PRESSPROUT_TEST_ENGINE`, `PRESSPROUT_TEST_DSN`,
`PRESSPROUT_TEST_DATABASE`, `PRESSPROUT_TEST_SEMANTIC_DSN` and
`PRESSPROUT_TEST_VECTOR_DATABASE`, plus the same model, digest and optional
loopback encoder origin shown above. Each database name must independently match
`ps_` followed by 32 lowercase hexadecimal characters; both DSNs must use
`127.0.0.1`. The test migrates and writes only these explicit fixtures. The caller
owns their creation and removal; do not use existing site or index databases.

```sh
go test ./internal/app -run '^TestLocalEmbeddingPublicSearch$' -count=1 -timeout 11m -v
```

### Deliver private downloads and mail

Set `PRESSPROUT_SITE_ID` to the site UUID and `PRESSPROUT_PRIVATE_FILES_DIR` to a private persistent directory shared by the CLI and serving instances. Set `PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE` to a private file containing 32–256 bytes of key material. The import and package receipts supply the identifiers used in subsequent commands.

```sh
go run ./cmd/pressprout download import --file /private/source/report.pdf
go run ./cmd/pressprout download package --label "Field report" --version-id "$VERSION_ID" --quota 20
go run ./cmd/pressprout download grant --package-id "$PACKAGE_ID" --version-id "$VERSION_ID" --idempotency-key order-123 --token-file /private/new-token
go run ./cmd/pressprout download revoke --grant-id "$GRANT_ID"
```

Serving instances started with the same key file can also issue grants from the desk (see below). Send the token in an `Authorization: Bearer` header on `GET /download/<grant-uuid>`. A resumed range rechecks the same grant. To tie eligibility to a published article, pass its ID to `download package --content-id`.

`--quota 20` allows the package to issue twenty grants. Add `--download-limit 3` to allow three file responses per grant. A successful full or partial GET reserves one use before streaming begins, so an interrupted transfer can consume a use. HEAD requests, unchanged conditional requests and rejected ranges leave the allowance intact. At the limit, the server returns HTTP 429. Omitting the option keeps transfers unlimited.

For a package with a shared allowance per site account, set `download package --account-download-limit 5` and pass the recipient's existing site user UUID as `download grant --account-id "$USER_ID"`. All of that user's grants for the package draw on the same five transfers. A recipient who forwards a bearer token shares their own allowance. Another account retains its own credits. Package and per-grant limits still apply. An account export includes its package usage. Erasing the account revokes those grants and removes the associated balance.

To give a recipient several files in one transfer, assemble a ZIP from two to fifty private file versions. Pass the resulting version UUID to the ordinary package and grant commands. The archive preserves file order and names, verifies each source checksum, and is subject to the same 128 MiB limit, terms, expiry and range handling as any other private file. Give each member a distinct portable filename when importing it.

```sh
pressprout download bundle --site-id "$PRESSPROUT_SITE_ID" --private-files-dir "$PRESSPROUT_PRIVATE_FILES_DIR" \
  --name press-kit.zip --version-id "$REPORT_VERSION" --version-id "$PHOTOS_VERSION"
```

For an optional private S3-compatible mirror, supply `--download-s3-config-file` on `download import` and `serve`. The config takes `endpoint`, `bucket`, `region`, optional `prefix`, and `credentials_file`. The credentials JSON contains `access_key_id`, `secret_access_key`, and an optional `session_token`. A relative credential path resolves from the configuration file. Keep these files outside the public site.

Protected imports write and confirm the mirror before registering the version. An authorized download can refill a missing local blob by verifying the mirror's bytes against the stored digest. To recover in advance, run `pressprout download recover --site-id "$PRESSPROUT_SITE_ID" --version-id "$VERSION_ID" --download-s3-config-file /run/secrets/download-mirror.json`. The local private directory remains the file source for native backup and restore.

To require agreement before download, enter the terms when creating the package in **Media** or **Downloads › Add new**, or pass `--terms-file /private/terms.txt` to `download package`. An unrestricted site operator can edit them in the download's **Download terms** box and inspect the number of grants that accepted each version. Each text change applies to existing grants on their next request. Saving an empty text removes the requirement.
```sh
pressprout download terms --package-id "$PACKAGE_ID"
pressprout download set-terms --package-id "$PACKAGE_ID" --actor-id "$OPERATOR_ID" \
  --expected-version 0 --terms-file /private/terms.txt
pressprout download terms --package-id "$PACKAGE_ID" --version 1
```

Give the recipient the public HTTPS address `/download/<grant-uuid>/terms` and their private grant token. The reader enters the token in the form, reviews the text, then selects the agreement checkbox and downloads the file. Keep the token out of the URL. The form works with JavaScript disabled.

For a package password, use the download's **Password** box in the desk (at least 15 characters) or run `pressprout download password --package-id "$PACKAGE_ID" --password-file /private/package-password --expected-version 0`. Recipients open the same HTTPS page, enter the grant token and then the password before any required terms. A successful unlock is scoped to that grant and public origin. Range and HEAD requests require the same proof. An API client can submit a URL-encoded `password` with its bearer and the public `Origin` to `POST /download/{grant}/unlock`, keep the returned cookie and present both credentials on the download. Check the current policy version with `download password-status`; pass that version to `download password` when rotating the password or using `--clear`. After native restore readers unlock again.

For API clients, a byte request awaiting agreement returns HTTP 428 with the terms URL in the `Link` header. Send the same bearer to `GET /download/<grant-uuid>/terms` to read `version`, `text` and `accepted`. After the reader agrees, POST JSON such as `{"version":1,"accepted":true}` to that URL, then retry the file request. HTTP 412 means the terms changed. Fetch and present the new text before accepting again.

A site-wide operator can open a download's **Statistics** box in the desk: completed downloads per UTC day and the counters below for the last 7 or 30 days or chosen days, at most 31. To request an exact interval from the CLI, supply both UTC timestamps or timestamps with explicit offsets. The start is inclusive and the end is exclusive. Each report covers at most 31 days.

```sh
pressprout download statistics --site-id "$SITE_ID" --package-id "$PACKAGE_ID" \
  --from 2026-11-01T00:00:00Z --until 2026-11-08T00:00:00Z
```

Issuing one grant and resuming its download three times consumes one grant. GET, HEAD and range counters describe separate aspects of authorized HTTP requests and can overlap. A conditional request may record 304, and an invalid range may record 416. Requests still awaiting a recorded result appear as unfinished. Byte totals use what the response writer recorded, including partial transfers and error bodies. A grant rejected before authorization creates no transfer record.

**Manage downloads in the desk.** Site-wide operators find **Downloads** in the desk menu, in the layout of WordPress's Download Monitor. Other accounts see neither the menu nor the endpoints.

- **All downloads** lists every package, newest first, with its number of versions, its downloads (completed full and partial GET responses over its lifetime), its access (terms, password, grant quota, per-grant and per-account limits, expiry, pinning to an article) and its creation date. Views separate active, expired and revoked downloads, the search matches titles, and **Revoke** (a row action or the bulk action) ends every grant of a download at once.
- **Add new** creates a download from one or more files of the media library, with optional terms, limits and a last day (UTC). The title, limits and expiry can change later, as can terms, a password and the bound versions.
- The edit screen shows the download's versions, newest upload first, each with its grants and downloads. **Add version from the media library** binds another file version; a grant names one version, so existing grants keep theirs and bound versions stay. The boxes beside it show the terms, the issued grants (expiry, transfers against the per-grant limit, the accepted terms version and whether an account is bound, never which), the statistics, the status and limits, and the password. A grant can be revoked from its row.
- **Rename** changes the title. **Edit limits** changes the grant quota, the per-grant and per-account download limits and the expiry. Before saving, the desk shows how many active grants the new limits would exhaust or shorten and asks for confirmation. Existing grants take the new per-grant limit: a grant already at or over it is exhausted, and a download that was unlimited counts each grant's completed transfers from the audit. Account balances are capped at a lower account limit, an earlier expiry caps the expiry of grants, and a later one reopens an expired download. The account limit cannot switch between zero and above zero, and a revoked download cannot change. Both changes appear in the log as `package_changed`.
- **Notes** on a version hold up to 4 KiB of plain text, such as a changelog. Recipients see the notes of their grant's version on the download's terms page.
- **Remove** unbinds a version that no grant was issued for; a download keeps at least one version, and the file stays in the media library. The log records `version_removed`.
- **Issue grant** creates a grant for one version, with a lifetime from one minute to 24 hours (15 minutes by default) and, for a download with an account limit, the recipient's account. The desk shows the token and download link once and never stores them: the token comes from the server's grant key and the request's idempotency key, so repeating the request returns the same grant and token while it is valid, without spending quota again. The button appears when `serve` runs with `--download-grant-key-file` or `PRESSPROUT_DOWNLOAD_GRANT_KEY_FILE` (the same 32–256 byte key file as `download grant`); otherwise issue grants with `download grant`.
- **Logs** lists grant issuance and revocation, download revocation and changes, and every authorized GET and HEAD, newest first, filtered by download, event (including changes and removed versions) and UTC days (at most 31). **Export CSV** downloads the same entries with the columns `occurred_at`, `package_id`, `label`, `event`, `range_requested`, `status_code`, `bytes_written`, `grant_id`, `version_id` and `file_name`. The audit stores no IP address, browser or account, so neither does the log.

The endpoints are under `/api/v1/downloads/`: the package list (`status`, `s`, `order=newest`), `counts`, create, read, `files` (with `files/{version}` and its `notes`), `label`, `limits` (with `limits/impact`), `revoke`, `grants` (list and issue), `password` and `statistics/daily` per package, `grants/{id}/revoke`, `log` and `log.csv`. Each requires an unrestricted site operator; `internal/httpapi/openapi.json` describes them.

Validate a synthetic mail intent locally with `mail test --simulate`. For delivery, configure `PRESSPROUT_SMTP_ADDR`, `PRESSPROUT_SMTP_MODE` and, for authenticated relays, `PRESSPROUT_SMTP_USERNAME` and `PRESSPROUT_SMTP_PASSWORD_FILE`. Queue using `mail enqueue` and run `mail drain` to attempt due messages. If the relay disconnects after accepting the message body, inspect `mail status` and the relay's records before recording the outcome with `mail reconcile`.

```sh
go run ./cmd/pressprout mail test --simulate --from editor@example.org --to operator@example.org --idempotency-key delivery-check
```

Before mail routes have ever been configured, the worker automatically sends
directly to recipients' mail servers. No provider credentials, local mail daemon
or enable flag is needed. Explicit SMTP settings and saved site routes take
precedence. Removing saved routes stops delivery, including after a restart;
database or configuration errors never activate the fallback.
The former `--mail-local-fallback` option and `PRESSPROUT_MAIL_LOCAL_FALLBACK`
environment variable are accepted for compatibility but no longer affect delivery.

The built-in sender uses verified STARTTLS, public DNS MX destinations and the
normal durable queue. Password recovery keeps its sender, verified recovery
address and shared encryption-key requirements. The host needs outbound TCP 25
and an appropriately configured sending domain; recipient acceptance is not a
guarantee of inbox or spam-folder delivery. See [built-in mail delivery](docs/mail-providers.md#built-in-mail-delivery)
for requirements and diagnostics.

#### Route mail by sender

For multiple SMTP, Postmark, Amazon SES, Mailgun or SendGrid connections, set `PRESSPROUT_SMTP_ROUTES_FILE` to a local JSON file, or pass `--smtp-routes-file` to `mail test`, `mail drain` or `worker`. Remove the individual SMTP settings from that process's environment. Use the same configuration on each mail worker for the site. A running worker loads it at startup. Restart workers after changing the file or rotating a credential.

The [mail provider support matrix](docs/mail-providers.md) distinguishes SMTP connectivity, native APIs, credentials, acceptance receipts, event intake and suppression. Gmail/Microsoft OAuth and other native provider adapters are not yet implemented.

```json
{
  "version": 1,
  "default": "transactional",
  "fallback": "backup",
  "connections": {
    "transactional": {"address": "smtp.example.org:587", "username": "notices", "password_file": "secrets/notices"},
    "backup": {"address": "standby.example.org:465", "mode": "implicit", "username": "notices", "password_file": "secrets/standby"},
    "newsletter": {"address": "lists.example.org:587", "username": "news", "password_file": "secrets/news"}
  },
  "senders": {"news@example.org": "newsletter"}
}
```

Connection keys appear in the delivery history. Use short operational names. Password file paths resolve relative to the routes file. The default transport mode is STARTTLS. An explicit sender match preserves the mailbox's local part and ignores case in its domain. In the example, `news@example.org` uses `newsletter`. An unlisted sender uses `transactional` and switches to `backup` on its next retry after a transient failure. A dedicated connection retries on itself unless you set `"use_fallback": true` on that connection.

For a relay that requires one verified sender, set `"from_address": "notices@example.org"` on that connection. The reader sees that address in the From header. The SMTP envelope keeps the original bounce address by default. Add `"match_return_path": true` to use the configured address for bounces as well. Routing still uses the original sender, and the Message-ID stays the same across relays.

For delivery through the Postmark Email API, add a named connection such as `"postmark": {"transport":"postmark","token_file":"secrets/postmark-server","message_stream":"outbound","from_address":"notices@example.org"}` and select it as the default or in a sender rule. Put the Postmark server token in the referenced file and use a verified sender. The worker records acceptance when Postmark acknowledges the message with a message ID. Rate limiting can trigger a later retry. A lost acknowledgment enters the existing **unknown** queue for reconciliation. [Postmark Email API](https://postmarkapp.com/developer/api/email-api)

Optional [Postmark event reports](docs/postmark-events.md) show receiving-server delivery, bounce and complaint reports separately from accepted sends. Event intake is disabled until a local operator configures and arms it.

For Amazon SES API v2, configure a region and optional configuration set. The worker obtains credentials from its deployment; the routes document never contains them. SES acceptance does not establish delivery. See [Amazon SES mail transport](docs/ses-mail.md).

For Mailgun, configure its sending domain, region and worker token file. Accepted submissions retain a private provider receipt; uncertain acknowledgements wait for review. See [Mailgun mail transport](docs/mailgun.md).

For SendGrid, configure its region and worker token file. HTTP 202 records provider acceptance even without a correlation ID. See [SendGrid mail transport](docs/sendgrid-mail.md).

#### Notify an operator when mail fails

Use a separate HTTPS endpoint to receive a notification when a message enters the failed or unknown state. For example, save this configuration outside the public site and pass its path to `worker --mail-alerts-config-file` or set `PRESSPROUT_MAIL_ALERTS_CONFIG_FILE`. Replace the site UUID and endpoint with your own. The optional token file contains a bearer token for that endpoint and resolves relative to the configuration file.

```json
{"version":1,"site_id":"019ac000-0000-7000-8000-000000000051","endpoint":"https://alerts.example.org/pressprout","token_file":"secrets/alerts-token"}
```

The endpoint receives a JSON POST identifying the site, mail item, attempt, terminal outcome and event time. The event ID is also the `Idempotency-Key`. Record that key before acknowledging with HTTP 2xx so a timeout, worker restart or database restore can safely replay the request. The body excludes addresses, message text and provider responses. Use `pressprout mail notify --site-id "$PRESSPROUT_SITE_ID" --mail-alerts-config-file /private/mail-alerts.json --limit 20` to drain a bounded batch. Restored sites hold notification delivery until `restore finish`.

With the routes file in the environment, inspect a route without queuing or sending a message, then inspect the actual queue or a delivery by ID.

```sh
pressprout mail test --site-id "$PRESSPROUT_SITE_ID" --simulate --from news@example.org --to operator@example.org --idempotency-key route-check
pressprout mail list --site-id "$PRESSPROUT_SITE_ID" --state unknown --limit 50
pressprout mail status --site-id "$PRESSPROUT_SITE_ID" --mail-id "$MAIL_ID"
```

In **Tools › Mail**, a site operator can filter the log by delivery state and notification, search by mail ID, outcome code or (with a search key, below) recipient address, inspect the relay and outcome of each attempt, and reconcile a message with unknown acceptance. The log never shows addresses, subjects or message text. Consult the relay's records first. Recording acceptance or failure closes the intent. An acknowledged resend starts a new retry cycle on the primary connection and keeps the original Message-ID. Each decision records the attempt, time and operator. CLI decisions are identified as local operator actions. [SMTP routing and recovery](docs/platform-services.md#mail-and-forms)

#### Edit notification texts

The **Templates** tab lists every message the site sends: account recovery and security notices, the notifications below, and the form submission notice. Choose a notification and a language, edit the subject and the plain-text message, and save. Placeholders such as `{{reset_link}}` insert the notification's values; the editor lists them and refuses unknown names, a reset link in the subject, or a message without its required link. There is no other template syntax. Every message also carries an HTML version built from the same text: each character is escaped, blank lines start paragraphs and web addresses become links. The preview shows both versions with sample values. **Reset to built-in default** removes the site's text. A language without its own text uses its base language, then English.

To try a text, select **Send test**. The message goes through the queue and the worker to your own recovery address, with a marked subject and sample values that do not work. Set the sender of desk test messages with `serve --mail-from` (`PRESSPROUT_MAIL_FROM`; it defaults to `--account-recovery-from`). An operator without a recovery address cannot receive tests: enroll one with `pressprout user recovery-email --email-file`.

The **Transport** tab shows what each running worker reported at start and every minute: the site's mail routes, a routes file or individual SMTP settings, each connection's relay, security and sender override, and whether credentials, the recovery key and failure alerts are configured. Passwords and tokens are never shown. Beside it are the queue counts and each connection's outcomes over the seven-day retention. **Send test message** checks the whole path to your own address.

**Mail routes**, on the same tab, edit the site's own routes: connections (SMTP, Postmark, Amazon SES, Mailgun or SendGrid), the default and fallback connections, sender routes and sender overrides, with the settings of a routes file. SMTP, Postmark, Mailgun and SendGrid credentials stay in files on each worker host: enter the absolute path, never its contents. SES credentials are managed by each worker deployment. A worker started without `--smtp-routes-file` or `--smtp-addr` delivers through these routes and reloads them within ten seconds of a save; while it cannot load the current version (a missing file on its host, say) it delivers nothing and the tab says why. A worker with its own routes file or SMTP settings keeps them.

After replacing a credential file on every worker host, choose **Reload credentials** in **Mail routes**. The action advances the routes version without changing the document or sending a message. Check each worker's reported version and any load problem on the same tab; a worker that cannot read the current files pauses delivery and retries loading on its next check. The action is disabled while the route editor has unsaved changes. Workers started with their own routes file or individual SMTP settings are unaffected; restart those workers after rotating their credentials.
#### Send notifications

The **Notifications** tab sets the address notifications come from and the language of notifications to the administration address, and lists who receives each one. Until a sender is saved, the site sends no new notification. They are queued in the transaction of the change they report:

- to the **administration address** of General settings: a new account, a role change, and an authenticator turned off for another account, from the desk or the command line;
- to the **previous recovery address**, when an account replaces or removes it;
- to the **account**: sign-in from a browser it had not used before (with time, address and browser), review requests (to the chosen reviewer, or to every account that may publish the draft), and the account's article published by someone else or by its schedule.

Each account chooses on **Profile → Notifications** a notification address (a new one needs the current password; without one, notifications go to the recovery address), their language, and which of the account notifications it receives. A browser keeps a long-lived device cookie; the server stores only its digest per account, forgets it after 180 days without a sign-in, and does not report the first browser an account signs in from.

#### Find and resend mail

Start every process that queues mail (`serve`, `worker`, the mail and account commands) with the same `--mail-search-key-file` (`PRESSPROUT_MAIL_SEARCH_KEY_FILE`, 64 hexadecimal characters, for example from `openssl rand -hex 32`) to make mail searchable by recipient. The log then has **Find mail sent to an address**: the server keeps only a keyed digest of each recipient for the seven-day retention and compares digests; the address itself is never shown, and the search sends it in a request body, never in a URL. A failed message keeps its content until its retention ends, so **Send again** on its details queues it once more after you fix the cause; you confirm that the recipient may get it twice, and the decision is recorded with your account.

### Back up and restore an installation

Use `backup` to capture the complete application database, immutable private blobs, installed theme releases and compiled module inventory. The site ID identifies the installation for recovery. The native dump includes every site stored in the database. Keep deployment secrets and the matching application binary in your deployment backup. Put the native client tools for the server family on the operator's trusted `PATH`.

Quiesce writers, theme installation, schema changes and file reclamation for a repeatable database-plus-files snapshot. Choose a new bundle directory outside both asset roots. Its parent must exist. Run with the source operator DSN file and the actual managed theme repository.

```sh
go run ./cmd/pressprout --dsn-file "$SOURCE_DSN_FILE" backup \
  --site-id "$PRESSPROUT_SITE_ID" --output /backups/library-001 \
  --private-files-dir /srv/library/private --themes-dir /srv/library/themes
```

To show backup status in the desk, start `serve` with `--backup-dir` (or `PRESSPROUT_BACKUP_DIR`) set to the folder that holds the bundles, such as `/backups`. **Tools › Backups** then lists each bundle from its manifest with its creation time, database family, module count and inventory size, and marks folders without a manifest as unfinished. The desk reads only these manifests and cannot start, download or restore a backup. Site operators can read the same list from `GET /api/v1/backups`.

The completed bundle has a `manifest.json`, a streamed `files.ndjson` inventory, a native `database.dump` and the asset files. The manifest records the database family, site, module versions and integrity digests. Store bundles as private operational data. Restore from a trusted source because native dumps can contain database code. SHA-256 detects changed bytes. Authenticating the source and encrypting backup storage are deployment responsibilities.

Provision an empty database on the same engine family and a new path for restored assets. Keep servers and workers pointed away from the target. Use a matching Pressprout binary. These examples use `PRESSPROUT_DB_ENGINE` for the engine and separate DSN files for source and destination.

```sh
go run ./cmd/pressprout --dsn-file "$RESTORE_DSN_FILE" restore \
  --input /backups/library-001 --assets-dir /srv/recovered-library
go run ./cmd/pressprout --dsn-file "$RESTORE_DSN_FILE" verify \
  --site-id "$PRESSPROUT_SITE_ID" --private-files-dir /srv/recovered-library/private \
  --themes-dir /srv/recovered-library/themes
```

Restore checks the inventory, payloads and module manifests before importing. It then checks schema readiness, selected draft and publication revisions, canonical route ownership, private file checksums and retained themes. The target stays in maintenance. A source relay could have accepted a message after the backup was taken. Restore therefore holds every queued or leased message from the snapshot as `unknown` with code `restore_snapshot`. Releasing maintenance leaves those messages on hold.

Everyone signs in again on the restored installation. Restore discards copied desk sessions and their private preview links across all sites in the database. It also clears recovery enrollments and outstanding reset links. Operators can re-enroll verified mailboxes and editors can create fresh previews.

Use `mail list --state unknown` and `mail status` while the target is offline. Compare each message with the sending relay's records. For a confirmed send, run `mail reconcile --site-id "$PRESSPROUT_SITE_ID" --mail-id "$MAIL_ID" --expected-attempt N --outcome accepted`, replacing `N` with the attempt count shown in the status. For a confirmed failure use `--outcome failed`. A resend requires `--outcome resend --accept-duplicate` and a retained message body. Inspect pending schedules and outbox deliveries before releasing maintenance.

```sh
go run ./cmd/pressprout --dsn-file "$RESTORE_DSN_FILE" restore finish \
  --site-id "$PRESSPROUT_SITE_ID" --assets-dir /srv/recovered-library
go run ./cmd/pressprout --dsn-file "$RESTORE_DSN_FILE" check
```

Point the deployment at the destination database, `/srv/recovered-library/private` and `/srv/recovered-library/themes`, then start serving and workers. Every instance reads the fresh restore epoch from the database. Retrying `restore finish` keeps that epoch. Restored image requests that were unfinished in the snapshot appear as **Outcome uncertain**. An operator can review them in Media when the image provider is configured, or read their status through the editorial API. A failed native restore remains in maintenance. Use another empty database and new asset directory for the next attempt. MySQL and MariaDB can commit individual DDL statements before an import failure.

Before releasing maintenance, `restore finish` checks the license history for each file version and territory and verifies that queued editorial checks point to the selected draft. A superseded license marked active or a queued check referencing the wrong revision keeps the restored site in maintenance.

| Database | Operator tools and connection requirements |
| --- | --- |
| PostgreSQL | Use `pg_dump` and `pg_restore` compatible with the server. Provide one explicit host, user and database in a PostgreSQL URI or keyword DSN. Put TLS and passfile overrides in the DSN. Restore loads a custom-format archive in one transaction. Manage cluster roles separately. [PostgreSQL dump](https://www.postgresql.org/docs/17/app-pgdump.html) · [PostgreSQL restore](https://www.postgresql.org/docs/17/app-pgrestore.html) |
| MySQL | Use `mysqldump` and `mysql`, with rights to read the full dedicated database, inspect events and dump stored routines. The snapshot requires InnoDB tables and checks for scheduled native SQL events. [MySQL dump](https://dev.mysql.com/doc/refman/8.4/en/mysqldump.html) |
| MariaDB | Use `mariadb-dump` and `mariadb` from a matching client line. The same InnoDB and event checks apply. Both MySQL-family adapters support TCP and Unix sockets and require a PEM trust bundle for verified TLS. [MariaDB dump](https://mariadb.com/docs/server/clients-and-utilities/backup-restore-and-import-clients/mariadb-dump) |

### Rehearse a binary upgrade

Run the candidate's `upgrade plan --sha256` before changing the installation. It reads the core migration journal, inventories pending embedded SQL and compares compiled module identities/history without applying changes. A completed inspection still requires review and a backup/restore rehearsal. See the [upgrade and deployment procedure](docs/upgrades-and-deployment.md) for the supported matrix, maintenance window and recovery sequence.

The core schema starts from one baseline (000317). No release precedes it, so there is no previous-release rehearsal yet. The rehearsal harness returns once a release that follows the baseline exists. Until then, `upgrade plan` reports a database older than the baseline as blocked, and a fresh installation is the supported path.

To retain a baseline for the following release, keep the exact executable and a small native backup for each database family. Seed two linked language editions, publish both, then save a newer draft in one language. Record the binary and dump hashes, content IDs, public revisions, current drafts and canonical paths. Restore each bundle onto an empty database with the executable that created it. For the next upgrade, run the candidate's `migrate` and `check` on that restored copy and verify the recorded selections before and after a retry. [Native backup and restore](#back-up-and-restore-an-installation)

### Turn built-in modules on and off

A built-in module is a feature area of the Pressprout executable that a site switches on or off. Its module ID is one word, such as `forms`. A compiled module has a dotted ID, such as `library.resource-tools` ([use compiled modules](#use-compiled-modules)). While a built-in module is off, its desk screens and desk API, its public routes, its commands and its background jobs are not there, and its operations leave agent tool lists and integration key scopes. Desk API calls, public routes, `/mcp` and integration-key calls answer 404 `module_disabled`; a command refuses to run. The module's data stays, and turning it on again brings it back.

| Module ID | What it covers | New site | Needs |
| --- | --- | --- | --- |
| `forms` | Public forms, submissions and their notifications | off | |
| `discussion` | Visitor comments, moderation and comment feeds | off | |
| `downloads` | Download packages, grants, quotas, terms and the S3 mirror | off | `--private-files-dir`, `--download-grant-key-file` |
| `analytics` | Site statistics and the 404 monitor | on | |
| `consent` | The consent banner, regional policy and vendor tags | off | |
| `headless-api` | The anonymous public content API, its CORS origins and `/llms.txt` | off | |
| `api-keys` | Personal integration keys | off | |
| `agents` | Remote MCP with OAuth, agent connections, the approval inbox and the editorial MCP bridge | off | module `api-keys`, `--remote-mcp-config-file` |
| `ai-assistant` | Editorial AI text | off | `--ai-text-model` |
| `image-generation` | Local image generation jobs | off | `--ai-image-model-file` |
| `semantic-search` | Vector search for readers; keyword search stays on | off | `--search-vector-dsn-file` |
| `quality` | Content quality findings, assignments and sweeps | off | |
| `import` | WordPress, ACF, feed and upload imports, and WordPress feed compatibility | off | |
| `syndication` | Signed cross-site publication feeds | off | |
| `sso` | OpenID Connect sign-in for the desk | off | `--oidc-config-file` |
| `network` | The multi-site directory and site provisioning | off | |
| `collaboration` | Editing presence, held places and live merge of saves | on | |
| `sections` | Site sections; the page tree stays on | off | |
| `aegrail-gate` | The built-in firewall; without the state file it lets every request through | on | `--aegrail-gate-state` ([Aegrail Gate](docs/aegrail-gate.md)) |

Choose the modules when you create the site. `--modules` takes a comma-separated list of IDs, `all` or `none`; without it a site starts with `analytics` and `collaboration`. Network provisioning takes the same flag.

```sh
pressprout site init --username owner --password-file /private/pressprout-owner.password --modules forms,analytics
```

Change them later in the desk with **Settings › Modules** (needs the settings capability for the whole site), or from a command line that reads the same database:

```sh
pressprout module status
pressprout module enable --module forms
pressprout module disable --module forms
```

Pass `--themes-dir` (or `PRESSPROUT_THEMES_DIR`) so the command can check the active theme. Running instances apply a change within a second.

Three rules apply to a change:

- A module needs its dependencies on. Turning `agents` on needs `api-keys`, and turning `api-keys` off needs `agents` off. The desk answers 409 `module-required`.
- A theme can require a module with `module:<id>` in its `requires` list. While that theme is active, its modules cannot be turned off, and the theme cannot be activated while one is off. [Theme contract](docs/themes-and-modules.md#built-in-modules)
- Turning `agents` off ends every live agent connection for good.

Some modules also need server configuration, listed in the table's last column. A module that is on without it shows **on, needs server configuration** in **Settings › Modules**. The module state and the serve settings are independent: turning a module on does not start anything the server has no settings for. Settings such as `--public-content-api-origin` and `--llms-path` stay on `serve` and apply while their module is on.

A site that existed before built-in modules keeps its behaviour: every module is on except `headless-api` and `sections`, and `analytics` and `consent` follow their saved switches. The analytics collection switch, the consent switch and **Let agents connect** are now the `analytics`, `consent` and `agents` modules. Themes render their own form and comment markup. A theme should test `{{if .Modules.forms}}` or require the module so it shows no form while the module is off.

### Use compiled modules

`github.com/RCooLeR/Pressprout/pkg/host` lets a site build its own Pressprout executable in a separate Go project. Pass each module's registration function to `host.Run`. The resulting CLI, HTTP server and worker share the same module inventory. [Build an executable with your own module](docs/themes-and-modules.md#build-a-custom-executable)

`module list` shows the compiled manifests in dependency order. `module check` validates their APIs, dependency ranges, migration files and handler bindings offline. `module status` reads the database and shows the [built-in modules](#turn-built-in-modules-on-and-off) and the compiled ones, with the installed and compiled versions, whether their fingerprints match, the activation generation and the enabled state. Activation applies to the whole installation.

Take a backup and stop serving instances and workers for a package upgrade. To recover an older bundle, restore it with the matching binary before upgrading. Run the new binary's `migrate` command with a schema-managing account, then run `check` and restart the deployment. Migrations apply in dependency order and record the digest of each step. An interrupted operator run can be retried with the same release. Custom modules without an activation record start disabled. Enable the packages that installation uses.

```sh
go run ./cmd/pressprout migrate
go run ./cmd/pressprout module status
go run ./cmd/pressprout module disable --module library.resource-tools
go run ./cmd/pressprout module enable --module library.resource-tools
```

Disabling a module takes effect on running instances. Its actions become unavailable, its workers stop claiming events and its projection data stays in the database. Re-enabling resumes delivery, including publications made while the module was disabled. The host rejects attempts to disable a dependency required by an enabled module. An older binary cannot complete work for a replaced package. Change a native handler's package version when releasing new code.

On a published resource, sign in as a site-wide administrator and open **Publication → Module actions → Reading time**. The result shows the word count and reading time for the published revision, alongside its audit ID. You can run it while a newer draft or unsaved edits are open. The same panel lists compatible actions from enabled custom modules. Select **Refresh actions** after changing the installation's modules.

To rebuild the sample module's stored estimates, run `module rebuild --consumer library.resource-tools.project --site-id "$PRESSPROUT_SITE_ID"` and pass the returned continuation to `--after` until the run finishes. A matched backup and restore preserves the installed module state and data. [Module registration and migrations](docs/themes-and-modules.md#compiled-module-migrations)

With Resource Tools enabled, the built-in article theme shows how long a resource takes to read. Leave **Reading time (minutes)** empty in the editor to use the worker's estimate. To set it yourself, enter a whole number, save the draft and open its preview. Publish the draft when the new value is ready for readers. Clearing the input restores the automatic estimate for that revision after publication and processing. Each language edition has its own value. [Use the reading time in a custom theme](docs/themes-and-modules.md#example-resource-tools-module)

In the article editor, choose **Add resource summary**, select a resource in the article's language and save. Leave the link text empty to follow the resource's published title. After publication the link follows the resource's current canonical URL on that host. A draft-only target stays hidden until it becomes public. Disabling Resource Tools hides its blocks on the next request and keeps their saved positions and settings. Re-enabling restores eligible links. In **Request diagnostics**, **Module blocks omitted** counts occurrences a sampled render could not show. [Theme and renderer contract](docs/themes-and-modules.md#example-resource-tools-module)

In a custom article template, use `{{renderBlocks .Content.Blocks}}` to render the resource link alongside paragraphs, headings, rich text and approved images. Each block keeps its editor-assigned ID. [Complete resource template](docs/themes-and-modules.md#presentation-data-and-helpers)

### Accept visitor comments

New article editions start with visitor comments closed. In the publishing desk, open **Discussion**, set **Visitor comments** to **Open**, and save the policy. The policy takes effect immediately for that edition if it is public. Two editors saving the same policy must reload after the first save. API clients use the policy's ETag in `If-Match` on `PUT /api/v1/content/{id}/discussion/policy` and refetch after a `412` response. Policy changes leave the draft and published revisions intact.

On the public discussion page, visitors supply a display name and comment in a standard HTML form. Names and comments are limited to 160 and 8,000 UTF-8 bytes respectively. A visitor can reply to an approved comment. Accepted posts redirect to a generic pending confirmation and appear in the **Pending** filter. Approve the post to make it public. Closing a discussion rejects submissions from previously opened forms and leaves approved comments readable. The form sends its fields in the POST body. The confirmation URL contains only `submitted=1`; it contains no name, comment text or submission identifier. Separate frontends can read approved discussion pages and opt in to credential-free comment/reply submission with `--public-discussion-origin`; form and anonymous reader settings do not grant comment write access. [Public discussion contract](docs/public-content-api.md#read-approved-discussion)

Visitors can copy a stable link to an approved comment or subscribe to the edition’s **Discussion RSS feed**. Each feed returns up to the 20 most recent approved entries within the page’s text budget. A comment’s link continues to work after it moves to an older page. Holding or removing the comment withdraws its public link immediately. Closing the discussion preserves its approved history. Withdrawing the article withdraws its feed and every comment link on that host.

#### Subscribe to comments across articles

Open a language's public archive, such as `/_pressprout/uk/archive`. Its **Recent comments** links offer subscriptions for that language and for all languages on the public host. The mixed RSS feed lives at `/_pressprout/discussion/feed.rss`. For a single language use its canonical tag, for example `/_pressprout/discussion/feeds/uk-UA.rss`. Each entry links to the individual comment and follows its article when the slug changes. Approval, withdrawal and visibility changes take effect on the next request to either feed.

Visit `/_pressprout/discussion/recent` to read recent comments without a feed reader. The built-in theme shows each comment's author, article, date and a short excerpt. Its subscription link opens the mixed RSS feed.

To retain subscribers when migrating WordPress, turn on the `import` and `discussion` [built-in modules](#turn-built-in-modules-on-and-off). While both are on, the standard site-wide RSS URLs, including `/comments/feed/` and `/?feed=comments-rss2`, take precedence over existing routes and redirect to the mixed feed with HTTP 308. Check which URLs the source site advertised before turning them on. Custom permalink bases and per-post feed URLs need their own migration mapping. [WordPress feed links](https://developer.wordpress.org/reference/functions/get_feed_link/)

Each site defaults to five accepted posts per client bucket and 120 across the site in a ten-minute window. The counters are shared by all serving instances. Client addresses are mapped into 4,096 buckets with an HMAC key that rotates when a new window starts. IPv6 uses the client's /64 prefix. Different clients can share a bucket. The discussion tables store counts and a window key. Comments and receipts carry no raw IP address. A rate-limited request returns `429` with `Retry-After`.

Inspect and adjust the site's limits with the operator CLI. Pass the `version` returned by `show` as `--expected-version` when saving. A version conflict calls for a fresh read. Edits take effect across the site and preserve current window usage. The client limit accepts 1–255 and the site limit accepts values from the client limit through 100,000.

```sh
pressprout discussion limits show --site-id "$PRESSPROUT_SITE_ID"
pressprout discussion limits set --site-id "$PRESSPROUT_SITE_ID" --expected-version 0 --client 8 --site 180
```

The same limits are under **Settings › Discussion** in the desk. API clients read them with `GET /api/v1/site/discussion` and save with `PUT`, sending the version from the `ETag` in `If-Match`.

Serving uses the direct peer address by default. Behind a reverse proxy, opt in with `pressprout serve --trusted-proxy` and specify the IP address or CIDR of each trusted hop. Configure the edge to replace `X-Forwarded-For` with the observed client address, or have each trusted proxy append its observed peer. The server walks the chain from the right and uses the first address outside the trusted networks. [Storage and recovery](docs/storage.md#database-adapters-and-schema-lifecycle) · [Theme contract](docs/themes-and-modules.md#public-discussion)

### Accept a public form

The example form collects a publication year using the book schema's integer field. With `PRESSPROUT_SITE_ID` set to the demo site, register the book definition and create the form.

```sh
go run ./cmd/pressprout migrate --type-file testdata/resource-type.json
go run ./cmd/pressprout form set --file testdata/public-form.json --expected-version 0
go run ./cmd/pressprout form show --key field-survey
```

Open `http://localhost:8080/_pressprout/forms/field-survey`. The public form accepts only the selected fields from its pinned schema. It writes a private submission and returns a receipt. Operators can list receipt IDs with `form receipts --key field-survey` and read an individual submission with `form submission --key field-survey --id "$SUBMISSION_ID"`. To notify a mailbox, set `notify_from` and `notify_to` in the definition and reapply it with the current form version. The submission and mail intent commit together. Retrying the same submitted form returns its original receipt. Each form accepts 120 distinct submissions per database minute across all serving instances. Separate frontends can read one enabled public form definition and opt in to credential-free submissions with `--public-form-origin`; the anonymous reader origin list stays read-only. [Public form contract](docs/public-content-api.md#read-one-public-form-definition)

With JavaScript available, the receipt appears on the same page and receives keyboard focus. A validation error keeps the fields editable. If a response is lost, **Retry** sends the original submission ID and values. Visitors can also use standard form submission, including when JavaScript is disabled. **Submit another response** opens a fresh form with a new submission ID.

To share a notification between forms, save a private JSON file with `from`, `to` and `subject`. Register it with `pressprout form notification define --key newsdesk --file notification.json --expected-version 0`. Add `"notification_action":{"key":"newsdesk","version":1}` to each form definition, remove any inline notification addresses, and apply each form with its current version. New submissions queue the configured subject, the form title and a receipt ID. Visitor answers stay in the private receipt. Define a new action revision to change the mailbox, then update the forms that should adopt it. Use `pressprout form notification show --key newsdesk --version 1` to inspect an earlier revision.

Run `pressprout form notification list` to find action keys and their latest revision. To continue a page, pass its `next` key to `--after`.

In the publishing desk, open **Contributions** and choose the receipt. Review the visitor’s original answers, enter an article title and slug, then select **Create draft**. This opens the article in the editor. Publication is a separate editorial action. If the connection drops, repeat the request or reopen the receipt and choose **Open article**. Both lead to the original article, including any subsequent edits.

Admins and editors can review submissions within their language grants. A custom role needs the `forms` capability for review, plus `content` to create a draft. [Contribution forms](docs/publishing.md#contribution-forms)

### Publish content from the command line

Run these commands with trusted local operator access and the database configuration above. The example uses the demo's resource type, site and host. Save each example to the named JSON file. Use a fresh content UUID and route if repeating the sequence.

Save `create.json` and run `go run ./cmd/pressprout content create --file create.json`. The receipt reports revision 1 and version 1.

```json
{
  "site_id": "019ac000-0000-7000-8000-000000000001",
  "type_id": "019ac000-0000-7000-8000-000000000002",
  "content_id": "019ac000-0000-7000-8000-000000000009",
  "owner_id": "019ac000-0000-7000-8000-000000000003",
  "editor_id": "019ac000-0000-7000-8000-000000000003",
  "locale": "en",
  "title": "Trail notebook",
  "slug": "trail-notebook",
  "body": [{"type": "paragraph", "text": "Notes from the trail."}]
}
```

Save `save.json` and run `go run ./cmd/pressprout content save --file save.json`. A save supplies a complete new draft and returns revision 2 and version 2.

```json
{
  "type_id": "019ac000-0000-7000-8000-000000000002",
  "content_id": "019ac000-0000-7000-8000-000000000009",
  "editor_id": "019ac000-0000-7000-8000-000000000003",
  "expected_version": 1,
  "title": "Trail notebook",
  "slug": "trail-notebook",
  "body": [
    {"type": "heading", "text": "First walk"},
    {"type": "paragraph", "text": "The east trail reopened this week."}
  ]
}
```

Add `--layout brief` to either draft command to assign the named layout. The flag takes precedence over the JSON `layout_key` field. Leave out both on a save to keep the current draft layout, or use `--layout=` to clear the assignment. The CLI accepts a valid key before a theme declares it so operators can stage drafts before activation. The saved choice applies to the published page only when that revision is published.

To publish later, save the intended revision, enter its public path and open **Schedule publication**. Enter the time in the browser's displayed time zone. If the clock moves back and that minute occurs twice, choose an occurrence by its UTC offset. The saved schedule shows the revision and offset so you can verify both before closing the desk.

Publishers can use **Move to Trash** to withdraw an article and cancel its pending schedule. **Restore as draft** in Trash returns the saved article and its history to the desk. Trusted operators can perform the same transitions with `content trash --file change.json` and `content restore-trash --file change.json`. Supply `site_id`, `content_id`, `actor_id` and `expected_version`. Use the new version from the trash receipt when restoring.

Accounts with the site-wide `publish` and `settings` capabilities can also choose **Delete permanently** in Trash, for one article or as a bulk action. The confirmation names every article and its language. Deleting removes the article with all its revisions, comments, reviews, schedules and redirects, removes menu items that link to it (their child items move up), and revokes download packages pinned to it. A purge record keeps only that the article existed: its ID, type, language, owner, the operator, counts and times, never its title or text. A reusable section that another article still embeds cannot be deleted. From the CLI, run `content purge --file purge.json` with `site_id`, `content_id`, `actor_id` and the `expected_version` from the trash receipt; the API is `DELETE /api/v1/content/{id}` with `If-Match`. The deleted article's media files stay until a [media prune](#prune-unused-media-files).

Save `publish.json` and run `go run ./cmd/pressprout content publish --file publish.json`. This publishes revision 2 at `http://localhost:8080/en/resources/trail-notebook` and advances the version to 3. To publish immediately after creation, use revision 1 and expected version 1.

```json
{
  "site_id": "019ac000-0000-7000-8000-000000000001",
  "content_id": "019ac000-0000-7000-8000-000000000009",
  "actor_id": "019ac000-0000-7000-8000-000000000003",
  "expected_version": 2,
  "host_id": "019ac000-0000-7000-8000-000000000004",
  "revision": 2,
  "path": "/en/resources/trail-notebook",
  "visibility": "public"
}
```

Inspect the current version, draft revision and publication details with `content status`. Save, publish and unpublish require the current version. If a write reports a conflict, inspect the current state and review your change before retrying.

```sh
go run ./cmd/pressprout content status --site-id 019ac000-0000-7000-8000-000000000001 --content-id 019ac000-0000-7000-8000-000000000009
```

Save `unpublish.json` and run `go run ./cmd/pressprout content unpublish --file unpublish.json`. In this sequence the receipt reports version 4 and the route returns 404. The saved revisions are still available for future publication.

```json
{
  "site_id": "019ac000-0000-7000-8000-000000000001",
  "content_id": "019ac000-0000-7000-8000-000000000009",
  "actor_id": "019ac000-0000-7000-8000-000000000003",
  "expected_version": 3
}
```

Register additional types with `go run ./cmd/pressprout migrate --type-file testdata/resource-type.json`. Keep type and field IDs stable across retries. The example marks its year as filterable. [Example definition](testdata/resource-type.json)

### Use a local theme

Create `my-theme/templates/single-resource.html` with the following template. Restart the example server with `--theme-dir my-theme` appended to its command. You can also set `PRESSPROUT_THEME_DIR`. Use a theme whose author you trust because the template controls the HTML delivered to visitors.

```html
<!doctype html>
<html lang="{{.Locale}}">
<meta charset="utf-8">
<title>{{.Content.Title}}</title>
<link rel="canonical" href="{{.CanonicalURL}}">
<main>
  <h1>{{.Content.Title}}</h1>
  {{range .Content.Blocks}}
    {{if eq .Type "heading"}}<h2>{{.Text}}</h2>{{else}}<p>{{.Text}}</p>{{end}}
  {{end}}
</main>
</html>
```

The fixed development theme loads at startup. To offer a layout, add `"layouts": {"brief": "Brief"}` to `my-theme/theme.json` and create `my-theme/templates/layout-brief.html`. For an article, the renderer tries its assigned, declared layout, then `templates/content-<content-uuid>.html`, `templates/single-<type-key>.html`, `templates/single.html`, `templates/index.html` and the built-in layout. Templates receive the page locale, canonical URL, rendered head and selected content revision. Authors can use native headings, paragraphs and rich text. An opted-in field is available as `{{with index .Content.Fields "subtitle"}}{{.Value}}{{end}}`. Its retained schema and current schema both control disclosure. Share markup between entries using `{{template "partials/article.html" .}}`. The [shared-content example](themes/shared-content) includes a parent release, reusable article markup and separate resource and book entries. [Theme contract](docs/themes-and-modules.md)

## Implemented storage contracts

- Embedded core migrations, a read-only readiness check, and transactional type registration. A fresh database receives the whole core schema from one baseline migration.
- Immutable article revisions with a versioned JSON field document, pinned definitions, and optimistic draft writes. Only fields marked `filterable` and their structural ancestors become typed rows on publication. Drafts never update this public index.
- Transactional publication and withdrawal, canonical routes, redirects, visibility and dependency generations. The worker records publication events in a per-site journal and uses leases and bounded retries for each registered consumer. Use `outbox status` and `outbox replay` to inspect and recover a failed delivery.
- A keyset-paginated public archive. One additional query loads bodies across all types on the page. Typed filters support nested predicates, same-row matching and quantifiers. The storage API checks public eligibility and expects the caller to authorize editorial commands.

The core migrations are described in [Storage and index layout](docs/storage.md).

### Manage content types and field groups in the desk

Operators find everything under **Content types** in the admin menu. **All types** lists each registered type with its key, field count, menu section, editor boxes and public archive address. Open a type to set its plural, menu, "all items" and "add new" labels, a description, whether it has its own admin menu section (with a position and icon) and which editor boxes it supports. Each type shown in the menu gets a section like WordPress post types, with its own list (`/admin/articles?type=<key>`) and **Add new**. The registered label, namespace and key stay fixed because themes and the archive address use them. **Add new type** registers a label, namespace and key and opens the new type's fields.

A content type's fields can be split into **field groups**, each its own box on the edit screen like ACF field groups: the builder's **Field groups** box adds groups and sets each one's title, position (**High (after title)**, **Normal (after content)** or **Side**), order, style (**Standard (box)** or **Seamless (no box)**), label placement (labels above or beside their fields), whether it starts collapsed, and a note for other administrators. A top-level field picks its group under **Presentation**; fields without one go to the first group. Every field can carry **Instructions**, help text shown under it in the editor. Unchecking **Body editor** in a type's editor boxes hides the body editor for that type and saves articles with an empty body (earlier revisions keep theirs). Each account's box order, collapsed and hidden boxes are kept per content type on the server, with the classic or block editor it last chose per article, so they follow the account to another browser.

**Field groups** lists every group of fields with its location: a content type's fields, an options page, the terms of categories or tags, or user profiles. The builder shows the fields as a table of order, label, name and type. Rows start closed: select a label, or **Expand all fields**, to open a field's settings in tabs:

- **General**: the field type, label, name, instructions, choices, sub-fields, layouts, default values and translation policy. A new field's name follows its label until you edit it.
- **Validation**: required, lengths, ranges and row limits.
- **Presentation**: the field's width, placeholder, prepend and append text, editor tab, field group and parent. Choices show as a select, radio buttons or a button group. True / False can show as a switch with its own on and off text. Repeater rows show as blocks, a table or labelled rows, and the add button can take its own label. Fields share a row while their widths add up to 100%.
- **Conditional logic**: **Show this field only when**.

**Browse fields** picks the type from cards grouped as Basic, Content, Choice, Relational, Pickers, Layout and Advanced. Range, Email, URL, Radio buttons, Button group, Link, Time picker and Message join Text, Select, Gallery, Repeater, Flexible content and the rest of the ACF catalogue. A Message field shows text to editors and stores no value. A saved field keeps how its values are stored, and a saved range can only grow. Drag a row by its handle, or press Alt+Up or Alt+Down on the handle, to reorder it. **Duplicate**, **Move** and **Delete** sit under the label. Repeaters, groups and flexible content layouts hold sub-fields in their own tables. Each layout can carry a drawing and a description for the editor's module picker, and its own row limits. **Clone fields** copies fields from another group under new identities. **Add tab** adds a Tab row with a new field under it, and **Move** › **Start a tab here** starts one at an existing field. As with ACF's Tab field, a Tab row names the tab for the fields after it, up to the next Tab row. Its label and its top or left placement can be edited in the row. **Remove tab** moves its fields into the tab before it.

In the article editor every field shows its input at once, empty until you type or choose something; an optional field that you empty again has no value, so the theme shows nothing for it. The **×** at the end of a field's name clears it. Image and file fields are tiles with a thumbnail, **Choose image** or **Replace image**, and **×**; on a wide screen several share a line. A group shows its fields in a panel, and fields share a line when their widths add up to 100%. Repeater rows and flexible content modules open and close, and up to three rows start open. A closed row is named by its summary field or else its first text, not by its number. A repeater of up to three simple fields (text, numbers, choices), such as paragraphs or a label and an address, shows each row as one table line under the column titles unless its author chose another row layout. Rows sort by their drag handle or with Alt+Up and Alt+Down, and can be duplicated and removed. **Expand all** and **Collapse all** act on the whole list. **Add module** opens a picker of the layouts with their drawings, and the **+** between two rows adds a row at that position. A required field in a closed row opens its row when you save. A new row, module or article starts with the default values of its fields.

**Design of blocks and modules.** When the active theme declares a [design scale](docs/themes-and-modules.md#design-scale) (the bundled Starter does for blocks from 1.3.0), each flexible content module, and each row of a repeater drawn as blocks, has **Content** and **Design** tabs, and the block settings (the **Block** tab of the sidebar) have **Settings** and **Design** tabs. **Design** offers what the theme supports for that layout, repeater or for blocks: a background colour and text colours from the theme palette (swatches), text sizes and weights, padding and margin in a box model, width and text and vertical alignment as icon buttons, and an anchor (`#pricing`). With a breakpoint, **Desktop** and **Phone** switch the spacing, text sizes and text alignment for phones; a phone value follows the desktop one until you set it. A closed module shows a summary of its design beside its title. The settings are saved with the draft and published with its revision; a theme without a scale shows neither the tabs nor any change on its pages.

Fields on options pages, terms and profiles stay private: no references, public or filterable fields or translation policies. **Import and export** transfers content type schemas and downloads or imports the other field groups as JSON that keeps field identities. [Type settings storage](docs/storage.md#content-type-settings-and-field-group-definitions)

### Choose permalinks and type archives

**Settings › Permalinks** lists each content type with three rows, which also appear in the type's own settings under **Content types**:

- **Permalink template** suggests where new articles are published, for example `/{locale}/{base}/{slug}` or `/{locale}/{year}/{month}/{slug}`. `{locale}` is the language prefix: it is left out in the host's default language (`/books/moby-dick`) and is the language's tag in the others (`/uk/books/moby-dick`). `{base}` is the archive slug, or the type's key without one; `{year}`, `{month}` and `{day}` use the site's time zone. The editor's Publish box offers the suggestion beside the path, and an import can publish at it. A suggestion never moves a published article: choosing it and publishing is an ordinary move, which keeps a 308 redirect from the old path.
- **Archive** turns the type's public archive page on or off. Without an archive its addresses answer "page not found", and articles keep their paths.
- **Archive slug** moves the archive from `/_pressprout/{locale}/archive/{namespace}/{key}` to `/{slug}` in the default language and `/{locale}/{slug}` in the others, for example `/books` and `/uk/books`. The fixed address and every former slug redirect (308) to the current one. A slug cannot take an address an article uses in any language, and an article cannot be published at an archive's address.

Turning an archive off or changing its slug refreshes cached pages and listings at once. **Settings › Permalinks** also lets you set clean URL bases for category archives (`/{category_base}/{slug}`), tag archives (`/{tag_base}/{slug}`), site search (`/{search_base}`), and RSS/Atom feeds (`/{feed_base}.rss` / `.atom`), with 308 redirects from the legacy `/_pressprout/...` paths (`GET/PUT /api/v1/settings/permalinks`). Type archive settings remain part of `PUT /api/v1/types/{id}/settings` (`path_template`, `archive_disabled`, `archive_slug`).

### Manage runtime operations, GeoIP, and consent services in the desk

Non-secret runtime settings live in the publishing desk rather than container environment variables:

- **Settings › Operations** (`GET/PUT /api/v1/settings/operations`) configures trusted reverse-proxy networks (`private`, `docker`, or CIDRs), client IP header (`X-Forwarded-For`, `X-Real-IP`, `CF-Connecting-IP`), Google News publication name, search/content fallback languages, request trace sampling/retention, and `.tar.gz` backup downloads — all applied live without restarting the server.
- **Security › Status** includes **MaxMind GeoIP geolocation** (`GET/PUT /api/v1/security/geoip`), which checks MaxMind every 6 hours via `HEAD` (`Last-Modified`), verifies SHA-256 checksums, and hot-reloads the local MMDB file. The MaxMind license key is stored only in a private `0600` file (`PRESSPROUT_MAXMIND_LICENSE_KEY_FILE` or a write-only file under `PRESSPROUT_PRIVATE_FILES_DIR/geoip/`).
- **Analytics › Consent** provides a visual **Services** catalog wizard for Google Analytics 4, Google Tag Manager (with a GA4-through-GTM vs direct selector), Microsoft Clarity, Google Ads, Microsoft UET, Meta Pixel, TikTok Pixel, LinkedIn Insight, YouTube, and Google Maps, alongside live light/dark/phone banner preview and consent receipt logs.
- **Tools › Backups** triggers, lists, downloads (when enabled), and deletes verified site backup bundles from the desk or over Remote MCP (`list_backups`, `create_backup`, `get_backup_job`).

### Update a content type

Fields have no permissions of their own: an account that can edit an article's content edits all of its fields, and one that can edit SEO edits all of its SEO fields. Nobody else changes SEO fields: the article's SEO box is read-only for an account without SEO, and a draft save that changes them, or a new draft that sets them, is refused with HTTP 403 `seo-fields`, as it is for a personal key without `seo`. Imported ACF and ACF Extended field permissions are reported as presentation that was not transferred.

Inspect the registered definition and its version. This example uses the IDs in the book fixture.

```sh
go run ./cmd/pressprout schema show --site-id 019ac000-0000-7000-8000-000000000001 --type-id 019ac000-0000-7000-8000-000000000007
```

Save the `definition` object from the output as `book-v2.json`. For example, rename the field key from `publication_year` to `release_year`, keeping its ID. Apply the complete definition with the version you inspected.

```sh
go run ./cmd/pressprout schema update --type-file book-v2.json --expected-version 1
```

An update can rename or reorder fields, add optional fields, and turn filtering on or off. A new draft pins the active version. An existing revision keeps the schema and field IDs under which it was saved. A type change, field removal or required-field conversion needs a separate data migration.

While a filter is being enabled, the previous policy stays available to readers. The updater indexes current public revisions in batches and switches the active version after the index is ready. Disabling a filter removes it from new queries at activation and then cleans up its rows. Stop and restart the command with the same file and expected version to resume. `schema show` reports the active definition and any pending update. A conflicting edit returns an error.

For a filterable price, pass an exact amount and its currency together, for example `storage.PriceFilterValue{Amount: "100.00", Currency: "USD"}`. All six comparison operators apply within that currency. In a repeated offer, wrap the price and other conditions in `sameRow` to require a single matching offer.

The logical snapshot limit is 8 MiB. Escaping and field identifiers can make its serialized form larger. On MySQL and MariaDB, allow at least 64 MiB for `max_allowed_packet` and the driver's `maxAllowedPacket` to accept the full supported input range.

### Transfer a content type between installations

Export the active definition using the source database configuration. The file contains one content type and its ordered field definitions, including their IDs, layout rules, conditions and editor defaults. The publishing desk's **Export active schema** downloads the same format. With `--output`, the CLI creates a new file. Omit it to write JSON to stdout.

```sh
pressprout --engine postgres --dsn-file source.dsn schema export \
  --site-id "$SOURCE_SITE" --type-id "$TYPE_ID" --output book-schema.json
pressprout --engine mysql --dsn-file destination.dsn schema import \
  --site-id "$DEST_SITE" --file book-schema.json --preview
```

A preview reports `create`, `update`, `unchanged` or `conflict`. Review the conflict codes and any affected field IDs. To apply, replace `--preview` with `--expected-version 0` for a new type or use the destination's reported `current_version` for an existing type. A successful apply returns `active_version`. A stale or incompatible apply returns a JSON receipt on stdout and a nonzero exit status. After an interruption, preview the same file again and use the current destination version to resume.

By default the destination keeps the exported type ID. To select a different ID, supply the same `--target-type-id` on preview and apply. Field IDs stay stable, including parent links and conditional controllers. References in existing revisions keep their original schema. Transferring the articles, revisions or uploaded files is a separate content migration.

The [storage specification](docs/storage.md) describes the data model. The [roadmap](docs/roadmap.md) defines the remaining release exercises, including module development, WordPress import and operational recovery.

## Verify and measure

```sh
go test ./...
go vet ./...
```

The default suite covers engine-independent behavior. To exercise actual SQL, run the following commands from the repository root with PowerShell 7, Docker and the running devhelper stack. The script builds the test binaries in that stack's `dev` container and runs each database as a service of the fixed `pressprout-engines` Compose stack ([scripts/test-engines.compose.yaml](scripts/test-engines.compose.yaml)): network-isolated, with its data on tmpfs, one server at a time. Each database and its test binaries share that server's container. The script generates a throwaway credential and database name, exercises concurrency and failure recovery, dumps the fixture, restores it into a second database and verifies the restored data. It removes the stack with `down -v --rmi local` when it ends, also after a failure or Ctrl+C. Only one run uses the stack at a time; a run killed before it could clean up is cleared by the next one.

```powershell
pwsh -File scripts/test-storage.ps1
pwsh -File scripts/test-storage.ps1 -Line current
pwsh -File scripts/test-storage.ps1 -AccountRecoveryOnly
pwsh -File scripts/test-storage.ps1 -ThemeExamplesOnly -Engine postgres -Line floor
pwsh -File scripts/test-storage.ps1 -Engine postgres -RestoredOnly
pwsh -File scripts/test-storage.ps1 -Engine postgres -ScaleTypes 5 -ScaleItems 100000
pwsh -File scripts/test-storage.ps1 -Engine postgres -ScaleTypes 100 -ScaleItems 100000
```

The floor matrix is PostgreSQL 17, MySQL 8.4 and MariaDB 11.4. The second matrix targets PostgreSQL 19, MySQL 9.7 and MariaDB 12.3. Each contract run reports the server version actually used.

The [frontend theme examples](examples/themes/README.md) have a focused native publication contract for language links, unpublished corrections, canonical moves, withdrawal and Arabic RTL. Their individual browser suites exercise each framework's enhancement.

To use the distributed executable for the worker restart contract, add `-CandidateReleaseBinary /path/to/pressprout-linux-amd64` to each functional run. Use a static Linux build with `CGO_ENABLED=0` and the Docker server's architecture. The test verifies and reports the staged executable's SHA-256 before each worker launch. The remaining contracts build from the checkout.

```powershell
pwsh -File scripts/test-storage.ps1 -Line floor -CandidateReleaseBinary /path/to/pressprout-linux-amd64
pwsh -File scripts/test-storage.ps1 -Line current -CandidateReleaseBinary /path/to/pressprout-linux-amd64
```

To exercise the publishing desk in Chrome, point the browser harness at the same executable and choose an artifact directory outside the checkout. It verifies the executable's SHA-256 inside the disposable PostgreSQL 17 container before starting the services. Install the admin test dependencies with `npm ci --prefix admin` first.

```sh
pwsh -File scripts/test-admin.ps1 -BrowserChannel chrome -ArtifactDir /path/to/test-results -CandidateReleaseBinary /path/to/pressprout-linux-amd64
```

`-TestNamePattern` selects named cases from `admin/test/editorial.mjs`. The default fixture uses the layout demo theme. To exercise the bundled theme's breadcrumbs, add `-BuiltinTheme -TestNamePattern '^built-in breadcrumbs'`.

Use `-InstalledScenario first-site`, `reading`, `posts-page` or `syndication` to start with a new installation for that scenario. The first-site case publishes an English Post and a Ukrainian Page, stops the web service, repeats `site init` with a different password and verifies the original operator and both publications after restart. Each invocation records its TAP results under the artifact directory.

`-RestoredOnly` creates an isolated database, seeds the fixture and runs the native dump, restore and restored-site contracts. Use it to exercise recovery with the current binaries independently of the upgrade and feature suites.

The scale fixture measures detail reads, numeric filters and archives with body hydration over 5 or 100 types. Every seeded publication has a canonical route and public queries check ownership for the selected host. It times the article cache gate separately from resolving a menu with up to 100 distinct public article links. It measures 100 successful draft saves and publications for a 500-row repeater in each mode and reports the median, p95, p99 and maximum. Enabling its child filter produces 1,000 public index rows. A schema change disables and re-enables a nested filter on one populated type. Timings include database commit. Native restore checks cover the retained v1 revisions, the v3 filter, public index, menu order and links, routes and publication events.

For a separate MySQL diagnostic run, add `-ProfileMySQLWrites` to the scale command. When Performance Schema supplies the counters, the test reports server time spent on field writes, statement preparation and commits. It reads those counters outside each timed publication. Use an ordinary scale run for the release latency comparison.

On the release reference machine, add `-EnforceWriteBudgets` to each unprofiled scale run. Both display-only and indexed repeaters must save below 500 ms and publish below 250 ms at p95. A missed budget fails the corresponding storage test.
