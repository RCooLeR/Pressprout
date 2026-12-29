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
`/.well-known/oauth-protected-resource/mcp` and
`/.well-known/oauth-authorization-server/oauth`; an unauthenticated `/mcp` call
returns 401 with `resource_metadata`).

Connect to `https://<site-host>/mcp?profile=start` unless a client needs the
complete list. When the list contains `find_tools`, every other tool is one call
away: search it, read the input of a tool with `names`, then call it through
`use_read_tool` or `use_write_tool`, as its `use` says.

Pass `X-Pressprout-MCP-Profile`, or the same name as `?profile=`, when
configuring a client with a tight tool budget:

| Profile | Best For |
| --- | --- |
| `start` | Most writing tasks: the 17 most used tools, plus `find_tools` for all others |
| `all` *(default)* | All tools available to the connection, including enabled module jobs |
| `editorial` | Drafting, revisions, translations, SEO, media, taxonomies, reviews, discussion, redirects, writing guides, layouts |
| `builder` | Content type schemas, modules, navigation menus, page tree, site sections, block patterns, forms, visual design |
| `ops` | Analytics, 404s, redirects, diagnostics traces & logs, HTML cache, job queue, webhooks, mail templates, downloads, backups, settings, users, roles, maintenance |

Authentication choices:
- **Interactive clients (Antigravity, Claude, Cursor, VS Code)**: OAuth 2.1 +
  PKCE. Cloud clients use allowlisted Client ID Metadata Documents in
  **AI & Agents › Agent settings**; local desktop/CLI clients can use opt-in Loopback-only
  RFC 7591 DCR (`POST /oauth/register`, strictly `127.0.0.1` / `[::1]` /
  `localhost`). For local plain HTTP development, start `pressprout serve` with
  `--remote-mcp-allow-loopback-http`.
  - Claude Code signs in as the native client `claude-code` when the site's
    remote MCP file registers it (`claude mcp add --transport http --client-id
    claude-code <name> https://<site-host>/mcp`).
  - Codex identifies itself as `https://chatgpt.com/oauth/codex` and
    Antigravity as `https://antigravity.google/oauth/client-metadata.json`:
    the site must list `chatgpt.com` / `antigravity.google` under **Allowed
    agent hosts** (or turn on Local client registration for loopback DCR).
    When a host is not allowed, the authorization page names it.
- **Headless scripts**: Personal Integration Key (`Authorization: Bearer <key>`;
  needs the `api-keys` module). Over `/mcp` the key must expire within 30 days
  and gets only reads and draft-only writes: it never publishes, unpublishes,
  schedules, trashes or changes settings, and cannot ask for approval. Over
  `/api/v1/*` a key may live up to 90 days and reaches only the operations
  `GET /api/v1/session/integration-keys/operations` lists; the rest, such as
  type changes, media uploads, the page tree, form definitions and content
  packages, answers `401` and needs a Desk session.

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
   `get_article` (or `pressprout://articles/{id}`) and pass its strong ETag as
   `if_match` on the write (`save_article` takes `content_id`, `if_match` and
   `draft`). A stale ETag returns `{"conflict": true, "etag": ...}`: re-read and
   merge instead of retrying blindly.

Use built-in MCP prompts when they fit a single-shot workflow:
`draft-article`, `translate-article`, `seo-audit`, `triage-404s`,
`site-health-check`.

## 3. Authoring Native `pressprout.blocks` v1 Safely

Read [references/blocks-and-api.md](./references/blocks-and-api.md) whenever
constructing raw block documents. Never violate these strict server rules:

- Top-level object requires `"format": "pressprout.blocks"`, `"version": 1`,
  and `"blocks": [...]` (default max 1,000 blocks, configurable up to 5,000 in **Settings › Limits**; max 10,000 rich-text runs).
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
  its inline rendition approved before the article can be published.
- **Unknown JSON fields are rejected** on block envelopes and attrs.

## 4. Media Upload & Rendition Approval Pipeline

Uploading an image file is NOT enough for it to appear on a public page or in
the editor picker. Always complete all four steps:

1. Upload the file and keep its `version_id`. For up to the site's MCP chunk
   limit (4 MiB decoded by default, configurable up to 32 MiB in **Settings ›
   Limits**), call `upload_media` with `{name, data_base64}`. For larger local
   files up to the site's upload limit (128 MiB default), use
   `upload_media_chunk` as described below. For public HTTP(S) files up to the
   site's upload limit that arrive within the MCP request timeout (60 seconds
   default), use `import_media_from_url`.
   The Desk endpoint is `POST /api/v1/media/files?name=<file>`.
2. Share it with editors. Until then the file is private and a draft that uses
   it is refused (`set_media_editorial` with `{version_id, editorial: true}`, or
   `PUT .../editorial`).
3. Approve the rendition(s) it will be used in, with `{version_id, enabled:
   true}` (`false` withdraws):
   - Inline block image → `set_inline_rendition` (`PUT .../inline-rendition`)
   - Cover / featured image → `set_featured_rendition`
     (`PUT .../featured-rendition`)
   The rendition tools need a site-wide `media` OAuth grant (not a personal
   key) and exist only when the site has a private files directory.
4. Save localized `alt` text and `caption` (both required, may be `""`) for
   each target locale via `setMediaTexts` (`version_id, locale, alt, caption,
   if_match`; the first revision is `"0"`), or
   `PUT /api/v1/media/versions/{id}/texts?locale=<tag>` with `If-Match`.

For a multipart upload, generate a fresh UUID for `upload_id`. Repeat it with
`name`, `total_bytes` and the complete file's hex `sha256` on every call.
Start at byte `offset` 0 and send each part in `data_base64`, encoding at most
the site's MCP upload chunk limit (4 MiB default) per part. Use the returned
`next_offset` until `complete` is true. Keep the final `version_id`. If the
final reply is lost, check `listMedia` before starting another upload.

To inspect a raster image visually, call `read_media_file` with `version_id`
(`format="auto"` returns an MCP image preview up to 1024px when `offset` and
`limit` are omitted). To retrieve the exact original bytes (required for raster
images as well as non-image files), call `read_media_file` with `version_id`
and `format="bytes"` (default read chunk limit 512 KiB, configurable in
**Settings › Limits**). Decode each `data_base64` separately, append the bytes
in order and pass `next_offset` as the next `offset` until `eof`. Check the
file against `bytes` and `sha256`.

SVG covers and diagrams are uploaded as `.svg` files, never rasterized first.
Approval publishes a sanitized copy (no script, links, animation or external
references) at a `.svg` URL; an unsafe or malformed SVG returns 422
`svg-rejected` with the reason. An SVG cannot be the site's social image or
organization logo, and pages with an SVG cover use the default social image.

Videos are MP4 files (H.264 with optional AAC audio, at most 128 MiB) selected
in a field whose `reference_editor` is `video`:

1. Upload the MP4, poster image and WebVTT subtitles separately using the
   same file tools above. Keep all three version IDs.
2. Approve the poster's `inline-rendition`, then save poster and subtitles with
   `set_video_companions` (or `PUT /api/v1/media/versions/{id}/video-companions`).
3. Allow playback with `set_public_video` (or `PUT .../public-video`). A 422
   `video-format` names what browsers cannot play; re-encode the file then.
4. Share the MP4 with editors (`set_media_editorial`): an agent can select only
   shared versions. Then save its `version_id` as the field's `reference_value`.

Allowing playback makes the original file downloadable for visitors.

### Download packages

Use the `all` profile to work with media and downloads in one session.
`create_download_bundle` combines two or more versions with distinct filenames
into a private ZIP. Pass a ZIP name and `version_ids`. Use the resulting
`version_id` with `read_media_file` or add it to a package.

Create a private package with `create_download_package` using `label` and
`version_ids`. Use `add_download_file` to attach another version. To publish
an unrestricted package, read `get_download_package`, then pass `package_id`,
the chosen `version_id` and the current `revision` as `expected_revision` to
`set_public_download`. Verify `public_url` and `public_version_id` by reading
the package again. To withdraw the link, use the latest revision and
`withdraw: true` in place of `version_id`.

## 5. Approval Inbox & Safety Discipline

By default, 9 high-impact mutations queue into **AI & Agents › Approval inbox**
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
- When a tool returns `{"status": "pending", "request_id": ...}`, **do not
  retry the same mutation** (retrying creates duplicate pending approvals).
  Report the request ID, ask the user to approve it in **AI & Agents › Approval
  inbox**, and check it with `get_approval_request` (pending, approved,
  rejected, failed, expired). Requests expire after 7 days by default; a
  connection may hold 200 waiting requests by default (both configurable in
  **Settings › Limits**). An administrator can instead allow a connection to
  publish without approval.
- To publish several pages, propose one campaign with `propose_campaign` instead
  of one `publish` request per page. A person decides once, and all pages go live
  or none does. Check it with `get_campaign`.
- A `publish` or `schedule` request that cannot work is refused at once with the
  field and the reason and does not reach the inbox. Correct it, then ask again.
- Respect locale path fencing: default locale lives at `/...`; secondary locales
  must live under `/<locale>/...` (e.g., `/uk/...`).
- After publishing structural changes (menus, layouts, homepages, bulk docs),
  purge the HTML cache (`purge_cache`, itself an approval request unless the
  connection runs directly) and verify the rendered page or `getSiteHealth`.

## 6. Diagnostics, Queue & Compiled Module Jobs

For operational triage (with `ops` or `all` profile and `settings` capability):
- Check `pressprout://diagnostics/logs` (`list_diagnostic_logs`) and
  `list_diagnostic_traces` for recent warnings, errors and request traces.
- Inspect `pressprout://queue/overview` (`get_queue_overview`,
  `list_queue_jobs`) to check worker heartbeats, paused queues, and failed jobs
  before retrying (`retry_queue_job`).
- Compiled Go module jobs with `MCPExpose: true` appear in `tools/list` as
  `module_<job_id>` (dots and hyphens become underscores) on the `ops` and
  `all` profiles, for grants that are site-wide `settings` and may change
  public state, while the module is enabled. Arguments: optional `payload`
  (object) and `unique_key`. Invoking one enqueues a durable job and returns
  the job immediately.
