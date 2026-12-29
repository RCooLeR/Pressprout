# Connect a remote MCP client

A site offers remote MCP at `/mcp` on its desk origin. Three kinds of credential use it:

- **Agent connections** (OAuth): a user adds the site to their own agent, such as Claude, Claude Code,
  Codex, GitHub Copilot in VS Code or Antigravity, and the agent acts with that user's own role,
  limited to the capability scopes the user grants. Every state-changing MCP tool proves its active
  OAuth connection (or personal key), current effective access, and restore epoch inside the write
  transaction before commit, stopping in-flight writes if the connection or role is revoked or
  narrowed. [Connect your agent](site/locales/en/ai.connect-agent.json)
  has the setup steps for each agent.
- **Personal keys** for clients that cannot do OAuth and only send a static header, such as the
  GitHub Copilot cloud agent: reading and draft-only changes, never publication. See
  [Personal integration keys](personal-integration-keys.md#use-a-key-with-an-mcp-client).
- **Shared-article grants** (OAuth, the older flow): an editor shares selected fields of one saved
  article with a pre-registered client for at most 15 minutes. Described under
  [Native saved-article tools](#native-saved-article-tools).

The existing article-specific stdio connection stays separate.

## Configure remote MCP

Remote MCP works **zero-config** out of the box whenever `--admin-origin` is set: Pressprout automatically
derives `issuer` (`<admin-origin>/oauth`) and `resource` (`<admin-origin>/mcp`) and mounts `/mcp`, `/oauth/*`,
and the OAuth well-known discovery endpoints as soon as the `agents` built-in module is turned on in
**Settings › Modules**. Add agent hosts (such as `claude.ai`, `chatgpt.com`, `cursor.com`, `vscode.dev`) in
**AI & Agents › Agent settings** and copy a ready-to-use client snippet from the **Quick-connect an AI client** card.

Optionally, a deployment may still supply a JSON configuration file (`--remote-mcp-config-file`) to
pre-register static OAuth clients or enable legacy shared-article grants:

```json
{
  "issuer": "https://desk.example.org/oauth",
  "resource": "https://desk.example.org/mcp",
  "shared_article_operations": false,
  "shared_article_history": false,
  "clients": [{
    "id": "editor-client",
    "name": "Editor client",
    "redirect_uris": ["https://client.example.org/callback"]
  }, {
    "id": "team-cli",
    "name": "Team command-line agent",
    "native": true,
    "redirect_uris": ["http://127.0.0.1/callback", "http://localhost/callback"]
  }]
}
```

Issuer and resource must use the configured admin origin with exactly `/oauth` and `/mcp`. The file
holds no client secrets: every client is public and uses the authorization code flow with required
S256 PKCE. A registered redirect is matched exactly, except that a client marked `"native": true` (an
installed application, RFC 8252) may use its loopback redirects on any port, as command-line agents
pick a free port at run time. Loopback redirects are accepted in production only for native clients.
The callback must use a different host from the Desk. Browsers share cookies across ports.
For a development Desk on `localhost:8080`, use a callback on `127.0.0.1` or `[::1]`.
The clients list may be empty: agents can also identify themselves with a
[client ID metadata document](#agents-that-identify-themselves) the site fetches, or—when explicitly enabled
in **AI & Agents › Agent settings › Local client registration**—register via loopback-only RFC 7591 dynamic client
registration (`POST /oauth/register`).

Every configuration offers the agent scopes, refresh tokens and client ID metadata documents; the
`agents` [built-in module](themes-and-modules.md#built-in-modules) decides whether any agent may connect; while it is off, `/mcp`, `/oauth/*` and the OAuth well-known documents answer 404 `module_disabled`. The authorization server metadata
advertises `refresh_token` and `client_id_metadata_document_supported`, and an unauthenticated
`/mcp` request answers 401 with `resource_metadata` and the agent `scope` list in
`WWW-Authenticate`. The protected resource metadata names the same list in `scopes_supported`, so a
client may request everything either one offers. The shared-article scopes are accepted but not
advertised; see [Shared-article grants](#shared-article-grants). The protocol rejects requests from
cross-origin browser JavaScript; a browser may navigate across origins to the authorization landing
and the client's callback.

Initialize or change the active configuration with the current generation, then restart each serving
process with the same file. For example:

```sh
pressprout remote-mcp status --site-id <site-uuid>
pressprout remote-mcp configure --site-id <site-uuid> --expected-generation <generation> --config-file <path>
pressprout serve --remote-mcp-config-file <path>
```

`configure` advances the durable generation even when restoring an earlier file. Existing requests,
grants and agent connections no longer work. A serving process starts the remote feature only when
its validated file matches the active stored fingerprint; it does not activate or rewrite
configuration at startup. Setting `shared_article_operations` to true adds the shared-article scopes
`article:full-read` and `article:save`, and `shared_article_history` adds `article:history`. Restart
all processes after changing configuration. `remote-mcp disable` takes the site ID and expected
generation and immediately invalidates the old generation. The separate
`--remote-mcp-allow-loopback-http` serve flag and `--allow-loopback-http` configure flag permit an
HTTP loopback desk origin for local development; do not use them for remote deployments.

### Re-enabling agents after a database restore

`pressprout restore` intentionally disables Remote MCP (`enabled = false`), revokes all existing
agent OAuth connections, and disarms personal integration keys so clients connected to a source
environment cannot replay writes against a restored copy. When starting a restored installation:

1. Check the current generation: `pressprout remote-mcp status --site-id <site-uuid>`
2. Explicitly activate Remote MCP for the restored epoch:
   `pressprout remote-mcp configure --site-id <site-uuid> --expected-generation <generation> --config-file <path>`
3. Restart `pressprout serve` and have users reconnect their AI clients in **AI & Agents › Connected agents**.

## Tool discovery

A client reads the whole tool list before its first call and again in every session. Connect new clients to
`/mcp?profile=start`: it lists the 17 tools that agents use most and three that reach all others.

| Tool | Use |
| --- | --- |
| `find_tools` | Without arguments, the names of all other tools of this connection. `query` searches names and descriptions, `names` returns the complete description and input of up to 12 tools |
| `use_read_tool` | Calls a found tool that only reads, with `name` and `arguments` |
| `use_write_tool` | Calls a found tool that changes something. It is a tool of its own, so that a client can still ask its person first |

Rights, checks, answers and the approval inbox are the same as for a direct call. The connection finds only tools
that it may use. `/mcp` keeps the full tool list, and existing connections do not change. To focus on one workflow
without configuring headers, use `/mcp?profile=editorial`, `/mcp?profile=builder` or `/mcp?profile=ops`.
The URL overrides `X-Pressprout-MCP-Profile`. The OAuth resource identifier remains
the origin plus `/mcp`. Prompts reflect the tools available on this connection.

## Agent connections

An agent connection acts for one user. Its rights on every call are the user's current role
capabilities intersected with the scopes the user granted, inside the user's language limit if the
grant has one. A role change, a removed capability or a narrowed language applies to the next call.

**Who may connect.** Three things must hold, and the server checks them again on every call:

1. The `agents` module is on in **Settings › Modules** (it needs the `api-keys` module). It is off on a
   new site. Turning it off ends every live connection for good; turning it on again does not revive
   them. Only a user with the settings capability changes it, or an operator with
   `pressprout module enable --module agents`. Removing a host, or turning off the any-client
   option, likewise ends the connections it no longer allows.
2. The user's role holds the **Connect AI agents** capability (`agents`). The built-in admin role holds
   it; editor, publisher and translator do not. A custom role may include it. It is separate from
   editing rights and is never an OAuth scope or part of a personal key.
3. The agent is allowed: a client in the configuration file, or an agent whose client ID metadata
   document host is on the site's allowlist (see below).

**Scopes.** The scopes are the thirteen area capabilities: `content`, `seo`, `publish`, `media`, `menus`,
`taxonomy`, `discussion`, `forms`, `themes`, `analytics`, `downloads`, `users` and `settings`. An agent
usually asks for all of them; the consent screen lists them, enables only those the user's role can
give, selects none, and the user chooses. The agent receives the operations whose capability both the
role and the granted scopes hold; tools the connection cannot use are not listed. `content`, `seo` and
`publish` include viewing drafts, `content` includes editing one's own articles, and `publish` includes reviewing
and trashing. A person who holds only one of these smaller rights is offered the area, and the connection gets just
that right. So the agent of a translator who may view English and write Japanese reads the English original, and the
agent of an author edits that author's articles only. A refresh request
may name fewer scopes, which narrows the connection for good.

**Consent.** The agent opens the authorization URL. The landing page asks the user to continue to the
desk, where they sign in if needed and see the agent's name, how it identified itself, where it
returns (with a note when that is a local address on the user's computer), the requested scopes and
the lifetime. The request expires after five minutes and an authorization code after one minute.

**Lifetime.** A connection lives for the site's connection lifetime from approval, refreshes
included: eight hours until an administrator sets another under **Connection lifetime in hours** in
Agent settings, from 1 to 8760 hours (365 days). A shorter lifetime also shortens live connections and
holds at every call; a longer one applies to connections approved afterwards. An access
token lasts at most 15 minutes. Each refresh rotates the refresh token; presenting a refresh token
that was already used revokes the whole connection, since someone else holds a copy. A replayed authorization code revokes the connection it opened. A connection
ends earlier when the user signs out everywhere (**Sign out everywhere else**), when the user's credentials
change (password, recovery, authenticator or role change), when the user or a user manager revokes
it, when the `agents` module is turned off or the agent's host is removed, and when the configuration
generation changes or a backup is restored. Session expiry alone does not end it, and neither does
signing out of the desk in one browser: a connection may last up to 365 days and has its own revoke.

**Connected agents.** The desk screen lists the user's connections with their scopes, status, start,
end and last use, and revokes them. A user with the users capability sees every connection on the
site and may revoke any.

**High-impact changes wait for a person.** An agent's `publish`, `unpublish`, `schedule`, `cancelSchedule`,
`trashArticle`, `purgeCache`, `saveSiteDesign`, `createContentType`, and `updateContentTypeSchema` calls
create a request in the desk **Approval inbox** instead of running directly (unless an administrator enabled
direct execution for that connection). The tool returns `{"status":"pending","request_id":...}`;
`get_approval_request` reports `pending`, `unconfirmed`, `approved`, `rejected`, `failed` or `expired`.
An `unconfirmed` request has an approver and no recorded result. Check the target before retrying an interrupted request.
The request becomes `approved` only after successful execution has been recorded. A
user who holds the operation's capability approves or rejects it. Approval runs the operation with the
approver's own desk authority and the request's exact arguments, so review approval of the exact revision,
version checks and every other native rule apply; if the target changed since the request, the approval fails
and the agent asks again. An agent may ask to publish or schedule only the current draft revision. A request to
publish, unpublish, schedule, cancel a schedule or trash is tried and taken back before it is queued: what cannot
work now is refused at once with the field and the reason, for example a taken path, an empty required field, a
canonical target that is offline or an article that is not published. A schedule is tried by the rules of a
schedule, so its path and canonical target may still become free before it is due. Its path can never belong to
another garden. A change of a content type is compared with the current type in the same way, and the answer names
the field that stands in the way. The settings of a site design are checked, and nothing is installed. Revoking a connection expires its waiting requests. A request waits seven days. A user who holds the
`users` and `publish` capabilities site-wide may let one connection run these operations directly
(**Allow publishing without approval** on Connected agents); the user still needs the relevant capability and
scope. There is no MCP tool for theme activation, so none reaches the inbox.

**Attribution.** Drafts an agent creates or saves record the agent's name with the revision. History
shows "Claude, on behalf of Olena", and revision summaries carry `editor` and `agent_name`.

**Agent tools.** Besides the catalogued site operations below, an agent connection offers domain-grouped tools
gated live by the caller's role capabilities, OAuth scopes, locale restrictions, and enabled built-in modules
(personal keys receive reads and private draft-only tools, never public-affecting mutations):

- **Editorial & Media workflows:** `get_article`, `save_article`, `create_preview_link`, `upload_media` (up to
  the site's MCP chunk limit, 4 MiB decoded by default, configurable up to 32 MiB in **Settings › Limits**), `upload_media_chunk` (up to the site's upload limit, 128 MiB by default, in ordered parts), `read_media_file`
  (returns an MCP image preview for raster images by default under `format="auto"`, or chunked original bytes with `format="bytes"` up to the configured read chunk limit, 512 KiB default), `import_media_from_url` (up to the site's upload limit over public http(s) within the configured MCP request timeout, 60 seconds default, private IPs/redirects refused; large-payload calls allow 4 concurrent slots per process by default, configurable up to 32),
  `create_image_generation` / `get_image_generation` / `cancel_image_generation` (only with media for the whole site), `set_media_editorial`,
  `set_featured_rendition`, `set_inline_rendition`, `set_public_video`, `get_video_companions`, `set_video_companions`
  ([public video](storage.md#public-video)), `list_media_version_usage`, `list_expiring_media_rights`,
  `get_writing_guide`, `set_writing_guide`, `list_quality_queue`, `list_article_quality_findings`,
  `check_article_quality`, `get_article_quality_policy`, `set_article_quality_policy`,
  `list_editorial_calendar`, `count_articles_by_type`, `list_recent_edits`, `list_article_reference_usage`.
  For a language-scoped credential, `list_quality_queue` defaults to that language and rejects requests for another.
- **Site structure, schemas, design & forms:** `get_page_tree`, `place_page_tree_node`, `remove_page_tree_node`,
  `list_site_sections`, `get_site_section`, `save_site_section`, `delete_site_section`, `list_block_patterns`,
  `get_block_pattern`, `create_block_pattern`, `rename_block_pattern`, `delete_block_pattern`,
  `list_reusable_sections`, `export_schema`, `create_content_type`, `update_content_type_schema`,
  `set_type_settings`, `list_theme_releases`, `get_theme_selection`, `get_site_design`, `save_site_design`,
  `define_field_group`, `list_option_pages`, `get_option_edition`, `save_option_edition`, `get_permalink_bases`,
  `save_permalink_bases`, `get_operational_settings`, `list_public_forms`, `save_public_form`,
  `delete_public_form`. The [form list](platform-services.md#mail-and-forms) respects the credential's language on every page. Deleting requires the `key` and `expected_version` from `list_public_forms` and fails if the form has retained submissions.
- **Redirects & 404 triage:** `list_not_found_report`, `list_article_redirects`, `set_article_redirect`,
  `delete_article_redirect`, `set_prefix_redirect`, `remove_prefix_redirect`.
- **Operations, diagnostics, queue, webhooks, mail, downloads & backups:** `list_diagnostic_logs`,
  `list_diagnostic_traces`, `get_diagnostic_trace`, `get_cache_stats`, `purge_cache`, `list_audit_log`,
  `get_queue_overview`, `list_queue_jobs`, `get_queue_job`, `retry_queue_job`, `run_scheduled_task_now`,
  `list_webhooks`, `create_webhook`, `test_webhook`, `list_webhook_deliveries`, `get_mail_health`,
  `list_mail_queue`, `list_mail_templates`, `get_mail_template`, `save_mail_template`,
  `preview_mail_template`, `send_test_email`, `list_download_packages`, `get_download_package`,
  `create_download_bundle`, `create_download_package`, `add_download_file`, `set_public_download`,
  `get_download_statistics`, `list_backups`,
  `create_backup`, `get_backup_job`, plus opted-in compiled module jobs (`mcp_expose: true` on
  `pkg/extension.JobSpec`, registered as `module_<job_id>`).

For `list_queue_jobs`, `list_audit_log` and `list_backups`, pass `next` as `before` with the same filters to read older entries.
The page tree resource and `get_page_tree` return the full hierarchy and a page of unplaced groups.
Pass `tree.outside_next` as `outside_after` to `get_page_tree` to continue. Stop when the response omits the cursor.

For `list_webhooks` and `list_mail_templates`, pass each response's `next` value as
`after` until the response omits `next`. The mail catalog repeats notification
metadata on each page. Combine the `saved` entries by notification key before
deciding that a locale uses its built-in text.

### MCP Resources, Prompts, Tool Profiles & Observability

- **MCP Resources (`resources/list`, `resources/templates/list`, `resources/read`):** Permission-fenced live
  JSON resources include `pressprout://site/overview`, `pressprout://types`, `pressprout://types/page/{after}`, `pressprout://types/{id}/schema`,
  `pressprout://writing-guides/{locale}`, `pressprout://page-tree`, `pressprout://articles/{id}`,
  `pressprout://diagnostics/logs`, and `pressprout://queue/overview`.
  The overview's `content_types_next` and the type list's `next` are complete resource URIs.
  Read the returned URI to get the next page until no URI remains.
- **MCP Prompts (`prompts/list`, `prompts/get`):** Curated workflow prompts: `draft-article`,
  `translate-article`, `seo-audit`, `triage-404s`, and `site-health-check`.
- **Tool Profiles (`X-Pressprout-MCP-Profile`):** Clients with tight tool-list budgets may send an optional
  `X-Pressprout-MCP-Profile` header (`editorial`, `builder`, `ops`, or default `all`) to narrow the advertised
  tool list to a single workflow group.
- **Observability:** Every `tools/call`, `resources/read`, and `prompts/get` records a request trace in
  **Tools › Diagnostics** (`MCP` method), logs failures and tool errors to **Errors & Warnings**, and updates
  `pressprout_mcp_calls_total` and `pressprout_mcp_errors_total` on `--ops-listen /metrics`.

### Opt-in loopback-only dynamic client registration

Native desktop and CLI clients that do not yet support Client ID Metadata Documents can register at
`POST /oauth/register` when an administrator turns on **Local client registration** in **AI & Agents › Agent settings**
(off by default; schemas 354–355). When enabled, `/.well-known/oauth-authorization-server/oauth` advertises
`registration_endpoint`. Registration strictly enforces public PKCE-only clients
(`token_endpoint_auth_method: "none"`), loopback redirect URIs only (`http://127.0.0.1`, `http://[::1]`, or
`http://localhost`), rate limiting, and a per-site cap of 128 registrations. A new registration
expires after ten minutes. At capacity, a new registration can replace an unapproved one.
Interactive consent retains the client for 30 days. Turning the setting off revokes existing
dynamically registered connections.

### Agents that identify themselves

Many agents identify themselves with a client ID metadata document: their client ID is an https URL
whose JSON document names the agent and its redirects. The site fetches such a document only when
the `agents` module is on and the document's host is on **Allowed agent hosts** in Agent settings (or the
operator chose **Allow any agent with an https client ID metadata document**, which is not
recommended). Hosts are lowercase names such as `claude.ai`, matched exactly, at most 32. The fetch
goes only to public addresses, follows no redirect, reads at most 8 KiB within ten seconds and keeps a
validated document for ten minutes. The document must describe a public client (`token_endpoint_auth_method`
absent or `none`, no secret) using the authorization code flow; loopback http redirects in it make the
agent native. When an agent's host is not allowed, the authorization page names the host so an
administrator can add it.

### Limits and storage

The authorization endpoint admits at most one request per second per serving process, and the site
retains at most 1,000 pending requests. A user may hold 25 live agent connections and a site 1,000;
ended connections stay listed for a week. A connection may have 50 waiting approval requests and a site
1,000.

Requests that may carry or return a whole article take turns, to bound memory. A connection or
personal key that may create drafts, save menus or upload media, and a native shared-article grant,
need the serving process's one large-payload slot for every tool call and for any request body over
64 KiB. A call that finds the slot taken waits up to ten seconds, then gets 503 `busy` with
`Retry-After`. Initialization and tool listing do not use the slot, so a client may send them while a
call runs.

The server announces no tool list changes: every request stands alone, so a client reads the list
again to see a role change. It offers tools without `listChanged` and answers a `subscriptions/listen`
request at once instead of holding a stream open.

The database stores digests of codes, browser flow credentials, access and refresh tokens;
logs never contain them. Restore revokes every agent connection, expires waiting requests and disarms
the remote configuration until the operator configures it again. Schemas 321–330 add the agents
capability bit, drop the per-operation site grants of schemas 299–302, widen pending client IDs for
metadata document URLs, and add agent settings, connections, refresh tokens, approval requests and the
revision agent name. Downgrades refuse while agent data remains. Schema 338 adds the connection
lifetime. Older binaries assume eight hours, so its downgrade refuses while a live connection lasts
longer; setting the lifetime to eight hours shortens them first.

A connection's tool results go to the model its client chose. Treat draft content, comments, imported
files and client output as untrusted data. See the
[MCP authorization specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)
and [Streamable HTTP requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http).

## Shared-article grants

The older flow shares one saved article. The editor signs in, reviews the client, account, resource
and redirect, selects a saved article and selects fields before allowing or denying. The approval is
tied to that desk session and article revision. A granted connection lasts at most 15 minutes from
approval and never outlives its approving desk session. Logging out, account recovery, permission
changes, an external saved revision change, explicit revocation or expiration stop it earlier. Only
clients in the configuration file can use it. The desk's Connected clients screen lists these
connections. The site retains at most 1,000 of them; expired ones are reclaimed in bounded batches.

Discovery does not list this flow's scopes, so set them in the client: `article:text`, `article:seo`
and `article:media`, plus `article:full-read`, `article:save` and `article:history` where the
configuration enables them. `article:save` and `article:history` need `article:full-read`. One request
names one kind of scope. The authorization endpoint refuses a request that mixes these with agent
scopes, or that asks for them as an agent named by a client ID metadata document, and its page says
which rule the request broke.

## Editing a site article

**Agents get short answers.** An agent pays for each answer it reads, and again at every later step, so an
agent connection (not a personal key) gets compact forms:

- `listArticles` gives ID, type, language, title, path and a `state` unless the article is simply published.
  `public_urls` has the public address of each garden; an article's address is that plus its `path`, or its own `public_url` when it has one.
  `"view": "full"` returns every member.
- In every list, members that all rows share stand once, in `every_item`.
- `get_article` answers with `"view": "content"` by default, and `save_article` with a short receipt. IDs of
  values, rows and blocks are written as their last eight characters. They stay the same when the article changes,
  and `value_id`, `parent_value_id`, `after`, `before`, `remove_values` and `block` accept them in both forms. An ID
  whose end is not unique in the article keeps its full form. IDs of articles, files and terms are always complete.
- `typeSchema` answers with an outline: one line for each field with key, ID, kind and limits. `field_id` accepts
  the short IDs of the outline. A type with more than 120 fields shows nested blocks closed; `under` opens one.
  `"view": "summary"` and `"view": "full"` return JSON.
- `get_page_tree` answers with one line for each page. A tree of more than 120 pages shows two levels, and `under`
  opens a branch. `"view": "full"` lists every language with its `content_id`.

Personal keys keep the complete forms as defaults, because programs read them. They may use the compact ones.

For targeted edits to custom fields and blocks, use `listArticles` to find the ID and call
`get_article` with `"view": "content"` (or `"block": "<block_id>"` for a single block, or
`"find": "<text>"` to locate matching values with snippets and `value_id`s). Use `"view": "summary"`
when you only need metadata and the `etag`. Then pass the returned `etag` as `if_match` and use
`changes.set_values`, `changes.add_values`, or `changes.remove_values` in `save_article`:

```json
{"content_id":"2e1db650-118b-43e0-8da1-22e703d19482","if_match":"\"7\"","changes":{
  "set_values":[{"value_id":"154144ca-0000-7000-8000-000000000001","text_value":"over 6 million awarded grants"}],
  "add_values":[{"field_id":"7431e3cc-0000-7000-8000-000000000002","parent_value_id":"342e5891-0000-7000-8000-000000000003","after":"154144ca-0000-7000-8000-000000000001","text_value":"New note","children":[]}],
  "remove_values":["9a0b8e5c-0000-7000-8000-000000000004"]
}}
```

- `set_values` updates existing scalar values in place by `value_id` while leaving all untouched
  values unchanged byte-for-byte. Pass `null` for the matching typed value key (or `"clear": true`)
  to clear an optional field.
- `add_values` inserts new scalar values or container blocks with nested `children`; the server
  derives `kind`, `state` and `layout` from the schema and allocates `value_id`, `row_id` and
  `ordinal`. Use `after`, `before`, or `position` (`"start"` or `"end"`, default `"end"`).
- `remove_values` deletes each target value and all its descendants.
- `set_values`, `add_values` and `remove_values` cannot be combined with `values` in the same call.
  The same three keys are accepted by the HTTP `save` operation (`PUT /api/v1/content/{id}`).

A partial save returns a compact `summary`, the new `etag`, and (when custom field values were
patched or allocated) `updated_values`, `added_values` with server-allocated IDs, and
`removed_count`. Omitted fields remain unchanged. Providing `body`, `values` or `term_ids` replaces
that entire field; omitting `value_id` (and `row_id`/`ordinal`) on newly added items in `values`
allocates them automatically while preserving existing `value_id`s. Send `[]` to clear a list.
Use either `changes` or `draft` in a save.

For a complete edit, call `get_article` with `"view": "full"`. When `can_edit` is true, copy the
returned `article` object into `save_article.draft`, change only the fields you intend to edit
and send its `content_id` as the outer `content_id`. Copy the exact `etag` string, including
the quotes inside it, into `if_match`. The saved article and its new ETag come back together.

The writable keys are `title`, `slug`, `body`, `values`, `term_ids`, `layout_key`,
`featured_image_version_id` and `module_overrides`. Status and publication metadata may be
echoed unchanged. Preserve the complete document, term list and custom fields. Omit a featured
image to keep it or send null to clear it. A conflict calls for reading the latest draft and
reapplying the edit. Saving never publishes.

The text result remains available to every client. Article edit errors also include
`structuredContent` with a code and retry guidance. For `invalid_input`, correct the
reported JSON pointer when present. For `stale_version`, read the current draft before
applying changes. For `unknown_outcome`, check whether the change already took effect
before sending another write.

## Native saved-article tools

With the deployment opt-in enabled, a client may request article:full-read and optionally article:save.
Save requires full-read. Both consent choices default off; the user selects a saved article and
explicitly approves the requested privileges. Full read exposes the same body and actor-visible
structured fields as the native private article API. It does not grant
private module aggregate access. A read-only owner can approve native full read, while draft save and
the legacy selected-field choices retain their respective live edit requirement. Explicitly requested
legacy choices may be combined with the new scopes; unrequested choices cannot be added at approval.

Retained history additionally requires shared_article_history: true (which requires
shared_article_operations: true), an explicit article:history request, and full-read plus history
consent. Both absent and false keep the previous configuration fingerprint. Existing grants gain no
history access. A read-only owner may approve history. History adds list_article_revisions with
optional positive before and limit from 1 to 100 (default 20), and get_article_revision with a positive
revision. Both use only the selected article. Lists return native summaries with an exclusive next
cursor; details return the retained native snapshot with today's private field projection and no
current-draft etag. The latest retained revision may contain the current body. These tools grant no
restore, private-media delivery or referenced-article read access.

The new tools are get_saved_article (empty argument object) and save_draft. The read result is one JSON
text object containing article and its strong etag. Copy that exact etag into the save tool's if_match
string. Supply the edited article as `draft` or pass just the fields to edit as `changes`, as in
[editing a site article](#editing-a-site-article). There is no model-supplied site, actor or article
selector. The same native parser, field merge, current role/schema projection, layout validation and
version CAS used by Desk govern the save. New references stay within the selected article's scope;
private-media selection is not inherited from an operator owner. Existing unchanged references retain
the native draft rules. The tool cannot create, translate, publish or restore an article.

A successful save advances only that grant's selected version and revision in the same transaction
as the immutable native draft. It never extends the original 15-minute/session deadline. The client
can read its own save. A Desk edit or another grant's save invalidates the old binding and requires
fresh consent. Legacy-only grants never acquire full read/save and never follow later revisions.
Their read_draft projection and list_cover_images eligibility remain unchanged.

A stale version is not a request receipt. A lost response or release failure can follow a committed
save, so do not blindly retry a write. Re-read through the same connection when it remains valid and
review the saved state; an externally invalidated connection requires fresh consent. Credential,
complete live grant, active schema, article binding, config generation, expiry and restore epoch are
rechecked immediately before private output. That fence cannot retract network bytes already sent.
OAuth consent grants authority for the connection; it is not per-call human confirmation of a model's
proposed edit. API keys are never accepted at /mcp, and the native OAuth bearer is not a general REST
admin credential. These two tools cover native article read/save; history and site analytics
have their own operations described in this guide.

Native grants share the single large-payload slot described under
[Limits and storage](#limits-and-storage); legacy-only grants retain their 128 KiB input limit and
existing bounded admission. Native input is bounded by the
native draft envelope (about 60.8 MiB plus 64 KiB JSON-RPC framing), and native article output by its
existing roughly 70.8 MiB bound before SDK escaping. The tools return one JSON text representation,
without duplicating the article in structuredContent. JSON escaping and several live input/output
buffers still require substantial memory. An optimized maximum-input benchmark allocated roughly
64 MB and peaked near 192 MiB in its container; a synthetic maximum escaped SDK response allocated
about 1.54 GB per operation and peaked near 1 GiB. These isolated measurements are not a full-host
peak-memory guarantee: provision additional headroom beyond that response peak. The single active
slot bounds concurrency, not the memory required by one request.
Serving instances have independent admission slots, while the persisted authorization quotas remain
shared per site. Batches and overlong encoded JSON-RPC IDs are refused before the native SDK body
path. Client compatibility still requires the documented pre-registration and stateless transport.

Grants have closed legacy-v1 and native-v2 shapes, plus explicit history-v3 grants. Legacy
scopes keep their original meaning. Restore verifies the grant format/scope/binding and
then disarms its configuration generation and copied issuing sessions before release. Reusing the
old configuration fingerprint in a later generation cannot reactivate an old token.

## Site operations

An agent connection or a personal key used over MCP gets the site tools whose machine operation it may run: the analytics, discussion, General date-convention, Reading, Search settings, media metadata, editorial collection and other tools listed in [Personal integration keys](personal-integration-keys.md#what-a-key-may-do) and below. Each operation names one capability; the connection needs it in both the user's current role and its granted scopes, and site-wide operations need a grant without a language limit. Tool names equal the API operation IDs. Each service resolves its own per-call targets and the live owner rules on every call, and discovery returns a private, zero-lifetime tool list that changes as the role does.

Analytics MCP tool names equal the existing API operation IDs. Report JSON content matches the native HTTP DTO. `getAnalyticsSettings` returns `{setting,etag}`; `setAnalyticsSettings` accepts `{if_match,not_found_monitor,excluded_ips?}` (omitting `excluded_ips` preserves saved entries) and returns that envelope. A stale write returns an error containing only `{conflict:true,etag}` after the same final authority check. A committed write whose reply cannot be safely released has an unknown outcome; read before retrying.

`exportAnalytics` returns structured CSV-equivalent `{report,from,to,columns,rows,total_rows,total_csv_bytes,next?}`, preserving native order, values and spreadsheet escaping. Optional initial arguments are `report` (default `days`), `from`, `to` (default the last 30 site-calendar days through today) and `limit` (1–100, default 100). Continue with `cursor` plus optional `limit`, without repeating filters. A page has at most 100 rows and 64 KiB of encoded cells. Every page checks the same full-transfer ceiling as HTTP CSV: 100000 data rows and 16 MiB. Continuations are bounded deterministic selectors, not credentials or immutable snapshots; calls re-read live counters and recheck authority. No arbitrary download URL or raw file bytes are put into tool context.

## Explicit discussion tools

An agent connection whose user and scopes hold discussion, or a personal key with discussion, gets the six discussion operations in [Personal integration keys](personal-integration-keys.md#what-a-key-may-do), including edition-targeted ones. Native selected-article formats 1/2/3 retain their original permissions.

`listDiscussion`, `getDiscussionPolicy`, `setDiscussionPolicy` and `moderateDiscussion` require `content_id` on every call. The consenting owner's live draft-read and discussion-moderation grants must cover that actual edition, including locale and content restrictions. A general grant never invents a selected article. `getDiscussionSettings` and `setDiscussionSettings` remain operator-only, with no article argument. Consent starts with no operations selected, and moderation consent explicitly states that approving a comment can make it public when the parent is eligible.

Tool names equal the native operation IDs. `listDiscussion` accepts optional `status`, `limit` and `after`, returning the native `{items,next?}` projection. Policy/settings reads return `{data,etag}`, where `data` is the native HTTP policy or rate-settings DTO. `setDiscussionPolicy` takes `{content_id,if_match,comments_open}`; `moderateDiscussion` takes `{content_id,comment_id,if_match,status}`; `setDiscussionSettings` takes `{if_match,client_limit,site_limit}`. Successful mutations return `{data,etag}` with the native updated DTO. `if_match` is one strong quoted native version. Stale mutations return an error containing only `{conflict:true,etag}` after a final authority check. All site/owner/credential identities are server-bound; extra or null arguments are refused.

Moderation's exact version-1 transition vocabulary is `approved`, `pending`, `spam`, `trash`. `post_trashed` remains available as a list filter only. Approval can make a comment public; it does not publish or restore the article itself. Native moderation/policy audits identify the real consenting actor. Private result delivery and mutation commit check live authority, real target and the earlier grant/session expiry. A lost or withheld committed reply has an unknown outcome: read before retrying. Visitor submission, editorial review comments and external plugin effects are outside these permissions.

## Explicit General date-convention tools

Agent connections and keys get `getGeneralSettings` and `setGeneralSettings`. Both require the owner's live settings capability without a language and the settings scope. Existing pending requests, approved grants and selected-article permissions remain unchanged.

`getGeneralSettings` takes `{}` and returns `{data,etag}`, where `data` contains only `version`, `time_zone`, `date_format`, `time_format` and `week_start`. `setGeneralSettings` takes `{if_match,time_zone,date_format,time_format,week_start}` and returns the same envelope. The administration email has no delegated input or output member: an `admin_email` argument is rejected even when null or empty. Delegated writes preserve its current stored value within the same locked native CAS transaction. Native Desk sessions retain email access and control.

The strong quoted `if_match` value is the native General settings version, including changes made by Desk. A stale tool call returns an error containing only `{conflict:true,etag}` after the final authority check. Native validation, no-op semantics and cache invalidation remain shared. Calls reject extra or null arguments. Commit and private release check the current issuing credential, operator rights, restore epoch and earlier grant/session expiry. A committed write whose reply cannot be released has an unknown outcome; read before retrying.

## Explicit Reading settings tools

Agent connections and keys also get `getReadingSettings` and `setReadingSettings`. Both require the owner's live settings capability without a language and the settings scope. The public host is bound by the serving configuration; arguments cannot select site/host identities or supply administration email. Existing pending snapshots, approved grants and selected-article scopes do not expand.

`getReadingSettings` accepts `{}` and returns `{data,etag}` with the native Reading settings DTO. `setReadingSettings` accepts `if_match`, required `default_locale` and `locales`, plus optional native `posts_per_page`, `feed_items` and `feed_content`. Locale entries require `locale` and may include `content_id`, `posts_page_id`, `site_title` and `tagline`. Omitting a homepage selects the locale archive. Omitted posts-page, branding and feed/page settings retain current values, resolved inside the locked CAS transaction; explicit `posts_page_id: null` clears that selection and empty branding strings clear their text. Other null values, unknown fields and duplicate members are rejected. New selections keep native public-host/locale validation and the posts-page `core/page` requirement. Target discovery requires its separate `listReadingTargets` permission.

A successful write returns `{data,etag}`. A stale strong `if_match` version returns a tool error containing only `{conflict:true,etag}` after the final authority check. Native no-op behavior, cache invalidation, issuing credential, operator rights, restore and earlier grant/session-expiry fences remain in force. A withheld committed reply has an unknown outcome: read before retrying. Reading arguments are bounded to the native 192 KiB; the shared MCP transport envelope permits 256 KiB, while other tool parsers retain their existing limits. This accommodates all 32 locale profiles even with escaped supplementary Unicode.

## Explicit Reading target discovery tool

`listReadingTargets` independently delegates the native homepage/posts-page picker. It requires the settings scope and the owner's live settings capability without a language; existing `getReadingSettings` or `setReadingSettings` grants do not expand. Its host is fixed by the server. The tool accepts required `locale` and optional `q`, `after`, `limit`, `kind` and `content_id`. Unknown or null arguments, duplicate JSON members and caller site/host or administration-email fields are refused.

The native query grammar is preserved: empty `q` is allowed; `kind` can only be `posts-page`; a nonzero `content_id` cannot combine with `q` or `after`. UUID continuation uses `after`; page size defaults to 50 and positive values above 100 are clamped to 100. Search reads published revisions. Results include only current public, untrashed publications on the configured host in the requested canonical locale; posts-page candidates additionally require exact `core/page` identity.

The result is the native `{items:[{content_id,title,path}],next?}` projection, without the settings `{data,etag}` envelope. Items follow ascending content-ID order. Each response has at most 100 items plus one selection lookahead and at most 1 MiB of encoded JSON. Every bounded result is encoded and checked against current issuing credential and operator authority before release; revocation, demotion or restore prevents later release. Picker calls retain their own 64 KiB argument-parser bound.

## Explicit editorial collection discovery tools

`listArticles` and `listArticleFilters` need a draft-reading scope (content, seo or publish) and the owner's current draft-read grant. They do not reuse or expand selected-article grants. The owner's language and a personal key's language both apply. General OAuth collections use the real consenting actor and live owner restrictions; they never fabricate a selected article.

`listArticles` accepts the native collection filters and returns the native typed page directly. Without `page`, use `after`, `limit`, optional `q`, `type_key`, `locale` and `state` (`active`, `trash` or `redirect-destinations`). Supplying `page` selects numbered mode with optional `per_page`, `status`, `author`, `category`, `month`, `orderby` and `order`. Mixed pagination is rejected. Native Trash/redirect-destination reads additionally require current publication rights. `listArticleFilters` accepts `type_key` and `locale` and returns the same scoped counts and choices as Desk. Mine counts use the consenting actor. No `{data,etag}` envelope is added to these native list/filter DTOs.

Tool arguments have a separate 64 KiB bound and reject unknown fields, nulls, duplicate members and caller-supplied identity or role fields. Results retain native pagination and field visibility; bounded child hydration refuses oversized responses rather than dropping metadata. Encoded responses have an 8 MiB ceiling. Every private page and filter result is encoded before a final current-credential, owner-rights, expiry and restore fence. These are current queries, not immutable snapshots or exports. Collection consent grants no creation, save, publish, scheduling or lifecycle mutation.

## Verify the integration

Run the native authority, consent and populated restore contracts with
`pwsh -File scripts/test-storage.ps1 -RemoteMCPOnly`. The native shared read/save, concurrency
and dump/restore contracts use `-MCPSharedDraftsOnly`; use
`-MCPSharedDraftsPart storage` for the SQL subset or `app` for the HTTP/protocol subset. Use `-Engine` and `-Line`
to select a supported database family and version line.

After building Desk with its locked dependencies, run
`node --test test/remote-mcp-host.integration.mjs` from `admin/`. The browser
contract builds the stock executable from the published dependency pins with
Go workspaces disabled. It requires cached Go modules and Docker images plus
installed Chrome; `PRESSPROUT_BROWSER_CHANNEL` can select another installed
Playwright browser channel. It creates and removes an isolated PostgreSQL site
and checks cross-site navigation, explicit consent, scope reset, the request
body deadline, immediate revocation and Arabic RTL. It does not connect a real
agent account or publish a site.

## Explicit Search settings tools

agent connections offers `getSearchSettings` and `setSearchSettings` only
through fresh exact requests and explicit approval. Both require the consenting
owner's current settings capability without a language. Existing grants and pending operation
snapshots gain no new authority. The publication host and immutable runtime
profile are server-bound.

`getSearchSettings` takes `{}` and returns `{data,etag}` with the complete native
Search settings DTO, including desired policy, effective mode, approved runtime
profile fingerprint/model/dimensions and current per-language index readiness.
These checks perform no embedding inference; readiness does not establish model
health. A missing runtime reports the native `runtime_unavailable`/keyword state.
Provider origins, database details, credentials and administration email are absent.

`setSearchSettings` takes `{if_match,mode,profile_id?}` and returns the same
envelope. Modes are `runtime`, `keyword` and `hybrid`; hybrid requires the exact
fingerprint provisioned by this server, while the other modes use an empty or
omitted profile ID. A profile change cannot silently approve a different model.
The tools cannot install models, alter dimensions or provider configuration,
rebuild indexes, supply site/host selectors or change public search queries.
Arguments retain the native 1 KiB bound; replies are bounded to 16 KiB. Unknown
fields and duplicate JSON members are refused.

A stale strong `if_match` returns only `{conflict:true,etag}` after checking current
authority. Native no-op versions and profile validation remain shared. The
issuing credential, live operator grant, restore epoch and earlier grant/session
expiry are locked through the native CAS and checked again before private output.
A committed write whose reply is withheld has an unknown outcome: read before
retrying.

## Private media metadata

`listMedia` and `listMediaVersions` are independent, read operations for the operator's private media metadata. They require the owner's current media capability, which may be narrowed to a language or content type, and show the files of the owner's gardens. `listMedia` accepts optional `before`, `limit`, `view`, `type`, `month`, `unattached` and `prefix`; `listMediaVersions` requires `file_id` and accepts the same filters except `view`. The site is fixed by the connection, pages contain at most 100 rows, and continuation uses the native `next` version ID. Unknown or null inputs are rejected. The results contain metadata, not private file bytes or previews, and are fenced before release.


## Explicit navigation menu tools

`listNavigationMenus`, `getNavigationMenu` and `saveNavigationMenu` require the owner's current menus capability without a language and the menus scope. The connection fixes the site; `locale` and, for detail/save, `key` are per-call inputs. The list accepts optional `after` and `limit` and returns the native keyset page. A valid unsaved detail has version zero. Detail and successful save return `{data,etag}`; save requires `if_match`, `entries`, and an optional `name`. A stale save returns only `{conflict:true,etag}` after the authority fence. Entry validation, locale target locks, menu audit, versioning and public invalidation are shared with the native menu. A withheld save receipt means the outcome is unknown; read before retrying. Delete and location assignments are not exposed by these tools.


Navigation list/detail arguments retain the 64 KiB parser limit. Only `saveNavigationMenu` accepts a native menu body up to 2 MiB plus 64 KiB of JSON-RPC framing, behind the authenticated native-document slot and bounded envelope check. Other tool parsers keep their own limits. Menu output is limited to 4 MiB and rechecks authority before reporting an encoding or size error.

MCP menu audits attribute the native save to the real locked consenting account. Only transaction-body conflicts with acknowledged rollback can retry; an unacknowledged COMMIT or rollback returns an explicit unknown outcome and never causes an automatic menu save replay. Native validation, authorization and confirmed rollback refusals retain their existing results.


## Explicit draft creation tool

An agent connection whose user and scopes hold content can run `createDraft`. Existing selected-article grants and `save_draft` never gain creation. The tool accepts the same typed `CreateDraft` object as `POST /api/v1/content`, including explicit `type_id` and `locale` (an omitted or null `body` starts an empty draft; a refused call names the fields to check), and returns one JSON text representation of the native, field-projected Article receipt. It does not publish, translate, grant access to other articles or add a caller-selected identity/actor/site.

The owner's current capabilities, actual site type/schema, locale, reference scope and active-theme layout rules govern creation. New private-media selection is not inherited from an operator owner. Credential/grant/session expiry, revocation and restore are checked while the new identity is committed, then again against its real target and current schema before the receipt is released.

Authenticated grants containing `createDraft`, `createTranslation`, `convertHTMLFragment` or `saveNavigationMenu` enter one shared native-document slot and native JSON-RPC envelope validation before the SDK reads the body. Mixed grants use the largest required request ceiling and acquire that slot only once. Its argument ceiling matches native draft creation (the field document plus native editor document and 1 MiB framing allowance); the common envelope adds at most 64 KiB. Other tools retain their own smaller argument parsers. Native response bounds remain the same as article read/save.

This tool is non-idempotent. It has no replay token; an uncertain commit or lost/rejected receipt may still have created a draft. Check the article list before another creation call. Legacy selected-article tools retain their original body admission and authority paths.

## HTML fragment conversion tool

An agent connection or personal key whose user and scopes hold content can run `convertHTMLFragment`. It takes the same `{html, images}` object as `POST /api/v1/content/html-conversion` and returns the same JSON: a native `body`, every image with its alt text and caption, and the markup left out with the block index where it stood ([contract](publishing.md#html-fragment-conversion)). It saves nothing and is classified as a read, so a personal key can use it over MCP, and a language on the account or key does not limit it; the `createDraft` or draft save that stores the body applies the language, type and reference rules. Mapped images must be editor-shared image versions; private versions are refused even for an operator. Arguments are bounded by the HTTP request limit of 4 MiB, plus the 64 KiB envelope. The credential is checked again before the result is released.

## Exact type and schema discovery tools

`listTypes`, `typeSchema` and `listEditorialModuleFields` are separately approved editorial reads. `listTypes` accepts optional `after` and `limit` using native type UUID pagination. The other tools require `type_id`; `typeSchema` returns `{data,etag}` and module-field discovery returns `{items}`. Draft-read rights are required, with edit rights also required for module-field discovery. The live account's language restriction applies on every request. Selected-article access is limited to that article's type; an exact key type also applies before pagination. Schema definitions follow the native field-visibility projection, including hidden pending-update suppression. Credential, selected-object and schema-policy changes fence private output; no field values, schema edits or module configuration are exposed.

Module-field receipts recheck the exact compiled declarations and every relevant package’s activation state and generation. Disabling, replacing or re-enabling a module before release invalidates a prepared response.


## Translation discovery tool

`listTranslations` is a separate exact per-call read; it takes `content_id` and optional `after` and `limit`, returning the native `{items,next?}` page. The first page also has `translatable_locales`, the languages of the garden in which the owner and the scopes of the connection may add a version; languages that have one already are included. The current owner must be able to read the source, and the owner's language restriction applies to the source and siblings. This permission does not create or publish translations, and legacy selected-article permissions do not imply it. Responses are bounded and fenced against credential, owner and source changes before release.

## Explicit publication tools

`publish` and `unpublish` need the publish capability in the user's role and the connection's scopes; from an agent connection without direct execution they become approval requests. Each accepts `content_id` and a strong `if_match`; `publish` additionally requires `revision`, `path` and `visibility` (`public` or `private`). They use the owner's current article read and publish permissions and the same native publication and review rules. Their JSON result is the native field-projected article receipt. These permissions do not grant password management or settings changes.

An uncertain commit or a withheld receipt can mean the publication changed. Inspect the article before retrying. A stale version is reported only after checking current authority, as are data-dependent rejection categories.


## Navigation location and deletion tools

`getNavigationLocations` takes `locale` and returns the native typed location/theme view. `assignNavigationLocations` takes `locale` and a required `assignments` array, with the same partial native last-write-wins rules and no `if_match`. Arguments are limited to 32 KiB; named locations are unique, menu keys resolve inside the fixed site and locale, and an empty menu key clears one assignment. The current theme's declarations are metadata, not a restriction on retained or new location keys. The serving Desk binds the repository; callers cannot supply theme, host, site or filesystem selectors.

`deleteNavigationMenu` takes `locale`, `key` and the exact strong `if_match` ETag. A stale result exposes only `{conflict:true,etag}` after authority fencing. Success returns `{deleted:true}` and performs the same native cascade, public invalidation and real-owner audit tombstone as HTTP 204. There is no implicit read, save, assignment or theme-management permission. Read/delete arguments retain 64 KiB; the existing shared native-document admission gate is unchanged.

All three permissions require the owner's current menus capability without a language and the menus scope. Location metadata is bounded to 4 MiB and checks the resolved immutable theme reference/generation, including missing/fallback availability transitions, with live credential authority before output or size/encoding errors. Writes retain credential/restore/expiry locks through commit; OAuth uses the earlier grant/session deadline and its actual consenting actor. An unacknowledged commit or rollback, or an unreleasable committed receipt, returns an explicit unknown outcome. Read state before retrying; uncertain commits never replay.

## Publication schedules

`getSchedule`, `schedule` and `cancelSchedule` work on a target article and need the publish scope (a saved schedule returns `cover-not-prepared` or `content-pictures-not-prepared` in `warnings` when visitors would miss a picture; `publish` and a request for approval name each one in [`unprepared_pictures`](publishing.md)); from an agent connection without direct execution `schedule` and `cancelSchedule` become approval requests. The owner must currently be able to read and publish it, and the owner's language restriction applies. Read returns the current native schedule. Scheduling requires a strong article version and the expected schedule generation; cancellation uses only the expected schedule generation. The native revision approval, edition, time zone, action and publication-window rules apply. Existing credentials do not gain these permissions automatically.

A committed schedule retains the real owner's identity. At its due time the worker rechecks that owner's publication grant; later expiry or revocation of the key or delegated connection does not itself cancel the schedule. A lost commit acknowledgement or withheld write receipt means the schedule may have changed; read it before retrying.

## Exact SEO read authority

Four independent version-1 operations share native SEO reads with Desk sessions:

| Operation / MCP tool | HTTP route | Current owner requirement |
| --- | --- | --- |
| `listEditorialSEODrafts` | GET /api/v1/seo/drafts | Draft read and edit in the intersected editorial scope |
| `getSEOOverview` | GET /api/v1/seo/overview | Draft read and edit in the intersected editorial scope |
| `getArticleSEOFocus` | GET /api/v1/content/{id}/seo-focus | Draft read on the actual current article |
| `getSiteSEOSettings` | GET /api/v1/site/seo | Site-wide operator, without a key language |

Draft listings and overview intersect current owner restrictions with the key's optional language before pages or totals. Quality finding counts additionally retain the native owner's quality eligibility. Focus phrases are private editorial metadata; the article must remain a nontrashed draft outside reusable sections. Site defaults include native public metadata, verification codes, robots rules and per-type defaults. Administration email is excluded. These permissions grant no SEO write, publication or private-media delivery. Existing selected-article grants and keys receive no new operation automatically.

Draft queries accept only single nonempty `after`, `limit`, `locale` and `type` values; `type` is the native content type key. The native limit defaults to 50 and caps at 100. MCP uses these same named optional fields; focus requires canonical `content_id`. Other SEO tools take an empty object. API-key focus paths require a canonical UUID; API-key overview, focus and settings reject queries. Historical Desk focus/settings query acceptance is unchanged.

Responses are private, no-store, with empty HEAD bodies; focus and site defaults retain their native strong ETags. MCP focus and settings return `{data, etag}`; the list and overview return the native JSON directly. The overview reads live data with the native 5000-draft ceiling and `complete` flag, rather than an immutable snapshot. Whole encoded responses are capped at 2 MiB for a draft page, 64 KiB for overview, 320 KiB for focus and 2 MiB for site defaults. Site defaults allow room for JSON escaping of all 256 per-type entries; the native settings request limit stays 512 KiB and the CLI file limit stays 16 KiB. Oversized output fails as a whole. Credentials, live owner rights, granted scopes, restore epoch, active schemas and applicable target state are rechecked before buffered data or data-derived errors are released.


## Article editorial review tools

The four independent per-call tools `listArticleEditorialReviews`, `listEligibleEditorialReviewers`, `requestEditorialReview` and `decideEditorialReview` use `content_id` and current account plus credential article/type/locale restrictions. Reads take optional native `after` and `limit` and return `{items,next?}`. History is revision-descending, while reviewer IDs are ascending.

`requestEditorialReview` takes `revision`, the strong article `if_match`, optional `reviewer_id` and `note`. `decideEditorialReview` takes the review `revision`, the strong review `if_match`, `decision` (`approved` or `changes_requested`) and optional `note`. Writes return `{data,etag}`; stale conflicts expose only `{conflict:true,etag}` after authority and review-state checks. Notes are limited to 4,000 UTF-8 bytes; native command bodies retain 25,024 bytes, argument parsing 64 KiB and replies 2 MiB. Unknown/null/foreign fields are rejected; the existing MCP admission gate is unchanged.

Reviewer discovery and requests need native edit access; decisions need native publication capability and a real consenting actor who is neither requester nor article owner. An assignment restricts decisions to that reviewer. Native eligibility flags do not imply exact consent. There is no automatic publication, comment/queue access, withdrawal or reopening. Request notifications are queued atomically with the native review. The same live credential, reviewer, target, restore and expiry fences protect responses and data-dependent errors. An uncertain commit or withheld receipt returns `{outcome:"unknown"}`; read state before retrying. Legacy selected-article grants gain nothing automatically.

## Campaign tools

An agent that has to publish several pages proposes one campaign instead of asking for each page. A person decides once,
and all pages go live together or none does.

- `propose_campaign` takes a `title` and 2 to 200 `pages`. A page needs its `content_id`; one that was never published also needs a `path`. `if_match` refuses a page that changed since the agent read it, `visibility` and `end_at` are optional, and `withdraw` takes a page offline. The server pins the current draft, the live edition and the schedule of every page, and checks each as a publication would: address, garden, language, required fields and overlapping paths. A refusal names the page. The answer lists pictures that [visitors would miss](publishing.md).
- `publish_at` is the time for a person who authorizes the campaign. Without it that time is seven days ahead, and the person can carry out the campaign at once.
- `get_campaign` and `list_campaigns` tell whether a person decided, and the outcome of each page.

Proposing needs the content capability for every page, nothing else, because it changes nothing public. Carrying out and
authorizing stay with a person in the Desk, also for a connection that may publish directly. A campaign with a page that the
account cannot read stays hidden from it.

## Exact SEO mutation authority

Three independent version-1 write permissions reuse native SEO mutations:

| Operation / MCP tool | HTTP route | Current owner requirement |
| --- | --- | --- |
| `saveEditorialSEO` | PATCH /api/v1/content/{id}/seo | Draft read and edit on the actual article |
| `setArticleSEOFocus` | PUT /api/v1/content/{id}/seo-focus | Draft read and edit on the actual article |
| `setSiteSEOSettings` | PUT /api/v1/site/seo | Site-wide operator, without editorial selectors |

Article mutations intersect the current owner's rights with the key's optional language. Their target must remain an active, nontrashed draft outside reusable sections. These choices are independent of article save, publication and SEO reads; existing credentials gain nothing automatically. Delegated callers cannot supply an actor, owner, site, administration email or deployment configuration. MCP requires a canonical `content_id` for article operations and a strong `if_match` ETag. The patch is supplied in `patch`, site defaults in `settings`; focus uses `phrases` and optional `related`.

Draft SEO PATCH accepts the native eight optional scalar fields within 8 KiB. It requires the current draft ETag (version at least 1), preserves omitted overrides and clears an override with an empty string or false. A changed patch creates one draft revision while retaining unrelated body bytes, hidden field values, retained schema, media/reference claims, terms and module data. It does not publish. No-op patches create no revision. A stale version returns 412 with the current SEO projection and ETag.

Focus PUT accepts the native 320 KiB object: at most six primary phrases, 32 related groups of at most six phrases each, and 256 UTF-8 bytes per phrase. Omitted `related` preserves existing groups; `related: []` clears them. This private resource has its own ETag, starting at zero. It changes no draft revision or article publication state; native audits record the actual consenting actor. A stale version returns 412 and current private focus. No-op focus saves retain their version.

Site settings PUT replaces the complete native object within 512 KiB, starting at ETag zero. Native normalization, newly selected public-image validation, noindex mirroring and cross-process settings invalidation remain authoritative. **Changing site defaults immediately affects existing public SEO metadata, robots rules and sitemap behavior.** It publishes no article. A stale save returns 409 with the current ETag and no settings body; no-op saves retain their version and dependency generation. The CLI file ceiling remains 16 KiB.

Successful responses retain native JSON and ETags; MCP returns `{data, etag}`. Article conflicts also return current `data` with `conflict: true`; site conflicts return only `conflict` and `etag`. Encoded receipts are bounded to 32 KiB for draft SEO, 320 KiB for private focus and 2 MiB for site settings. Current credential, operation, owner, schema, target, expiry and restore authority fence both results and data-derived errors. Key last-use recording is best effort only after HTTP success.

Mutation transactions retain native revision, audit, quality queue, search projection and settings-dependency work. COMMIT acknowledgement failures and uncertain rollbacks are never replayed internally. A 503 or MCP outcome `unknown` can follow a committed write or a failed final receipt authorization; it returns no current data or ETag. Reload the appropriate resource successfully before deciding whether to retry with its current ETag.

## Review queue and comment tools

`listEditorialReviews` independently reads the native review queue with optional `after`, `limit`, `locale`, `pending` and `assigned_to_me`. The last two are booleans; true assigned-to-me means explicitly assigned to the actual consenting user. The current account's language restriction applies before review-ID pagination. It returns `{items,next?}` without granting decisions or comment tools.

`listEditorialReviewComments` takes `content_id`, `revision` and optional `after`/`limit`; `appendEditorialReviewComment` takes `content_id`, `revision`, `request_id` and `body`. A comment read returns `{items,next?}`; append returns the native comment receipt, including for an exact replay. No `if_match` or ETag exists. Whoever may read the draft may read and add comments, including historical and terminal reviews. A site-wide request UUID may be retried only with the same actor, target and body; changing any conflicts. No article/review version, notification or publication state changes.

All three tools reject unknown/null/foreign inputs and retain 64 KiB argument parsing, 25,024-byte native append bodies, 4,000 UTF-8-byte comment text and 2 MiB replies. Live credentials and bounded source/review/comment proofs fence errors and replies, including size failures. An uncertain append returns `{outcome:"unknown",retry:"same_request_id_target_and_body"}`. Reuse that exact request ID and input after checking current state; never mint a fresh UUID to retry an uncertain append. Legacy selected-article grants do not acquire these permissions.


## Reversible article Trash tools

`trashArticle` and `restoreTrashedArticle` need the publish scope and the current user's native draft-read plus publication rights; from an agent connection without direct execution `trashArticle` becomes an approval request. Each takes only `content_id` and the strong article `if_match`, within a 64 KiB argument bound. Unknown, duplicate, null, actor, site, state, purge and private settings inputs are rejected. The account's language restriction still applies to the real target; neither permission implies publishing, scheduling or permanent deletion.

Each tool returns the native role-projected Article receipt with its new `version`; use its quoted version as the next ETag. Stale calls return only `{conflict:true,etag}` after live authority checks, and a same-state command conflicts. Trash withdraws publication, cancels pending schedules and revokes previews. Restore reopens only the retained draft and native quality work. It does not republish, reschedule or restore old preview links.

Schedule-before-credential/schema/item locking, actual OAuth actor audits and expiry/restore/revocation fences remain shared with HTTP. Replies retain the native article bound and are fenced before metadata, encoding or size failures. Only a confirmed-rollback first-schedule race can retry once internally. An unacknowledged commit/rollback or withheld committed receipt returns `{outcome:"unknown"}`. Reload current state before another command; there is no idempotent replay receipt. The shared MCP admission gate is unchanged.

## Current-source translation creation

`createTranslation` is the content operation behind `POST /api/v1/content/{id}/translations` and the same-named MCP tool. Delegated creation supports the current source draft only: required `source_revision` must equal the source draft revision at commit, independently of the source version in HTTP `If-Match` or MCP `expected_version`. Retained-source creation remains native Desk/CLI functionality and deferred delegated work. Adding selected-article `history` consent does not widen this operation.

The live account needs source draft read and destination create/read rights. Locale- or article-restricted accounts cannot create another locale identity. A personal key narrowed to a language cannot create translations. The operation creates one unpublished identity in the source translation group; an occupied destination locale, including Trash, conflicts. It never restores, overwrites, publishes or adopts a newer shared edition.

Supply the native title, slug, body, translated values, terms, cover and optional module overrides. The server copies permitted current-source `copy_once`/`shared` field values and source layout. Source body/title, terms, featured image and module overrides are not inherited. Hidden or edit-restricted seed fields and unavailable picker references reject the whole delegated creation. Copied media counts as selection for the new identity: private media cannot be selected by delegated credentials, including operator-owned credentials. Native Desk/CLI intentional inheritance behavior remains unchanged. No caller-selected site, destination identity, owner, editor, layout or translation group is accepted.

The argument ceiling is `MaxFieldsDocumentBytes + MaxJSONBytes + 1 MiB`, matching native creation; MCP framing adds 64 KiB and shares the native-document slot with other native-size operations. The encoded private Article receipt uses the existing `MaxFieldsDocumentBytes + 6*MaxJSONBytes + 1 MiB` ceiling and fails whole, without truncation. Current credential/owner rights, revocation, expiry, restore epoch, active schema and both identities are rechecked before success or error release. No automatic retry follows an unknown COMMIT outcome; inspect readable translations with a separately authorized read before creating again.

`listTaxonomyTerms` grants read-only access to term labels in a requested canonical locale. Current draft-read rights and the owner's language restriction apply. Published counts (`counts=1` in HTTP or `counts: true` in MCP) require the taxonomy capability for that garden without a language; other actors must omit counts. This permission does not grant taxonomy changes.


## Restore a retained revision as a draft

`restoreRevision` is a version-1 content operation. HTTP uses `POST /api/v1/content/{id}/revisions/{revision}/restore` with the current strong article `If-Match`. The MCP tool accepts only `content_id`, a positive retained `revision`, and the strong current item `expected_version`. The native HTTP route ignores bodies and query input; neither can supply content overrides. Shared-article `article`, `save` or `history` consent never implies restoration. This operation grants no separate history listing, draft-read endpoint, publishing or media delivery permission.

The actual consenting actor needs current draft-read and edit rights for the item. Account and key language restrictions intersect that target on every call. The server appends one new unpublished draft revision and advances the current item version. Existing publication pointers, publication generation and schedules remain unchanged; restoring a revision never makes it public or restores an item from Trash.

Restoration shares native same-item replay rules. It restores retained body, title, slug, layout, editable custom values, terms, module overrides and attribution against today's schema. Current protected fields remain current, and a shared edition is reused only when it still describes the restored values. Deleted localized terms are dropped and reported. Historical picker references and media remain retained selections, including references outside the editor's selection scope and media retracted from the editorial library. These immutable IDs do not grant readable referenced content, private media metadata or delivery. Reusable-section validation keeps its native current-scope rules. This retained same-item replay differs from creating a new translation identity, whose copied references/media are new selections.

Credential, current actor grant, recovery epoch, active schema and exclusive item CAS remain protected through the append transaction. The response is the bounded committed role-projected Article snapshot, never a later replacement read; live authority, schema, item and retained-source fences precede output and data-dependent errors. The native encoded Article ceiling remains `MaxFieldsDocumentBytes + 6*MaxJSONBytes + 1 MiB`. MCP arguments remain within 64 KiB and require no native-document admission slot. Unknown COMMIT or rollback outcomes are not replayed internally. If the write outcome or receipt is unavailable, reload the current draft through separately authorized read access before another restore.

Delegated MCP can be granted `getConsentSettings`, `setConsentSettings`, `getConsentPolicies`, and `getConsentReceipts` separately; a personal key reaches them with the `settings` capability. Each operation requires the owner's current settings capability without a language. Reads include the same default-article theme-slot diagnostic as Desk. History returns at most 128 policy snapshots or 50 receipt summaries, subject to an 8 MiB encoded response bound. Writes require the current strong ETag, return the committed settings and policy, and never retry an uncertain commit; read the settings before retrying if the outcome is unknown. These permissions do not include administration email.

The separate `createTaxonomyTerm` and `updateTaxonomyTerm` tools require the owner's current taxonomy capability for the garden of the term, without a language or type limit. `createTaxonomyTerm` takes `garden_id`; without it the term belongs to the main garden. Updates require `expected_state` with the current label, slug, description, and parent ID (use the all-zero UUID for a root term). Shared hierarchy changes affect every localization. Reload terms before retrying an uncertain write. The separate `deleteTaxonomyTerm` permission deletes a localization through multiple transactions: it can rewrite and republish articles and update schedules and menus. Supply the complete current snapshot. The result distinguishes complete, stale, in-use, partial and unknown outcomes and reports confirmed progress when authority still permits release. Inspect the term and affected articles before retrying a partial or unknown outcome.

## Measurement settings

The independent `getMeasurementSettings` and `setMeasurementSettings` tools share the native settings service and live site-operator checks. The read takes `{}` and returns `data` and `etag`. The write requires `if_match`, `enabled` and `measurement_id`; use the quoted ETag from the read. Credentials cannot restrict these site-wide operations by locale, type or article. Writes atomically publish the updated consent policy without granting visitor consent. A conflict returns its fenced current ETag; an `outcome: unknown` result requires reading current state before another write. No administration email is accepted or returned.

## Private media metadata tools

The independently approved `listMediaMonths`, `getImageDescription`, `getMediaRights` and `listMediaRightsHistory` tools require the owner's current media capability, which may be narrowed to a language or content type. Listing media alone does not authorize them. `listMediaMonths` takes an empty object. The other three require `version_id`; rights tools also accept `territory` (default `GLOBAL`, otherwise two uppercase letters). Rights history accepts positive integer `before` and `limit` from 1 to 100. Follow the returned `next` revision until absent, including when a page is shortened to meet the 1 MiB response bound. Description and rights revisions can be inspected without changing them or granting file delivery.

```json
{"name":"listMediaRightsHistory","arguments":{"version_id":"1cd16bc4-ce6d-4be7-a2b3-7401c7e2f7bc","territory":"GLOBAL","limit":25}}
```

Native Desk, integration keys and MCP use the same media read service. Every data response and data-dependent failure is checked against the current issuing credential, operator grant and recovery epoch before release. No tool accepts a site ID or administration email.

## Media metadata writes

`setImageDescription` and `saveMediaRights` are independent grants that require the owner's current media capability. An account or key narrowed to a language or content type describes only its own uploads and cannot change rights ([limits for pictures](guides/security-and-access.md#scoped-user-grants)). PUT `/api/v1/media/versions/{id}/description` takes `description` (an empty string clears it); PUT `/api/v1/media/versions/{id}/rights` takes the native rights terms and optional `territory` query parameter, defaulting to GLOBAL. Both require the current strong metadata `If-Match`, initially `"0"`. MCP uses the same operation IDs with canonical `version_id`, strong `if_match`, and the native fields; rights territory is an optional argument. A stale HTTP write returns 412 with a fenced current ETag. Description whitespace/no-op, search terms, rights history, and UTC time semantics match Desk. Rights saves replace the complete terms: omitted text fields clear, omitted or null dates clear, and text fields require strings rather than null. Rights attribution uses the actual consenting actor. These grants never change media bytes, sharing, publication or download entitlements and do not imply a separate metadata read permission. Responses retain the bounded committed snapshot and recheck current authority and restore epoch before release. An unknown commit or post-commit receipt failure is never replayed; read current metadata through a separately authorized operation before retrying.

## Private form submission tools

Grant `listFormSubmissions` and `getFormSubmission` separately. The consenting account must retain the `forms` capability. These permissions do not imply article reads, draft creation or notification settings access. Account language restrictions apply before pagination; a personal key using the same services can further restrict language and submitted content type. Article restrictions are not supported. Returned fields retain their submitted labels while obeying current field visibility, and integer values are exact decimal strings.

`listFormSubmissions` accepts optional `form_key`, `start` and `end` filters, `limit` from 1 to 100 and the preceding `next_cursor` as `after`; keep the same filters while paging. `start` is the first site date to include and `end` the first to leave out. `getFormSubmission` requires only `form_key` and the canonical `submission_id`. Both reject unknown or null arguments and return private responses bounded to 4 MiB. A linked draft ID is receipt metadata only. Native Desk, API keys and these tools share the same scoped service and final authority check. Draft promotion has its own write permission.

```json
{"name":"getFormSubmission","arguments":{"form_key":"contact","submission_id":"2c56942b-df36-4211-ae68-64a5bfdb4d91"}}
```

`setMediaTexts` separately grants an owner with the media capability permission to replace a media version's alt text and caption for one content language, which must be one of the account's or key's languages when these are limited, using its current quoted revision. Both strings are required; an empty string clears that value. The locale is canonicalized and edits affect library defaults, not text already copied into article placements. After an uncertain outcome, inspect current texts in Desk before retrying. This grant does not include the native editor-readable `getMediaTexts` operation.

## Create a draft from a submission

Grant `createDraftFromFormSubmission` separately. The current account must retain both the `forms` and `content` capabilities, and its language restriction applies. This operation creates an unpublished draft owned and edited by the actual authorizing account. It does not grant access to article reads, notification settings or `admin_email`.

Call `createDraftFromFormSubmission` with `form_key`, the canonical `submission_id`, `title`, `slug`, and optional `locale`. A legacy receipt requires a locale for its first promotion. A linked replay may omit locale; when supplied, it must match the linked content. For newer receipts, locale must match the receipt. Unknown and null properties are rejected, and arguments are limited to 4 KiB.

The response contains only `content_id` (HTTP 201 for creation or 200 for the existing link). While the receipt link exists, an explicit repeat returns the linked content ID without changing its title, slug or values. The content may since have been published or trashed. Permanent purge clears the link, allowing a later promotion to create a new draft. The current compatible schema is enforced before creation. Commits are never internally replayed when their outcome is uncertain. After HTTP 503 `outcome-unknown` or the equivalent MCP `outcome: unknown`, inspect the current receipt in Desk or using a separate read grant before retrying. If purge or restore may have intervened, confirm that creating a new draft is intended before repeating promotion.

A draft reader's connection runs `listLayouts` with an empty arguments object. The active theme supplies layout keys and labels, sorted by key. An empty `layouts` array can mean the theme offers only its default templates or that the account and credential restrictions leave no eligible editorial scope. This grant does not allow theme selection or editing.

## Read localized media defaults

Grant `getMediaTexts` separately from `setMediaTexts`. The media capability reads every version in the owner's gardens and those shared with all gardens; other accounts need current draft reading and can read only versions shared with editors. Library defaults are global version metadata, not article content. The request locale selects the library text language; this does not grant article reads, edits, downloads or administration email access.

Call `getMediaTexts` with only `version_id` and `locale`. The result contains `data` with `version_id`, canonical `locale`, `alt`, `caption`, and `revision`, plus a quoted strong `etag`. Unknown, duplicate and null arguments are rejected; the argument limit is 4 KiB. A new locale returns revision 0 and empty strings.

The shared service rechecks the issuing credential, current role, recovery epoch and editor sharing before releasing the response, bounded to 64 KiB. To change defaults, obtain the separate operator-only `setMediaTexts` permission and supply the returned ETag with both new strings. Existing article placements keep their own alt text and caption. After an uncertain write, this independent read can inspect current defaults before deciding on another change.

`listGrantCapabilities` and `listManagedUserRoles` are independent, read-only site permissions that require the owner's current users capability without a language. The first returns the built-in grant capability matrix; the second returns custom role definitions in pages, using the returned `next` as `after`. These operations do not grant account or role changes.

`createManagedUserRole`, `updateManagedUserRole`, and `deleteManagedUserRole` are separate permissions for an owner with the site-wide `users` capability. Only an administrator writes a role with capabilities the owner lacks; a role with holders cannot be deleted. Updates and deletes require the current strong role version. Capability changes end the sessions of role holders. Send the custom role ID with a literal colon in key HTTP paths, and supply an explicit capabilities array even when clearing it. After an uncertain result, read the current role before deciding whether to retry.

### Inspect taxonomy relationships

`taxonomyTermUsage`, `listTaxonomyTranslations`, and `listTaxonomyAliases` are separate read permissions that require the owner's current taxonomy capability for the garden of the term, without a language. They share the native admin services and do not grant term creation, translation changes, slug release, or deletion.

For a term UUID, `GET /api/v1/taxonomy/terms/{id}/usage?locale=en` returns the native article, publication, menu, menu-item, and schedule counts. Article counts include terms retained only by a pending scheduled revision. Counts are advisory: deletion checks current usage again. `GET /api/v1/taxonomy/terms/{id}/translations?limit=50` pages available languages; pass the returned canonical-language `next` value as `after`. `GET /api/v1/taxonomy/terms/{id}/aliases?locale=en&limit=50` pages historical slugs; URL-encode the returned `next` slug as `after`. Both lists default to 50 entries and accept at most 100. Translation entries contain only `term_id`, `kind`, `locale`, `label`, and `slug`; fetch full current term state with `listTaxonomyTerms` before a compare-and-swap update.

The corresponding MCP tools take `term_id`, with `locale` required for usage and aliases. Lists accept optional `limit` and `after`. For example, `listTaxonomyAliases` accepts `{ "term_id": "00000000-0000-4000-8000-000000000001", "locale": "en", "limit": 20 }`. Results are private and are checked against current account and credential authority before release.

`listMediaSelections` and `mediaSelectionSummaries` are separate read permissions for global media picker metadata. A current draft reader sees editor-shared versions; the media capability also shows private versions. The list supports a version UUID cursor, prefix, kind and at most 100 items. Summaries accept at most 100 version IDs and omit missing, foreign or inaccessible versions. Media version IDs are not article IDs. Personal keys narrowed to a language cannot use these global reads. Each returned version’s sharing and the issuing authority are rechecked before release.

### Discover host redirects

`listSiteRedirects` (`GET /api/v1/redirects`) and `listPrefixRedirects` (`GET /api/v1/redirects/patterns`) are separate site read permissions that require the owner's current seo capability without a language. Both share native storage and current authority checks, and grant no redirect mutation. They list the configured publication host; clients cannot supply another host.

Both support `limit` (default 50, maximum 100) and the exact returned `next` cursor as `after`. URL-encode cursors in HTTP queries. Exact redirects additionally accept `q`, a literal case-sensitive path fragment of at most 256 UTF-8 bytes; `%` and `_` are literal search characters. Native article IDs and versions are returned with the publication title when a published row exists, otherwise the draft title. Retained redirects to nonpublic destinations have `public: false` and no `target_path`; withdrawing an article removes its aliases. Prefix rules have their own versions; `enabled` reports whether the current deployment applies prefix redirects, independently of whether rules have been prepared.

MCP uses the same operation names and query fields, for example `listSiteRedirects` with `{ "q": "/legacy/", "limit": 20 }`. Results are private and current account, key/OAuth and recovery state are checked before release.

`listManagedUsers`, `countManagedUsers`, and `getManagedUser` are separate read grants that require the owner's current users capability without a language. Account results contain the native username, account ID, effective role, optional language, version, and authenticator and linked-sign-in presence flags; they contain no email or credential material. Lists page by username, support prefix and role filters, and return at most 100 accounts. Detail returns the current strong version. Counts include at most 1,024 distinct effective roles; the request fails instead of returning incomplete totals when this bound is exceeded. Current authority and the existence of each returned account are checked again before release, so an account erased before the final check is not disclosed.

### Inspect operational readiness

`getSiteHealth` (`GET /api/v1/site/health`) and `getCrawlerReadiness` (`GET /api/v1/site/crawler-readiness`) are independent site read permissions that require the owner's current settings capability without a language. MCP takes an empty argument object; personal-key HTTP requests accept no query parameters or bare query delimiter. These private reports recheck current account, credential and recovery state before release.

Site health returns only the database engine, leading numeric server version, and core migration journal version/required version/dirty flag. Crawler readiness returns the configured public origin, robots/sitemap links and optional bounded discovery settings. `runtime: null` means a custom host did not report its configuration; it does not mean disabled. Configured routes are not proof that pages are currently public or indexable. These reads perform no external URL fetches, mail delivery, schema changes or configuration changes.

`listAccountActivity` and `listManagedUserGrantHistory` are separate read grants that require the owner's current users capability without a language. Activity pages contain the native redacted action, account or role IDs, currently available usernames, bounded details and timestamps; no email addresses or credential material are returned. Activity may be filtered by user or custom role and kind, and pages by audit ID. Grant history pages one live account by descending version. Each page contains at most 100 entries; current authority and the live accounts whose names are included are checked again before release. Personal keys narrowed to a language are refused.

### Read operator schema configuration

`getTypeSettings` (`GET /api/v1/types/{id}/settings`) and `getFieldGroup` (`GET /api/v1/field-groups/{location}/{key}`) have separate site read grants. They require the owner's current settings capability without a language. The first returns type presentation and archive settings; a never-configured active type has version 0. The second returns a private definition for `options`, `category`, `tag` or `users` and a valid 1–64 character group key. Definitions include configured defaults, choices, conditions and instructions, which can contain sensitive operator-authored text; they never read saved option, taxonomy or profile values.

HTTP returns the native DTO and strong `ETag`; MCP takes `{type_id}` or `{location,key}` and returns `{data,etag}`. Empty field lists remain `[]`. Personal-key requests take no query parameters. Both outputs are private/no-store and bounded to 8 MiB with current authority and recovery checks before release. Neither permission permits schema changes, listing arbitrary groups or editing settings.
