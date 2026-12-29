# Pressprout Blocks v1, Media & MCP Reference

Exact wire schemas verified against `internal/content/blocks.go`,
`internal/content/rich_text.go`, `internal/content/list.go`,
`internal/content/design.go`, and `internal/remotemcp/`.

---

## 1. Complete `pressprout.blocks` v1 Envelope

```json
{
  "format": "pressprout.blocks",
  "version": 1,
  "list_blocks": ["11111111-1111-4111-8111-111111111114"],
  "blocks": [
    {
      "id": "11111111-1111-4111-8111-111111111111",
      "type": "core.heading",
      "version": 1,
      "attrs": { "level": 2, "text": "Section Heading" }
    },
    {
      "id": "11111111-1111-4111-8111-111111111112",
      "type": "core.paragraph",
      "version": 1,
      "attrs": { "text": "Plain text paragraph." }
    },
    {
      "id": "11111111-1111-4111-8111-111111111113",
      "type": "core.rich-text",
      "version": 1,
      "attrs": {
        "blockquote": false,
        "document": {
          "type": "doc",
          "content": [
            {
              "type": "paragraph",
              "content": [
                { "type": "text", "text": "Read the " },
                {
                  "type": "text",
                  "text": "API docs",
                  "marks": [
                    { "type": "bold" },
                    { "type": "link", "attrs": { "href": "/docs/api-public" } }
                  ]
                },
                { "type": "text", "text": " or run " },
                { "type": "text", "text": "pressprout serve", "marks": [{ "type": "code" }] }
              ]
            }
          ]
        }
      }
    },
    {
      "id": "11111111-1111-4111-8111-111111111114",
      "type": "core.list",
      "version": 1,
      "attrs": {
        "ordered": false,
        "items": [
          {
            "id": "22222222-2222-4222-8222-222222222221",
            "content": [
              { "type": "text", "text": "First bullet item" }
            ]
          },
          {
            "id": "22222222-2222-4222-8222-222222222222",
            "content": [
              { "type": "text", "text": "Second item with " },
              { "type": "text", "text": "code", "marks": [{ "type": "code" }] }
            ]
          }
        ]
      }
    },
    {
      "id": "11111111-1111-4111-8111-111111111115",
      "type": "core.image",
      "version": 1,
      "attrs": {
        "version_id": "33333333-3333-4333-8333-333333333333",
        "alt": "Descriptive alt text (max 2048 bytes)",
        "caption": "Optional caption (max 8192 bytes)"
      }
    }
  ]
}
```

### Strict Validation Rules
- **Limits**: default max `1000` blocks per doc (configurable up to `5000` in
  **Settings › Limits**), max `10000` rich-text runs, max `1000` list items
  across a doc, max list nesting depth `8`.
- **UUIDs**: Every block `id` and every list item `id` must be a unique nonzero
  36-char UUID across the entire document.
- **No `children`**: Standard v1 leaf blocks (`core.paragraph`, `core.heading`,
  `core.rich-text`, `core.image`, `core.section`, `core.list`) must not include
  non-empty `children`.
- **`core.heading` v2**: Supports rich inline marks via `version: 2`,
  `attrs: { level: 2..6, document: { type: "doc", content: [ <exactly 1 paragraph> ] } }`.
- **`core.list` ordered options**: `start` (int32), `reversed` (bool), and
  `type` (`"1"|"a"|"A"|"i"|"I"`) are ONLY allowed when `"ordered": true`.
- **`core.rich-text` inline nodes**:
  - `{"type": "text", "text": "non-empty string", "marks": [...]}` (max 6 marks)
  - `{"type": "hardBreak"}` (no `text`, no `marks`)
  - Marks: `bold`, `italic`, `strike`, `code`, `superscript`, `subscript` (no
    `attrs`; `superscript` and `subscript` cannot coexist), `link` (`attrs` with
    `href`, optional `target`, `rel`; no `null` values). A mark may appear only
    once per text node.
  - Allowed `href`: `https://<host>/...` or relative path `/...`, at most 2048
    characters (no whitespace, control chars or backslashes, no `//`, no
    `http://`, `mailto:`, `tel:` or `javascript:`).
  - A rich-text `doc` contains only `paragraph` nodes.
- **`core.image`**: Both `"alt"` and `"caption"` must be present as strings. If
  `"decorative": true`, `"alt"` must be `""`.
- **Top-level optional document keys**: `seo`, `excerpt`, `sticky`,
  `list_blocks`, `field_row_blocks`, `design`.

### Optional `design` Map (Block / Row Design Settings)
Keyed by block UUID (or flexible `row_id`):
- Spacing steps: `"none"`, `"s"`, `"m"`, `"l"`, `"xl"` (`padding` uses
  `top`/`right`/`bottom`/`left`; `margin` uses only `top`/`bottom`).
- Font size steps: `"xs"`, `"s"`, `"m"`, `"l"`, `"xl"`, `"2xl"`, `"3xl"`.
- Widths: `"content"`, `"wide"`, `"full"`.
- Alignments: `text` (`"start"|"center"|"end"`), `vertical`
  (`"start"|"center"|"end"|"stretch"`).
- Background: `color` (palette token key), `gradient` (gradient token key),
  `image` (`version_id`, `size: "cover"|"contain"`, `position`, `overlay`,
  `opacity: 10..90` in steps of 10).
- Anchor: `^[a-z][a-z0-9-]{0,63}$`.

---

## 2. Admin REST API Media 4-Step Sequence

With a Desk session (an integration key reaches step 4 only; uploads and rendition
approvals answer it `401`):

```sh
# 1. Upload raw bytes
POST /api/v1/media/files?name=hero.png
Content-Type: application/octet-stream

# 2. Share with editors (editorial picker)
PUT /api/v1/media/versions/{version_id}/editorial
{"editorial": true}

# 3. Approve inline and/or featured rendition
PUT /api/v1/media/versions/{version_id}/inline-rendition
{"enabled": true}
PUT /api/v1/media/versions/{version_id}/featured-rendition
{"enabled": true}

# 4. Set localized alt text and caption (both required)
PUT /api/v1/media/versions/{version_id}/texts?locale=en
If-Match: "0"
{"alt": "Dashboard overview", "caption": ""}
```

---

## 3. Built-in MCP Resources (8)

| URI / Template | Minimum Access |
| --- | --- |
| `pressprout://site/overview` | Any authenticated MCP caller |
| `pressprout://types` | Draft read or `settings` |
| `pressprout://types/{id}/schema` | Draft read or `settings` |
| `pressprout://writing-guides/{locale}` | `content` (locale) or `settings` |
| `pressprout://page-tree` | Draft read |
| `pressprout://articles/{id}` | Draft read (article scope) |
| `pressprout://diagnostics/logs` | Site-wide `settings` |
| `pressprout://queue/overview` | Site-wide `settings` |

## 4. Built-in MCP Prompts (5)

| Prompt | Arguments |
| --- | --- |
| `draft-article` | `locale`, `topic`, `type_key?` |
| `translate-article` | `content_id`, `target_locale` |
| `seo-audit` | `locale?` |
| `triage-404s` | *(none)* |
| `site-health-check` | *(none)* |

## 5. Client Config Snippets

### Claude Code, Codex, Antigravity
```sh
# Claude Code: the site's remote MCP file registers the native client claude-code
claude mcp add --transport http --client-id claude-code pressprout https://your-site.example/mcp
# Codex: signs in as https://chatgpt.com/oauth/codex (site allows chatgpt.com) or by loopback DCR
codex mcp add pressprout --url https://your-site.example/mcp
codex mcp login pressprout
```
Antigravity (`~/.gemini/config/mcp_config.json`, or a plugin's
`mcp_config.json`; the site allows `antigravity.google`):
```json
{"mcpServers": {"pressprout": {"url": "https://your-site.example/mcp"}}}
```

### VS Code / Cursor (Streamable HTTP + Profile)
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

### Article-Scoped Local Stdio Grant (Single Article)
```sh
pressprout mcp \
  --admin-origin https://desk.example.org \
  --token-file /private/article-token
```
Tools exposed: `read_draft`, `list_cover_images`, `submit_proposal`.
