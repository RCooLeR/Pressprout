# Troubleshooting & Diagnostics Guide

Pressprout gives developers and site operators first-class visibility without tailing raw server logs over SSH: start with the **In-Page Debug Bar**, **Tools › Diagnostics**, **Tools › Queue**, and **Overview › Site Health**.

---

## 1. Built-in Diagnostic Tools

### A. In-Page Debug Bar (Per-User, Live Requests)
If your role has `debug_bar`, click **Debug** in the top **Admin Bar** on any public page:
- **Overview tab**: HTTP status, route kind, total duration, render time, cache decision (`hit`, `miss`, `bypass_debug`), revision & theme generation, and Trace ID.
- **SQL tab**: Every SQL statement executed for that request, duration, and automatic **N+1 query shape alerts**.
- **Cache tab**: Exact cache key/generation details plus **Probe Anonymous Cache** and **Purge Site Cache** buttons.
- **Theme & Templates / Blocks & Modules tabs**: Resolved theme release, template file chosen, and active module flags.
- **Errors & Warnings tab**: Any server warning or error logged during that request.

![Public Debug Bar drawer](../assets/screenshots/public-debug-bar.png)

### B. Tools › Diagnostics (`/admin/tools/diagnostics`)
Inspect sampled public request traces (`--trace-every 16` by default; configurable live in **Settings › Operations**), server warning/error logs, HTML cache stats, and publication events.

![Tools Diagnostics Request Traces](../assets/screenshots/desk-diagnostics.png)

### C. Overview › Site Health (`/admin/overview`)
Quickly surfaces database engine & schema version (`493`), active theme, built-in modules needing server flags (`needs server configuration`), failed background jobs, mail delivery issues, and crawler readiness warnings.

### D. Ask an AI Agent via Remote MCP
Connected operators with `settings` scope can run the built-in **`site-health-check`** MCP prompt — your AI client reads `pressprout://site/overview`, `pressprout://diagnostics/logs`, `pressprout://queue/overview`, HTML cache stats, and mail health in one pass and reports concrete fixes.

---

## 2. Common Issues & Fixes

### Desk returns `404` or writes fail with Origin error
- **Cause**: `--public-origin` / `--admin-origin` does not exactly match the `Host` / `Origin` header seen by Pressprout, or the reverse proxy is rewriting `Host` to `127.0.0.1:8080`.
- **Fix**: Ensure your reverse proxy forwards the original `Host` header (`proxy_set_header Host $host;`) and that `PRESSPROUT_PUBLIC_ORIGIN` matches the browser URL scheme + host + port (e.g. `https://example.org`).

### Real-time collaboration presence or `--watch-theme` hangs or drops
- **Cause**: Reverse proxy is buffering Server-Sent Events (SSE).
- **Fix**: Disable proxy buffering (`proxy_buffering off;` in nginx or `flush_interval -1` in Caddy) for `GET /api/v1/content/*/live` and `/_pressprout/dev/reload`.

### Built-in module shows "Needs server configuration"
- **Cause**: The module is toggled on in **Settings › Modules**, but a required boot flag is missing.
- **Fix**: Check the missing flag in the badge (for example: `downloads` needs `--private-files-dir` (add `--download-grant-key-file` to issue grants); `ai-assistant` needs `--ai-text-model`; `aegrail-gate` needs `--aegrail-gate-state`; `sso` needs `--oidc-config-file`). See [Modules & Capabilities Matrix](../reference/modules-and-capabilities.md).

### Scheduled articles, webhooks, or emails stay pending
- **Cause**: No `pressprout worker` process is running, or a queue is paused.
- **Fix**:
  1. Open **Tools › Queue** (`/admin/tools/queue`) and confirm at least one active worker heartbeat appears and the queue (`default`, `webhooks`, `critical`, `bulk`) is **Active** (not Paused).
  2. Start `pressprout worker` (no extra flags needed on an initialized site) or run `pressprout worker --once` to process due work and one batch per active queue. A single batch can leave a backlog. Check the individual job attempts afterward.
  3. Inspect failed jobs and attempt error details in **Tools › Queue › Jobs** and click **Retry**.

### Remote MCP client cannot connect or gets OAuth errors
- **Cause**: Either the `agents` module is off, the user's role lacks the `agents` capability, the client host is not in **AI & Agents › Agent settings › Allowed clients**, or a local client needs Loopback DCR enabled.
- **Fix**:
  1. Verify `agents` (and its dependency `api-keys`) are enabled in **Settings › Modules**.
  2. Verify the user's role holds `agents` in **Users › Roles**.
  3. In **AI & Agents › Agent settings**, add the client's metadata host (e.g. `claude.ai`, `vscode.dev`) or enable **Local loopback dynamic client registration** for desktop/CLI clients. For local HTTP development, start `serve` with `--remote-mcp-allow-loopback-http`.

### `pressprout check` or startup fails on schema version / migration lock
- **Cause**: Previous migration was interrupted, or binary expects a newer core schema than the database (when `PRESSPROUT_AUTO_MIGRATE=false`).
- **Fix**: Run `pressprout check` to see the exact DB schema version vs required version (`493`). Run `pressprout migrate` to apply pending core and compiled-module migrations safely.

### MySQL / MariaDB connection fails on startup
- **Cause**: DSN omitted the database name or `parseTime=true`.
- **Fix**: Ensure your `PRESSPROUT_DB_DSN_FILE` uses the format `user:pass@tcp(host:3306)/dbname?parseTime=true&multiStatements=false`.

### Public pages appear stale after editing a theme or setting
- **Cause**: An external CDN/reverse proxy is caching HTML beyond Pressprout's internal cache, or a theme in `--themes-dir` was edited in place instead of using `--theme-dir --watch-theme`.
- **Fix**: Click **Cache: Purge** in the Admin Bar (or **Tools › Diagnostics › Cache**) to flush Pressprout's in-process HTML cache, check `Cache` tab in the Debug Bar, and configure external CDN cache-control or an outbound webhook on `content.published` to purge edge caches.
