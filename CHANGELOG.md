# Changelog

All notable changes to Pressprout are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### License
- Adopted the **MIT License** (`LICENSE`) across the repository.

### Security & Access Control
- **Atomic session, credential, and access proofs**: Every state-changing Desk, personal-key, and Remote MCP write verifies its active credential, effective access, and restore epoch inside the write transaction before commit.
- **Smart grant revocation & blast-radius previews**: Narrowing or removing any active user grant immediately revokes active browser sessions, personal integration keys (`ppk1_`), and Remote MCP agent connections (with an optional force-revoke toggle); strictly additive or widening grant edits preserve active credentials while bumping the access generation. **Edit user** and **Garden users** show live counts of active sessions, keys, and agent connections before saving.
- **Garden Admin Desk wiring**: Built-in `garden_admin` now removes whole-site-only `themes` and `analytics` capabilities and wires directly to garden-scoped **Garden users**, **Reading settings**, **Languages**, **Site options**, and **Redirects** in Desk.
- **Multi-grant access & built-in roles**: Accounts now support multiple scoped grants (`site_user_grants` across gardens, languages, content types, and optional expiry), replacing single legacy role columns. Added built-in `Viewer`, `Author`, `Reviewer`, and `Garden Admin` (`garden_admin`) roles alongside `Administrator`, `Editor`, `Publisher`, and `Translator` across 20 capabilities (`view`, `own_content`, `review`, `trash` added).
- **Enterprise OIDC group mapping & verified-domain JIT linking**: Opt-in `group_mapping` block in `--oidc-config-file` supports mapping upstream group claims (`groups_claim` via ID token or `UserInfo`) to Pressprout roles and verified-domain (`email_verified: true`) just-in-time account provisioning while keeping explicit-link-only behavior as the default.
- **HTTP security headers & CSP**: Public responses emit configurable Content-Security-Policy and baseline security headers (`X-Content-Type-Options`, `Referrer-Policy`, `Permissions-Policy`, HSTS on HTTPS).
- **Restore lockout notice for agents**: `pressprout restore`, `restore finish`, server startup logs, `/api/v1/session`, and operational docs explicitly report that Remote MCP and previously connected agents are disabled after a database restore until re-enabled.
- **Personal keys limited to their own capabilities**: Inside an operation, a personal key now has its own capabilities and language, as an agent connection has, and no longer those of its owner. See the upgrade notes for the calls that this refuses.
- **Categories and tags by garden**: An unrestricted `taxonomy` grant for a garden may manage the categories and tags of that garden, in Desk, with a key and as an agent. Before, only a site-wide grant could. The MCP tool `createTaxonomyTerm` takes `garden_id`.
- **Smaller rights for agents and keys**: People who may only view drafts, or edit only their own articles, can connect an agent or make a key with the `content` area. It gets exactly that right. Connections and keys of people who also hold a view-only grant can now read what their owner may view with it; look at this before the update if an agent must not.
- **Review comments**: Everybody who may read a draft may comment on its review. Decisions need the same rights as before.
- **Translations by editors of some languages**: An editor whose rights cover only some languages can start a translation into them in Desk. The server already allowed it. `GET /api/v1/content/{id}/translations` and `listTranslations` name these languages in `translatable_locales`.
- **Downloads by garden**: A download package belongs to a garden. An unrestricted `downloads` grant for a garden manages the packages, grants, statistics and log there, in Desk and as an agent; before, only a site-wide grant did, for the whole site. Existing packages get the garden of their article, or the main garden. Nobody loses a right and no address changes. A new package or version takes only files of its garden or files shared with all gardens.
- **Delegated module admin access**: Modules may declare an optional `admin_capability` in `module.json` (defaulting to `settings`) so non-admin roles with that capability can access that module's admin catalog, aggregates, and management commands.

### Added
- **Desk human-usability & publishing ergonomics**:
  - **Media workflow**: Desk image uploads auto-share (`editorial=true`) and auto-prepare `featured` + `inline` public renditions (`?ready=1`) unless **Keep private** is checked; unified **Allow on public pages** toggle (`PUT /api/v1/media/versions/{id}/public-image`), scoped-uploader preparation on own unused uploads, and substring + alt/caption/description search (`q=`).
  - **Editor & bulk publishing**: Live auto-slug and auto-path sync while typing new titles, inline password input when publishing as Private, one-click **Save & publish** and **Save & preview**, **Duplicate** article action (`POST /api/v1/content/{id}/duplicate`), **View live page** + **Copy link** on publish, **Parent page** selector synced with the Page Tree, and bulk **Add/Remove category** in the article library.
  - **Streamlined Settings, Themes, Redirects & AI navigation**: Dedicated **Settings › Languages** screen; Writing and Maintenance mode folded into **Settings › General** (`settings/writing` preserved as a route alias); Google News publication name moved to **SEO › Settings**; **External & custom redirects** tab and garden selector in **SEO › Redirects**; removed duplicate 404 sidebar item; one-click **Save & publish** and top switcher in Theme **Customize** and **Site design**; legacy **Article-share clients** folded as a tab inside **Connected agents**; saved-menu selector and **Manage gardens…** switcher option in **Gardens (Sub-sites)**.
  - **Schema builder, Site Options & site-timezone unification**: Single-step guided **Delete field** (auto-retires, unexposes, and deletes in one confirmation), editable content type **Singular label** (`singular_label`), checkbox picker for article-reference `target_types`, inline **Add options page** + **Edit fields** inside **Settings › Site options**, human-readable shared-edition labels, human-friendly download limit messages, and unified site-timezone inputs across **Scheduling**, **Quick edit**, and **Downloads**.
- **Configurable Site Limits (`Settings › Limits`)**: Added a dedicated, tabbed **Settings › Limits** screen (`GET/PUT /api/v1/settings/limits`, schema `490`–`493`) with live cross-process sync and restore verification so operators can adjust upload sizes, image megapixels/edge/quality, block and body caps, menu items/depth, page-tree nodes/depth (up to 20 levels), site locales (up to 100), archive/feed/public-API page sizes (up to 500/250), MCP concurrency/timeout/chunk budgets, agent connection lifetime (up to 365 days), session/lockout windows, and cache/retention budgets without recompiling.
- **Pages printed by the site's own code**: A custom host can print its public pages, password pages and previews with its own Go code and answer addresses of its own, inside the web server (`host.RunWithHooks`, `pkg/host/pages`). Pressprout keeps deciding what is published and who may see it. `Site.ContentVersion` tells the site's code about every publication, so its lists are current with the next request. Sites without hooks change nothing.
- **Campaigns by agents**: `propose_campaign` lets an agent propose that up to 200 pages go live together. A person decides once, in the approval inbox. `get_campaign` and `list_campaigns` report the result. Desk can carry out a campaign at once; before, it could only schedule one.
- **A short tool list for agents**: `/mcp?profile=start` lists the 17 most used tools and finds all others on request (`find_tools`, `use_read_tool`, `use_write_tool`). **AI & Agents › Agent settings** shows this address for new connections. `/mcp` and existing connections keep the full list.
- **Fields needed to publish**: A field can ask for a value at publication while drafts save without it (`required_to_publish`). Unlike a required field, it can be added to a type that already has articles. Live pages stay as they are. The article list can show the articles without a value (`without_field`).
- **Delete fields**: A retired field that pages, filters, search and forms no longer use can be deleted from its content type. Articles lose it with their next version, earlier versions keep its values, and its identifier is never used again. A program that still sends such a value gets no error; the answer names the field in `dropped_field_ids`.
- **Turn a section into a garden**: A garden can take over the address of the section whose pages moved into it, and their old addresses go with it. Before, the redirects that the move leaves behind blocked that address. **Move to garden** can leave out the start of the address. A refused address now lists everything in its way, including redirect rules to other sites, which a new garden silently hid before.
- **Redirects into another garden**: A redirect rule can name the garden of its target (`target_garden_id`) and follows that garden to a new address.
- **Pictures that visitors would miss**: Desk asks before an article goes live with pictures whose public copies are not prepared, and prepares them on request. Publications, schedules and agents' requests name every such picture in the text, in galleries and as cover (`unprepared_pictures`, `content-pictures-not-prepared`); before, only a schedule warned, and only about the cover.
- **Gardens (multi-section & multi-host architecture)**:
  - Unified public address policy with site-wide trailing slash (default ON, 308 redirects) and language-prefix rules.
  - Hierarchical Gardens (`gardens`, sub-path and separate-host topologies), per-garden taxonomies, menus, navigation locations, site sections, page trees, theme/token look inheritance, media scoping (`all_gardens = FALSE` default for existing uploads), forms, and WordPress import routing.
  - Cross-garden content moves (requiring source + target `publish` permission for live moves) and full **Copy garden** (`POST /api/v1/gardens/{id}/copy`) cloning structure, taxonomies, menus, options, and content with rewritten internal links and Desk UI.
  - Shared fields (`EveryLanguage`) enforced immediately across translations.
- **HTTP compression**: Automatic `gzip` response compression middleware for public HTML, JSON, CSS, JS, XML, and SVG responses.
- **3-state field visibility**: Fields support `private`, `theme_only`, and `public_api` visibility modes for fine-grained control between Go templates and headless JSON APIs/feeds.
- **Theme queries & encrypted gated links**: Added `.Query` helpers for server-rendered themes and encrypted signed tickets for gated downloads.
- **Redirects, cross-language fallbacks & WebP renditions**:
  - External, prefix, and fragment redirect rules (`000389`–`000390`).
  - Cross-language reference and navigation menu fallback (`fallback_default_locale`) to the default language edition.
  - Lossless-alpha WebP image renditions and `xlarge` 2560px responsive variants (`000391`–`000392`).
- **Desk editor, search, schema & preview enhancements**:
  - Plain `integer` and `decimal` numeric bounds (`min_value` / `max_value`).
  - Article reference `target_types` restrictions enforced server-side and in Desk pickers.
  - Desk draft custom-field search indexed separately from public search so private fields never leak publicly.
  - Human-readable custom-field revision diffs in Desk history.
  - Preview unpublished-link notice banner (redacting unreadable titles) and opt-in `preview_scripts` for installed theme scripts in editor previews.
  - **Retired fields**: Content type fields can be marked `retired` to hide them from new edit forms and AI schema summaries and waive required checks while preserving historical revision values.
- **Menus, translations, paths & publication dates**:
  - Increased menu capacity from 100 to **300 entries** and added optional `?query` parameters on article and term menu links.
  - Public menu exposure by key (`public_api`, `GET /_pressprout/api/v1/navigation?menu=<key>`).
  - **Menu history & restore**: Browse and restore prior saved menu snapshots from `navigation_menu_audit` via API and Desk UI.
  - **Translation group moves** (`PUT /api/v1/content/{id}/translation-group`), translation seeding (featured image & locale-matched terms), and Unicode-aware slug suggestion across Latin, Cyrillic, CJK, and Arabic scripts.
  - **Atomic recursive path prefix rename** (`POST /api/v1/routes/rename-prefix/preview` and `/rename-prefix`) with Desk inline prompt when changing a parent path.
  - Optional historical `first_published_at` on first publication via API.
- **Transactional large campaigns**: Raised `MaxCampaignMembers` to **200** and added atomic single-transaction `POST /api/v1/editorial-campaigns/{id}/launch` and `/withdraw` endpoints so every member succeeds or rolls back together.
- **Import, SEO & media fidelity**:
  - Per-page social card image override (`seo.image_version_id`) taking precedence over featured image for `og:image`/`twitter:image`, mapped automatically from Yoast (`opengraph-image-id`, `twitter-image-id`) and Rank Math (`facebook_image_id`, `twitter_image_id`) during WordPress import.
  - Preserved WordPress `modified_at` (`wp:post_modified_gmt`) timestamps on published imports.
  - Raised SVG sanitizer per-attribute cap from 64 KiB to 256 KiB for complex vector paths while preserving the 2 MiB file cap and strict allowlist sanitization.
  - Actionable PostgreSQL `pg_dump` / `pg_restore` major-version mismatch diagnostics with credential redaction.
- **Short answers for AI agents**: `listArticles`, `get_article`, `save_article`, `typeSchema` and `get_page_tree` answer agent connections in compact forms, with short IDs for values, blocks and fields, and lists state what all rows share only once (`every_item`). Personal keys keep the complete forms; `view: "full"` returns them to agents. See [Agents get short answers](docs/remote-mcp.md).
- **AI media, schema & validation improvements**: Structured AI schema summaries, media metadata helpers, and input validation hardening.

### Fixed
- A schedule at an address that belongs to another garden is refused at once, as a publication is. If a garden takes the address after planning, the due schedule fails with `route_conflict`; before, the page counted as published and visitors got 404.
- Refused requests say what stands in the way: `reason`, and `field_key` for an address or for categories and tags. This covers addresses of other pages and gardens, terms of another garden, unknown blocks and SEO fields, and changes of a content type, which name the field. Before, the answer was "The submitted content is invalid." or "The requested change conflicts with the current state."
- An agent's request to unpublish, trash, cancel a schedule, or change a content type or the site design is checked when it is made, as requests to publish are. Before, only the person who approved it met the error.
- Fixed 24 defects across editorial heading anchor IDs (`ValidDesignAnchor`), bulk status reporting with opt-in `"Publish unpublished changes"`, schema validation, media renditions, navigation, localization, search, caching, and documentation accuracy.
- On MySQL and MariaDB, `pressprout migrate` can be repeated after a process stopped between a finished migration step and its journal entry.
- On MySQL 9.7, articles with an address of more than 35 bytes can be taken offline and put in the trash.
- Saving an article in Desk keeps its excerpt, SEO fields and row design when its content type has no block editor. Earlier saves removed them; the revision before such a save still has them and can be restored under **Revision history**.
- In Desk, a page outside the main garden gets the categories, tags, reusable sections, files and languages of its own garden. New terms and uploads from the editor go into that garden, and a translation keeps all terms that its language has. **Add tag** for several articles and the menu editor offer the terms of the garden too.
- In Desk, the administrator of a garden can edit its menus. Menus, the texts of media files, the quick draft, the list of translations and the SEO drafts take the languages from the session, so they no longer need the right to read the site settings.
- In Desk, the garden switcher lists only the gardens that an account may use, and an account with one garden works in it from the start. A new item and the quick draft show their garden and ask for it when the account has several; before, they went into the main garden or were refused. Each account keeps its own choice of garden in a shared browser.
- The answer to a new translation names its garden, for `POST /api/v1/content/{id}/translations` and the MCP tool `createTranslation`. It was empty before, so terms and uploads failed in Desk until the page was opened again.
- A page with a password can be opened in every garden, and in a language with an address code. Before, visitors got the form, but the right password was answered with `405`. The pictures of such a page load there too, and in the main garden also when its addresses end with a slash.

### Schema & Upgrade Notes
- Core database schema upgraded through version **493** (`000386`–`000493`) with full PostgreSQL (17/19), MySQL (8.4/9.7), and MariaDB (11.4/12.3) parity and verified reversible downgrades.
- **Trailing slash enabled on upgrades from schema `< 393` (`000393_permalink_trailing_slash`)**: Migration `000393` adds `site_permalink_settings.trailing_slash` with `DEFAULT TRUE`, which enables canonical trailing slashes for existing sites as well as new installs. After upgrading an existing site from before schema `393`, non-slash public page and archive URLs will return `308 Permanent Redirect` to the trailing-slash form until switched off in **Desk › Settings › Permalinks** (*Trailing slash*) or via `PUT /api/v1/site/permalinks` with `"trailing_slash": false`. `pressprout upgrade plan` and `pressprout migrate` emit a notice when upgrading a database with published articles from `< 393`. For future behavior-changing settings, migrations should apply the new default to new sites while writing the prior behavior explicitly for existing sites.
- **Personal keys may need more capabilities**: Look through your keys before the update and give a key the second capability if it makes one of these calls. Without it, these are refused with the name of the missing capability:
  - `GET /api/v1/content` with `state=trash`, `status=trash` or `state=redirect-destinations`: `publish`.
  - `GET /api/v1/taxonomy/terms` with `counts=1`: `taxonomy`.
  - `POST /api/v1/content/{id}/publication` with `first_published_at`: `settings`.
  - Creating, changing or deleting a role: every capability that the role has or shall have.
- These calls still answer such a key, but show less:
  - Without `media`: `GET /api/v1/media/selections` and its summaries leave out the files that are not shared with editors, and `GET /api/v1/media/versions/{id}/texts` answers 404 for such a file.
  - Without `publish`: `GET /api/v1/content/filters` does not count the Trash, and reviews have `can_decide` false.
- Run `pressprout migrate` during planned maintenance after taking a verified native backup with matching database client tools.
