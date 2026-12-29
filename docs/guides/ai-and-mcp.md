# AI & Remote MCP Guide

Pressprout is designed from the ground up as an **AI-native publishing platform** with strict human-in-the-loop safety. You can connect cloud or desktop AI agents (Claude, VS Code, Cursor, ChatGPT, custom MCP clients) directly over **Zero-Config Remote MCP**, run **100% local Ollama editorial writing & SEO models**, generate illustrations with **local `stable-diffusion.cpp`**, and give readers **hybrid semantic vector search**.

---

## 1. Zero-Config Remote MCP (`/mcp`)

Every Pressprout site with the **`agents`** module enabled exposes a standards-compliant Streamable HTTP **Model Context Protocol (MCP)** server directly at:

```text
https://your-site.example/mcp
```

**Zero extra config file is required** — when `--admin-origin` is set, Pressprout automatically derives OAuth 2.1 metadata (`/.well-known/oauth-protected-resource` and `/.well-known/oauth-authorization-server`) and enables safe agent management right inside **AI & Agents › Agent settings** (`/admin/settings/agents`).

![Settings Agents and Remote MCP configuration](../assets/screenshots/desk-agents-mcp.png)

### How Authentication & Safety Work

1. **OAuth 2.1 + S256 PKCE**: Agents never see your password. A consenting user signs into the Desk, reviews the exact scopes requested (drawn from the 13 area capabilities), chooses a connection lifetime (8 hours default, configurable up to 365 days in **AI & Agents › Agent settings**), and approves the connection.
2. **Per-call live permission intersection**: Every single MCP tool call intersects the user's *current* role, their locale restrictions, and the connection's granted scopes. Revoking a user or signing out everywhere kills the agent connection immediately.
3. **Rotating refresh tokens with reuse detection**: Any stolen/replayed refresh token revokes the entire token family automatically.
4. **Allowed Clients & Opt-in Loopback DCR**:
   - Cloud clients (`claude.ai`, `vscode.dev`, etc.) authenticate using allowlisted OAuth Client ID Metadata Documents configured in **AI & Agents › Agent settings**.
   - Enable [loopback registration](../remote-mcp.md#opt-in-loopback-only-dynamic-client-registration) in **AI & Agents › Agent settings** for native clients. The public `POST /oauth/register` endpoint accepts callbacks on `127.0.0.1`, `[::1]` or `localhost` using a host different from the Desk. Registrations are provisional for ten minutes. Access requires user approval.
5. **Personal Integration Keys over MCP**: For headless automation scripts, send `Authorization: Bearer <personal-key>` directly to `/mcp` (scoped to reads and draft-only writes, max 30 days, never bypasses approval policies).

---

## 2. Human-in-the-Loop Approval Inbox (9 Guarded Operations)

By default, an AI agent can **read**, **create drafts**, **save draft revisions**, **upload media**, and **analyze SEO/diagnostics**, while **high-impact live mutations** automatically queue into **AI & Agents › Approval inbox** (`/admin/agents/requests`) for one-click human approval or rejection:

| Category | Guarded Operations in Approval Inbox |
| --- | --- |
| **Article lifecycle (5 ops)** | `publish`, `unpublish`, `schedule`, `cancelSchedule`, `trashArticle` |
| **Site-wide operations (4 ops)** | `purgeCache`, `saveSiteDesign`, `createContentType`, `updateContentTypeSchema` |

The site-wide requests come from the `purge_cache`, `save_site_design`, `create_content_type` and `update_content_type_schema` tools. There is no MCP tool for activating a theme, switching a module, maintenance mode or security rules, so none of those reaches the inbox.

**Several pages at once:** An agent can propose a [campaign](../remote-mcp.md#campaign-tools) of up to 200 pages. It appears at the top of the approval inbox. Open it, check its pages and choose **Carry out now**, or authorize it for its planned time.

Site administrators can optionally grant direct-execution permission per connection when appropriate. **Tools › Audit log** reports editorial changes and permanent deletions. For agent requests and decisions, check the approval inbox. Cleanup can remove decided requests after seven days.

---

## 3. 180+ MCP Tools, 8 Resources, 5 Prompts & Tool Profiles

### Tool Profiles (`X-Pressprout-MCP-Profile`)
Connect a new agent to `/mcp?profile=start`, the address that **AI & Agents › Agent settings** shows. It sees the most used tools and finds the others with `find_tools`, which saves most of what a long tool list costs in every session. Use `/mcp` for the full catalog at once. To focus on writing, connect to `/mcp?profile=editorial`. Clients that support custom headers can also set `X-Pressprout-MCP-Profile`. The URL parameter takes precedence. Keep the OAuth resource at `/mcp`. The profile changes discovery for a connection and leaves account permissions unchanged.

See [editing an article](../remote-mcp.md#editing-a-site-article) for an example that changes one field.

| Profile | Included domains |
| --- | --- |
| `start` | The 17 most used tools, plus `find_tools`, `use_read_tool` and `use_write_tool` for all others |
| `all` *(default)* | All tools available to this account, including configured module jobs |
| `editorial` | Content, revisions, translations, SEO, media, taxonomies, reviews, discussion, redirects, writing guides, layouts |
| `builder` | Content type schemas, modules, navigation menus, page tree, site sections, block patterns, forms, visual design, layouts |
| `ops` | Analytics, 404s, redirects, diagnostics traces & logs, HTML cache, job queue, webhooks, mail health, backups, settings, users, roles, maintenance |

### 8 Built-in MCP Resources & Resource Templates
Attach live structured CMS context directly into your AI conversation:
- `pressprout://site/overview` — locales, active theme, enabled built-in modules, content types
- `pressprout://types` — all configured content types
- `pressprout://types/{id}/schema` — full field definitions for one content type UUID
- `pressprout://writing-guides/{locale}` — site editorial voice & style guide for a BCP 47 locale
- `pressprout://page-tree` — hierarchical page tree & site sections
- `pressprout://articles/{id}` — saved draft body, custom fields & strong ETag
- `pressprout://diagnostics/logs` — recent server warnings & errors ring buffer (`settings`)
- `pressprout://queue/overview` — durable job queue counts, workers, paused queues & schedules (`settings`)

### 5 Built-in Guided MCP Prompts
- `draft-article` (`locale`, `topic`, `type_key?`) — reads your writing guide, type schema, taxonomies & layouts, creates a clean draft, and runs content quality checks
- `translate-article` (`content_id`, `target_locale`) — reads the source draft & target writing guide, creates/updates the linked translation, and updates localized SEO
- `seo-audit` (`locale?`) — audits missing titles/descriptions, focus keywords, redirects, 404s, and crawler readiness
- `triage-404s` — separates bot probes from real broken links and proposes clean 301/308 redirects
- `site-health-check` — inspects overview, warning/error logs, slow traces, job queue, HTML cache, mail health, and crawler readiness

### Connecting Popular MCP Clients

**Claude.ai / Claude Desktop (OAuth 2.1):**
Add your Remote MCP server URL `https://your-site.example/mcp` in Connectors / Integrations, complete the Desk OAuth consent prompt, and start using Pressprout tools and prompts immediately.

**VS Code / Cursor (`.vscode/mcp.json` or Cursor MCP settings):**

```json
{
  "servers": {
    "pressprout": {
      "type": "http",
      "url": "https://your-site.example/mcp",
      "headers": {
        "X-Pressprout-MCP-Profile": "editorial"
      }
    }
  }
}
```

For local development over plain HTTP on loopback, pass `--remote-mcp-allow-loopback-http` on `pressprout serve` and enable Loopback DCR in **AI & Agents › Agent settings**.

---

## 4. Article-Scoped Stdio Editorial MCP

If an editor wants to give an external local LLM client temporary access to **one single saved article** (and only selected fields), open the article in the Desk, generate a short-lived revision-bound connection token, save it to a private file, and run:

```sh
pressprout mcp --admin-origin https://desk.example.org --token-file /private/article-token
```

The client can read the shared fields (`read_draft`), inspect eligible approved covers (`list_cover_images`), and submit a structured proposal (`submit_proposal`) for human review inside the Desk editor.

---

## 5. Local Editorial AI (Ollama), Image Generation & Semantic Search

All three features run **100% locally / self-hosted** with no mandatory cloud API keys:

### Local Writing & SEO Assistant (`ai-assistant` module)
Configure a local Ollama model with tool support:

```sh
pressprout serve \
  --ai-text-model qwen3:14b \
  --ai-ollama-origin http://127.0.0.1:11434
```
*(Optional: pass `--ai-ollama-key-file` if routing through a private authenticated LLM gateway.)*

Editors get in-editor draft generation from briefs, inline wording revisions (preserving links and emphasis), side-by-side SEO/Open Graph/Twitter proposals, media recommendations, and locale-specific **Writing Guides**.

### Local Image Generation (`image-generation` module)
Point Pressprout at a local `stable-diffusion.cpp` server (`--ai-image-model-file`, `--ai-image-origin`, `--ai-image-daily-limit`). Operators queue private illustration jobs directly from the article editor or Media Library, inspect results, approve renditions, and insert them inline or as covers.

### Hybrid Semantic Vector Search (`semantic-search` module)
Combine Pressprout's built-in keyword search with local vector embeddings on **PostgreSQL (`pgvector`)** or **MariaDB (native vector index)** (`--search-vector-dsn-file`). Readers can switch between keyword and meaning-ranked search across languages, and `pressprout worker` keeps the vector index synchronized automatically.

---

## 6. Installable AI Agent Skills (Antigravity, Claude Code & Codex)

Pressprout ships a portable [Agent Skills bundle](../../skills/README.md) under `skills/` covering Remote MCP operations (`pressprout-mcp-operator`), custom theme development (`pressprout-theme-dev`), compiled `pkg/extension` `1.3.0` Go modules (`pressprout-module-dev`), and site architecture/migrations (`pressprout-site-architect`). Run `./skills/install.ps1` (Windows) or `./skills/install.sh` (macOS/Linux) to install them into Antigravity, Claude Code, and Codex.
