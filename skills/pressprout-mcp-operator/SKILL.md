---
name: pressprout-mcp-operator
description: >-
  Operate, author content on, and administer a live Pressprout CMS site over
  Remote MCP (/mcp) or the Admin REST API (/api/v1/*). Use when connecting an
  AI client to Pressprout, drafting or translating articles, authoring native
  pressprout.blocks v1 JSON, uploading and approving media renditions, managing
  menus/SEO/redirects, or triaging diagnostics, queue jobs, and Approval Inbox
  requests. Don't use for writing Go source code inside Pressprout core or
  building theme/module files on disk.
---

# Pressprout MCP Operator

Use this skill whenever you interact with a live Pressprout site via Remote MCP
(`/mcp`) or the Admin REST API (`/api/v1/*`). It keeps writes valid on the first
attempt, avoids duplicate Approval Inbox requests, and respects Pressprout's
schema, locale, ETag, and media contracts.

## 1. Choose the Right MCP Profile & Connect

Every Pressprout site with the `agents` module enabled exposes Streamable HTTP
MCP at `https://<site-host>/mcp` (with OAuth 2.1 + S256 PKCE discovery at
`/.well-known/oauth-protected-resource` and
`/.well-known/oauth-authorization-server`).

Pass `X-Pressprout-MCP-Profile` when configuring a client with a tight tool
budget:

| Profile | Best For |
| --- | --- |
| `all` *(default)* | Full access permitted by the caller's scopes (~180+ tools + compiled module jobs) |
| `editorial` | Drafting, revisions, translations, SEO, media, taxonomies, reviews, discussion, redirects, writing guides, layouts |
| `builder` | Content type schemas, modules, navigation menus, page tree, site sections, block patterns, forms, visual design |
| `ops` | Analytics, 404s, redirects, diagnostics traces & logs, HTML cache, job queue, webhooks, mail health, backups, settings, users, roles, maintenance |

Authentication choices:
- **Interactive clients (Antigravity, Claude, Cursor, VS Code)**: OAuth 2.1 +
  PKCE. Cloud clients use allowlisted Client ID Metadata Documents in
  **Settings › Agents**; local desktop/CLI clients can use opt-in Loopback-only
  RFC 7591 DCR (`POST /oauth/register`, strictly `127.0.0.1` / `[::1]` /
  `localhost`). For local plain HTTP development, start `pressprout serve` with
  `--remote-mcp-allow-loopback-http`.
- **Headless scripts**: Personal Integration Key (`Authorization: Bearer <key>`)
  sent to `/mcp` or `/api/v1/*` (max 30 days; scoped to caller's capabilities;
  never bypasses approval policies).

## 2. Read-First Discovery Protocol (Always Run Before Writing)

Before creating or editing content, schemas, or menus, inspect live site state
so you never guess type IDs, field keys, layout keys, or locales:

1. **Site overview**: read resource `pressprout://site/overview` (returns
   `site_id`, `default_locale`, `locales`, `enabled_modules`, `theme`,
   `content_types`).
2. **Content type schema**: read `pressprout://types/{id}/schema` (or call
   `listTypes` then `typeSchema`) to get exact custom field keys, types,
   required flags, and choices.
3. **Writing guide**: read `pressprout://writing-guides/{locale}` (or
   `get_writing_guide`) before drafting or translating in that locale.
4. **Layouts & taxonomies**: call `listLayouts` and `listTaxonomyTerms` when
   setting a layout key or assigning categories/tags.
5. **Existing article ETag**: before updating any existing item, call
   `get_article` (or `pressprout://articles/{id}`) and pass its strong ETag on
   the write so optimistic concurrency succeeds cleanly.

Use built-in MCP prompts when they fit a single-shot workflow:
`draft-article`, `translate-article`, `seo-audit`, `triage-404s`,
`site-health-check`.

## 3. Authoring Native `pressprout.blocks` v1 Safely

Read [references/blocks-and-api.md](./references/blocks-and-api.md) whenever
constructing raw block documents. Never violate these strict server rules:

- Top-level object requires `"format": "pressprout.blocks"`, `"version": 1`,
  and `"blocks": [...]` (max 1,000 blocks, max 10,000 rich-text runs).
- **Every block `id` and every `core.list` item `id` must be a unique, valid
  36-character nonzero UUID.** Never reuse IDs or emit truncated UUIDs.
- **Heading levels are `2` through `6` only** (`h1` is reserved for the article
  title rendered by the theme).
- **`core.list` blocks are ignored unless their block IDs are also listed in
  top-level `"list_blocks": ["<uuid>", ...]`.** Every `list_blocks` entry must
  reference a `core.list` block present in `"blocks"`.
- **`core.rich-text`** uses TipTap-style `document: { type: "doc", content: [{ type: "paragraph", content: [...] }] }`. Supported marks: `bold`, `italic`,
  `strike`, `code`, `superscript`, `subscript`, `link`. Links only allow
  `https://` URLs or safe relative paths (`/docs/...`) — never `javascript:`,
  protocol-relative `//`, or whitespace.
- **`core.image`** requires BOTH `alt` and `caption` keys (may be `""`; if
  `decorative: true`, `alt` MUST be `""`). The referenced `version_id` must have
  its inline rendition approved before it renders publicly.
- **Unknown JSON fields are rejected** on block envelopes and attrs.

## 4. Media Upload & Rendition Approval Pipeline

Uploading an image file is NOT enough for it to appear on a public page or in
the editor picker. Always complete all four steps:

1. Upload the file (`upload_media` or `POST /api/v1/media/files?name=<file>`),
   capturing the returned media `version_id`.
2. Mark it available for editors (`editorial: true`) if editors will pick it.
3. Approve the rendition(s) it will be used in:
   - Inline block image → approve `inline-rendition`
   - Cover / featured / reference image → approve `featured-rendition`
4. Save localized `alt` text (and optional `caption`) for each target locale via
   `setMediaTexts` (or `PUT /api/v1/media/versions/{id}/texts?locale=<tag>`).

SVG covers and diagrams are uploaded as `.svg` files, never rasterized first.
Approval publishes a sanitized copy (no script, links, animation or external
references) at a `.svg` URL; an unsafe or malformed SVG returns 422
`svg-rejected` with the reason. An SVG cannot be the site's social image or
organization logo, and pages with an SVG cover use the default social image.

Videos are MP4 files (H.264 with optional AAC audio, at most 128 MiB) selected
in a field whose `reference_editor` is `video`:

1. Upload the MP4, its poster image and its WebVTT subtitles:
   `POST /api/v1/media/files?name=<file>`, or `import_media_from_url` for a file
   that arrives within 20 seconds (`upload_media` takes at most 2 MiB).
2. Approve the poster's `inline-rendition`, then save poster and subtitles with
   `set_video_companions` (or `PUT /api/v1/media/versions/{id}/video-companions`).
3. Allow playback with `set_public_video` (or `PUT .../public-video`). A 422
   `video-format` names what browsers cannot play; re-encode the file then.
4. Share the MP4 with editors (`set_media_editorial`): an agent can select only
   shared versions. Then save its `version_id` as the field's `reference_value`.

Allowing playback makes the original file downloadable for visitors.

## 5. Approval Inbox & Safety Discipline

By default, 9 high-impact mutations queue into **Tools › Approval Inbox**
(`/admin/agents/requests`) instead of executing immediately:

- **Article lifecycle (5)**: `publish`, `unpublish`, `schedule`,
  `cancelSchedule`, `trashArticle`
- **Site-wide ops (4)**: `purgeCache`, `saveSiteDesign`, `createContentType`,
  `updateContentTypeSchema` (from the `purge_cache`, `save_site_design`,
  `create_content_type` and `update_content_type_schema` tools)

There is no MCP tool for theme activation, module switching, maintenance mode
or security rules.

Follow these guardrails:
- Default to creating/updating **drafts** unless the user explicitly asks to
  publish or mutate live state.
- When a tool returns a queued approval request ID, **do not retry the same
  mutation** (retrying creates duplicate pending approvals). Report the queued
  action ID and ask the user to approve it in **Tools › Approval Inbox**.
- Respect locale path fencing: default locale lives at `/...`; secondary locales
  must live under `/<locale>/...` (e.g., `/uk/...`).
- After publishing structural changes (menus, layouts, homepages, bulk docs),
  purge the HTML cache (`purge_cache`, itself an approval request unless the
  connection runs directly) and verify the rendered page or `getSiteHealth`.

## 6. Diagnostics, Queue & Compiled Module Jobs

For operational triage (with `ops` or `all` profile and `settings` capability):
- Check `pressprout://diagnostics/logs` (`list_diagnostic_logs`) and
  `list_diagnostic_traces` for recent warnings, errors, and slow SQL queries.
- Inspect `pressprout://queue/overview` (`get_queue_overview`,
  `list_queue_jobs`) to check worker heartbeats, paused queues, and failed jobs
  before retrying (`retry_queue_job`).
- Compiled Go module jobs with `MCPExpose: true` appear in `tools/list` as
  `module_<job_id>` (dots and hyphens become underscores), for site-wide
  `settings` grants while the module is enabled. Invoking one enqueues a
  durable job and returns the job immediately.
