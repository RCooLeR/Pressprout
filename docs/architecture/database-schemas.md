# Database Schemas & 3-Engine Storage

Pressprout runs identically on **PostgreSQL**, **MySQL**, and **MariaDB** with zero ORM magic: explicit SQL repositories in `internal/storage/` enforce the exact same behavioral contract across all three database families.

---

## 1. Supported Database Engines & Migration Contract

| Engine Family | Minimum Version | Verified Versions | Driver |
| --- | --- | --- | --- |
| **PostgreSQL** | 17 | PostgreSQL 17, 18, 19 | `github.com/jackc/pgx/v5/stdlib` |
| **MySQL** | 8.4 LTS | MySQL 8.4, 9.x | `github.com/go-sql-driver/mysql` |
| **MariaDB** | 11.4 LTS | MariaDB 11.4, 12.3+ | `github.com/go-sql-driver/mysql` |

### Core Schema Versioning (`493`)
- Embedded SQL migrations live under `internal/storage/migrations/{postgres,mysql,mariadb}/`; the required version is `coreSchemaVersion` in `internal/storage/migrate.go`.
- **Squashed baseline**: `000317_baseline.up.sql` establishes the foundation schema.
- **Incremental migrations (`000318` → `000493`)** pair each change with a downgrade across all three engines. MariaDB uses the MySQL scripts unless it has its own version.
- **Single-statement MySQL/MariaDB invariant**: Because MySQL and MariaDB implicitly commit DDL statements, every post-baseline migration file in `migrations/mysql/` and `migrations/mariadb/` contains **strictly one atomic DDL statement** (enforced automatically in CI by `TestMySQLMigrationsHaveOneStatement`).
- **Automatic startup migrations**: `site init`, `serve`, and `worker` apply pending core and compiled-module migrations on startup (`--auto-migrate=true` by default), serialized via a database-level migration lock (`schema_migrations` for core, per-module history tables for compiled modules). Set `PRESSPROUT_AUTO_MIGRATE=false` in tightly controlled pipelines to run `pressprout migrate` separately.

### Recent Schema Evolution (`000318` – `000493`)

| Version(s) | Feature Area | Tables / Columns Added |
| --- | --- | --- |
| `318`–`320` | Page Tree & Site Sections | `page_tree`, `site_sections`, `site_section_types` |
| `321`–`330`, `338`, `343` | Remote MCP OAuth & Agents | `agents` capability, `agent_settings`, `agent_connections`, `agent_refresh_tokens`, `agent_requests`, revision agent attribution, connection lifetimes, preview grants |
| `331`–`333` | Live Collaboration | `editing_settings`, `editing_presence`, `editing_locks` |
| `334`–`337` | Built-in Modules | `module_states` seeding for analytics, consent, agents, and all 19 built-in modules |
| `339`–`342` | Security, Permalinks, GeoIP & Ops | `security_event_details`, permalink bases, `site_geoip_settings`, `site_operational_settings` |
| `344` | Admin Bar & Debug Bar | `admin_bar` and `debug_bar` role capabilities + `site_user_preferences` |
| `345`–`349` | Durable Job Queue & Workers | `background_jobs`, `background_job_attempts`, `queue_controls`, `scheduled_tasks`, `worker_heartbeats` |
| `350`–`351` | Outbound Webhooks | `outbound_webhooks`, `outbound_webhook_deliveries` |
| `352` | Maintenance Mode | Maintenance mode columns on `site_operational_settings` |
| `353`–`355` | MCP Approval Expansion & DCR | Expanded `agent_requests` operations (9 ops), loopback DCR toggle on `agent_settings`, `agent_dcr_clients` |
| `356`–`358` | Job Deduplication & Schedule Limits | `background_job_unique_keys` (one active job per queue, job type and unique key), `max_attempts` and `timeout_seconds` on `scheduled_tasks`, backfill of unique keys for ready and leased jobs |
| `359`–`360` | External Analytics Providers | `analytics_provider_connections` (per-provider settings and encrypted credentials), `analytics_provider_cache` (cached provider report snapshots) |
| `361` | Public Form reCAPTCHA | `site_recaptcha_settings` (on/off and public site key; the secret stays in a server file) |
| `362`–`363` | SVG renditions | `media_type` (`image/jpeg` or `image/svg+xml`) on `public_featured_media` and `public_inline_media`; downgrades refuse while SVG renditions remain ([SVG renditions](../storage.md#svg-renditions)) |
| `364`–`365` | Public video | `public_video_media` (permission to play an original MP4, with its size and length) and `video_companions` (poster and subtitle files of a video); downgrades refuse while rows remain ([Public video](../storage.md#public-video)) |
| `366`–`367` | Public downloads | Optional version IDs for public download audit entries and the selected package file. Existing packages stay private. [Storage and downgrade rules](../storage.md#public-download-links) |
| `368`–`369` | Original publication dates | Retain a public date on the content item and backfill published editions and known first releases for native posts. |
| `370` | Download history | Archive a package version without deleting the binding referenced by previous grants. Restore archived versions before downgrading. |
| `371` | Review reassignment | Changing the reviewer increments the review version so stale decisions cannot be submitted. Reassigned reviews can prevent downgrade. |
| `372` | Redirect audit details | Optional host, source path and previous and new status codes for redirect changes |
| `373`–`379` | Forms, provisioning, accounts, media, modules and publication | Deleted form versions, pending routing and administrator email changes, captions, module data lifecycle, publication subscriptions and feed changes |
| `380` | Outbound webhook encryption | `outbound_webhooks.secret_hmac` holds an authenticated ciphertext for signing secrets up to 128 bytes. Downgrades refuse while sealed secrets remain. |
| `381` | Consent duration | `consent_settings.remember_until_change` defaults to false. Switch to timed choices before downgrading. |
| `382` | Analytics excluded IPs | `analytics_settings.excluded_ips` stores normalized IPv4/IPv6 addresses and CIDR prefixes excluded from statistics, 404 counts and optional vendor tags. Clear excluded IPs before downgrading. |
| `383` | Announcements | `site_announcements` holds the ordered messages for a site. A downgrade requires an empty list. |
| `384` | Announcement analytics | `announcement_statistics` holds the action and browser counts for saved messages. A downgrade requires empty counters. |
| `385` | Announcement history | `analytics_announcement_days` holds daily views, clicks and dismissals. A downgrade requires empty daily counters. |
| `386`–`489` | Gardens, Multi-Grant Access, Redirects, Media & Workflows | `gardens` hierarchy (per-garden taxonomies, menus, page trees, site sections, options, reading settings, downloads, forms, media scoping), `site_user_grants` (multi-grant roles/gardens/locales/types/expiry + `view`/`own_content`/`review`/`trash`/`garden_admin`), external/prefix/fragment redirects, lossless WebP renditions, menu history audit, required-to-publish & retired/deleted fields, and transactional campaigns. |
| `490`–`493` | Configurable Site Limits | `site_limits_settings` (versioned JSON limits document synced across serving processes), relaxed `reading_settings` CHECK bounds (`posts_per_page`/`feed_items` up to `500`), relaxed `agent_settings.connection_lifetime_hours` up to `8760` (365 days), and widened `page_tree.ancestry` (`VARCHAR(768)`) for configurable page-tree depth up to 20. |

---

## 2. Core Entity-Relationship Diagrams

### Content, Revisions, Custom Fields & Public Routes

```mermaid
erDiagram
    content_types ||--o{ schema_versions : "versions"
    content_types ||--o{ content_items : "defines"
    translation_groups ||--o{ content_items : "links editions"
    content_items ||--o{ article_revisions : "immutable snapshots"
    content_items ||--o| published_items : "active public pointer"
    content_items ||--o{ routes : "canonical & redirect paths"
    content_items ||--o{ published_field_values : "indexed filterable fields"
    content_items ||--o| page_tree : "hierarchy placement"
    site_sections ||--o{ site_section_types : "allowed types"
    site_sections ||--o{ page_tree : "section root"
    content_items ||--o{ term_assignments : "tagged with"
    taxonomy_terms ||--o{ term_assignments : "assigned"

    content_items {
        uuid id PK
        uuid site_id
        uuid type_id FK
        uuid translation_group_id FK
        text locale
        text slug
        bigint version
        int current_revision
    }
    article_revisions {
        uuid content_id PK
        int revision PK
        text title
        jsonb body
        jsonb fields
        uuid author_id
        text agent_name
    }
    published_items {
        uuid content_id PK
        uuid host_id PK
        int revision
        text visibility
        timestamp published_at
    }
    routes {
        uuid host_id PK
        text path PK
        uuid content_id FK
        text route_kind
        int status_code
    }
```

### Identity, Capabilities & Remote MCP Agents

```mermaid
erDiagram
    site_users ||--o{ user_sessions : "active sessions"
    site_users ||--o{ site_user_totp : "2FA"
    site_users ||--o{ federated_identities : "OIDC SSO"
    site_users ||--o{ site_api_keys : "personal keys"
    site_users ||--o{ agent_connections : "consented MCP agents"
    site_roles ||--o{ site_users : "custom role"
    agent_connections ||--o{ agent_refresh_tokens : "rotating tokens"
    agent_connections ||--o{ agent_requests : "approval inbox items"
    agent_dcr_clients ||--o{ agent_connections : "loopback DCR clients"
```

### Durable Job Queue, Schedules & Outbound Webhooks

```mermaid
erDiagram
    background_jobs ||--o{ background_job_attempts : "attempt history"
    background_jobs ||--o| background_job_unique_keys : "active unique key"
    scheduled_tasks ||--o{ background_jobs : "enqueues"
    queue_controls ||--o{ background_jobs : "pause/resume queue"
    outbound_webhooks ||--o{ outbound_webhook_deliveries : "signed deliveries"
    outbox ||--o{ outbox_deliveries : "transactional side effects"
```

---

## 3. How Custom Content Types & Fields Are Stored

Pressprout **never runs `ALTER TABLE` when an editor creates a content type or adds a custom field**:
1. Type definitions live as data in `content_types` and versioned JSON schemas in `schema_versions` (with safe resumable rollouts tracked in `type_provision_steps`, `type_schema_updates`, and `hybrid_type_upgrades`).
2. Each article save writes an immutable snapshot `(content_id, revision)` to `article_revisions` holding the native block document (`pressprout.blocks` v1), localized field values, and metadata. Shared fields across translations live in `shared_field_editions` and `revision_shared_editions`.
3. Fields marked `filterable: true` are projected on publish into `published_field_values` (typed columns for text, integer, decimal, boolean, date/time, UUID references) so cross-type public listings and Headless API filters execute with normal B-tree indexes across PostgreSQL, MySQL, and MariaDB.

---

## 4. Complete Table Reference by Domain (190+ Tables)

### A. Content Types, Articles, Revisions & Fields (24 tables)

| Table | Purpose |
| --- | --- |
| `content_types`, `content_type_settings`, `schema_versions`, `schema_gallery_fields` | Site-defined content types, archive settings, versioned field schemas, and gallery field declarations. |
| `type_provision_steps`, `type_schema_updates`, `hybrid_type_upgrades` | Resumable schema rollout and backfill tracking for custom content types. |
| `translation_groups` | Connects localized editions of the same logical article across languages. |
| `content_items`, `article_revisions` | Content identity records and immutable revision snapshots (title, block tree, field JSON, author, agent attribution). |
| `shared_field_editions`, `revision_shared_editions` | Shared-policy custom field values synchronized across linked translations. |
| `published_items`, `published_field_values`, `content_purges` | Active public pointers per host, indexed public custom-field values, and purge tombstones. |
| `article_password_policies` | Per-article password protection hashes and policies. |
| `revision_gallery_images`, `revision_inline_images`, `revision_reference_uses`, `revision_usage_sets`, `reference_usage_rebuilds` | Bidirectional "Where used" tracking for media and cross-article references across drafts and published revisions. |
| `block_patterns`, `section_public_approvals` | Reusable block patterns and approved shared content sections. |
| `site_option_pages`, `site_option_editions` | Structured site-wide option pages (ACF Options Page equivalent) and their versioned editions. |

### B. Routing, Page Tree, Site Sections & Redirects (12 tables)

| Table | Purpose |
| --- | --- |
| `routes`, `dependency_generations` | Normalized public URL routing per host and atomic cache-invalidation generation counters. |
| `page_tree`, `site_sections`, `site_section_types` | Hierarchical parent/child page ordering and inheritable site sections (layouts, navigation, token sets, allowed types). |
| `reading_settings`, `reading_posts_pages`, `reading_site_profiles` | Per-host reader languages, default locale, homepage/blog page assignment, pagination, and localized site title/tagline. |
| `site_permalink_settings`, `content_type_archives`, `content_type_archive_redirects` | Permalink base patterns and content-type archive routes/redirects. |
| `article_redirect_removals`, `pattern_redirects`, `pattern_redirect_withdrawals` | Exact article 301/308 redirects and prefix/pattern redirect rules. |

### C. Editorial Workflows, Collaboration, Reviews & Quality (15 tables)

| Table | Purpose |
| --- | --- |
| `editing_settings`, `editing_presence`, `editing_locks` | Exclusive editing toggle, real-time editor presence avatars, and field/block-level held-place locks. |
| `editorial_reviews`, `editorial_review_comments` | Revision-bound editorial review requests, decisions (approve / request changes), and reviewer comments. |
| `publication_schedules`, `publication_event_journal` | Scheduled publish/replace/withdraw actions (including start+end publication windows) and committed publication log. |
| `editorial_campaigns`, `editorial_campaign_members` | Coordinated multi-article launch campaigns. |
| `editorial_writing_guides` | Per-locale voice, tone, and style guides used by editors, Ollama AI, and Remote MCP agents. |
| `article_quality_policies`, `content_quality_findings`, `content_quality_pending` | Content quality rules (broken links, missing alt text, overdue review dates, stale translations) and pending check queue. |
| `preview_grants` | Short-lived, session-bound, revision-and-theme-pinned private preview tokens. |
| `content_promotion_links`, `content_promotion_receipts` | Native content-package import/promotion lineage and idempotent apply receipts. |

### D. Media, AI Image Generation & Downloads (17 tables)

| Table | Purpose |
| --- | --- |
| `private_file_versions`, `private_blob_releases` | Immutable uploaded file/image versions and content-addressed blob release accounting. |
| `public_featured_media`, `public_inline_media` | Approved public media renditions bound to published articles. |
| `media_texts`, `media_rights` | Localized alt text/captions and revisioned creator/credit/license/territory/expiry rights records. |
| `image_descriptions`, `image_description_terms` | Indexed media library descriptions for AI and Desk search. |
| `image_jobs`, `image_job_daily_limits` | Durable `stable-diffusion.cpp` image generation jobs and per-site UTC daily quotas. |
| `download_packages`, `download_package_files`, `download_package_passwords`, `download_package_terms` | Download packages with an optional public version, archive manifests, passwords and versioned terms of use. |
| `download_grants`, `download_account_usage`, `download_terms_acceptances`, `download_audit` | Signed download grants, lifetime/per-account quotas, terms acceptance receipts, and transfer audit log with a version ID for public requests. |

### E. Taxonomies, Navigation & Search (10 tables)

| Table | Purpose |
| --- | --- |
| `taxonomy_terms`, `taxonomy_localizations`, `taxonomy_slug_claims`, `term_assignments` | Categories, tags, custom taxonomies, localized term labels, slug uniqueness, and article assignments. |
| `taxonomy_field_groups`, `taxonomy_field_editions` | Custom metadata fields attached to taxonomy terms. |
| `navigation_menus`, `navigation_locations`, `navigation_menu_targets`, `navigation_menu_term_targets`, `navigation_menu_audit` | Navigation menus, theme location bindings, article/term target references, and menu change audit. |
| `content_search_documents`, `content_search_terms`, `search_settings` | Built-in full-text/keyword search index and hybrid semantic search settings. |

### F. Forms & Visitor Discussion (8 tables)

| Table | Purpose |
| --- | --- |
| `public_forms`, `form_submissions`, `form_notification_actions` | Visual Form Builder definitions, validated submissions, and notification/module action bindings. |
| `discussion_policies`, `discussion_policy_audit`, `discussion_comments`, `discussion_moderation_audit`, `discussion_submission_limits`, `discussion_submission_receipts` | Per-site/article comment policies, threaded comments, moderation audit trail, rate limiting, and idempotent submission receipts. |

### G. Identity, Roles, Sessions, 2FA & SSO (16 tables)

| Table | Purpose |
| --- | --- |
| `site_users`, `site_roles`, `site_user_grants`, `site_user_preferences`, `site_user_grant_changes`, `site_account_audit` | Local accounts, custom role bitmasks (20 capabilities), multi-grant scoped access rows (gardens, languages, content types, expiry), per-user preferences (e.g. Debug Bar toggle), grant change history, and account audit log. |
| `user_field_groups`, `user_field_editions` | Private structured profile fields attached to user accounts. |
| `user_sessions`, `site_user_devices`, `sign_in_limits` | Cookie sessions, remembered devices, and brute-force sign-in throttling. |
| `site_user_totp`, `site_user_recovery`, `site_user_recovery_codes`, `site_user_recovery_confirmations` | Encrypted TOTP authenticator secrets, backup codes, and signed password-reset workflows. |
| `federated_identities`, `federated_attempts` | OpenID Connect (OIDC) issuer/subject links pinned to local accounts and login attempt state. |
| `site_api_keys`, `site_api_key_admission`, `site_api_key_events` | Personal integration keys (scoped, expiring) and their usage/admission log. |

### H. Remote MCP, Editorial MCP & Approval Inbox (12 tables)

| Table | Purpose |
| --- | --- |
| `agent_settings`, `agent_connections`, `agent_refresh_tokens` | Site Remote MCP enablement, client allowlist, loopback DCR toggle, OAuth 2.1 connections, and rotating refresh tokens with reuse detection. |
| `agent_requests` | Desk **Approval Inbox** storing pending high-impact agent operations (5 article ops + 4 site-wide ops) until a human approves or rejects. |
| `agent_dcr_clients` | Opt-in loopback-only RFC 7591 dynamically registered OAuth clients. |
| `editorial_mcp_connections` | Short-lived, revision-bound grants for the stdio editorial MCP bridge. |
| `remote_mcp_admission`, `remote_mcp_grants`, `remote_mcp_pending`, `remote_mcp_pending_operations`, `remote_mcp_site_grants`, `remote_mcp_site_grant_operations` | Legacy/retained Remote MCP grant & admission structures preserved for upgrade compatibility. |

### I. Durable Job Queue, Schedules, Outbox & Webhooks (11 tables)

| Table | Purpose |
| --- | --- |
| `background_jobs`, `background_job_attempts` | Durable SQL job queue (named queues `default`, `webhooks`, `bulk`, `critical`, exponential backoff retries, unique-key deduplication, dead-letter state) and per-attempt error/duration history. |
| `background_job_unique_keys` | Owner of each active unique key per queue and job type, so a deduplicated job cannot be enqueued twice while it is ready or leased. |
| `queue_controls`, `scheduled_tasks`, `worker_heartbeats` | Per-queue pause/resume controls, recurring interval tasks (core + module `ScheduleSpec`, each with its own attempt limit and timeout), and live worker liveness/heartbeat registry. |
| `outbox`, `outbox_deliveries` | Transactional outbox for guaranteed post-commit side effects. |
| `outbound_webhooks`, `outbound_webhook_deliveries` | HMAC-SHA256 signed event webhook subscriptions and delivery logs/retries. |

### J. SEO, Analytics, Consent & Measurement (19 tables)

| Table | Purpose |
| --- | --- |
| `site_seo_settings`, `site_seo_noindex_types`, `article_seo_focus`, `news_publication_dates` | Global SEO defaults, per-type `noindex`, article focus keywords, and Google News sitemap timestamps. |
| `not_found_days`, `not_found_hits` | Built-in 404 Not Found monitor aggregated by path and day. |
| `announcement_statistics` | [Consented announcement counts](../storage.md#announcements) grouped by site and announcement ID. |
| `analytics_announcement_days` | Daily action counts by site, announcement ID and site calendar day, retained for 730 days. |
| `analytics_settings`, `analytics_days`, `analytics_article_days`, `analytics_listing_days`, `analytics_referrer_days`, `analytics_search_days` | First-party, cookie-free daily site, article, listing, referrer, and search query statistics. |
| `analytics_provider_connections`, `analytics_provider_cache` | External analytics and webmaster provider connections (settings and encrypted credentials per provider) and their cached report snapshots. |
| `consent_settings`, `consent_policies`, `consent_receipts`, `measurement_settings` | Regional consent banner configuration, versioned policies, consent proof receipts, and vendor tag configuration (GA4, GTM, Ads, Clarity, etc.). |

### K. Mail & Postmark (9 tables)

| Table | Purpose |
| --- | --- |
| `site_mail_settings`, `mail_routes`, `mail_templates` | Mail transport settings, sender/provider routing rules, and customizable localized mail templates. |
| `mail_intents`, `mail_attempts`, `mail_reconciliations`, `mail_failure_alerts`, `mail_worker_reports` | Durable mail send intents, delivery attempt history, reconciliation state, failure alerts, and worker reports. |
| `postmark_event_sources`, `postmark_events`, `postmark_event_traces` | Authenticated Postmark bounce/delivery webhook ingestion and trace correlation. |

### L. Security, Operations, Themes, Modules, Imports & Network (26 tables)

| Table | Purpose |
| --- | --- |
| `site_installation`, `site_general_settings`, `site_operational_settings`, `site_limits_settings`, `site_geoip_settings`, `site_recaptcha_settings`, `storage_upgrades`, `pressprout_restore_state` | Core site/host identity, timezone/date/locale settings, trusted proxies, maintenance mode, configurable site limits, GeoIP auto-update settings, public form reCAPTCHA settings, and backup restore epoch fencing. |
| `security_events`, `security_ip_rules`, `audit_entries` | Security incident log (Aegrail Gate / auth events), IP allow/deny CIDR rules, and operator/editorial audit log (with Desk UI & CSV export). |
| `site_announcements` | [Announcements](../storage.md#announcements), including the saved list version, drafts, display rules and schedules. |
| `theme_activations`, `module_states`, `module_projections` | Active/previous theme releases, enabled/disabled state for all 20 built-in + compiled modules, and compiled-module projection checkpoints. |
| `import_jobs`, `wordpress_import_items`, `wordpress_revision_attribution`, `wordpress_feed_identities`, `wordpress_feed_imports`, `wordpress_event_feed_identities`, `wordpress_event_feed_imports` | Desk & CLI import jobs, WordPress/ACF ID mapping, author attribution, and legacy RSS/Atom feed identity preservation. |
| `content_syndication_keys`, `content_syndication_subscriptions`, `content_syndication_updates` | Signed cross-site content syndication feeds and subscriber sync state. |
| `network_sites`, `network_directory`, `network_site_origins`, `network_provisions` | Multi-site network directory, origins, and site provisioning tracking. |
| `documentation_import_releases`, `documentation_import_editions`, `documentation_import_receipts` | Retained release-documentation bundle import bindings and merge receipts. |
