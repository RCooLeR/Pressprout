(() => {
  if (customElements.get("pressprout-admin-bar")) return;

  const ctxEl = document.getElementById("pressprout-admin-bar-ctx");
  if (!ctxEl) return;
  let ctx;
  try { ctx = JSON.parse(ctxEl.textContent || "{}"); } catch { return; }

  const adminBase = (ctx.admin_origin || "") + "/admin";
  const apiBase = (ctx.admin_origin || "") + "/api/v1";
  const sameOrigin = !ctx.admin_origin || ctx.admin_origin === window.location.origin;

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const fmtDur = (us) => us < 1000 ? `${us} µs` : `${(us / 1000).toFixed(2)} ms`;
  const fmtBytes = (b) => b < 1024 ? `${b} B` : b < 1048576 ? `${(b / 1024).toFixed(1)} KB` : `${(b / 1048576).toFixed(2)} MB`;

  async function apiFetch(path, opts = {}) {
    const headers = Object.assign({ "Accept": "application/json" }, opts.headers || {});
    if (opts.method && opts.method !== "GET" && opts.method !== "HEAD") {
      headers["X-Requested-With"] = "XMLHttpRequest";
    }
    const res = await fetch(apiBase + path, Object.assign({ credentials: "include" }, opts, { headers }));
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  }

  class PressproutAdminBar extends HTMLElement {
    constructor() {
      super();
      this.attachShadow({ mode: "open" });
      this.collapsed = Boolean(ctx.collapsed);
      this.debugOpen = Boolean(ctx.debug_enabled && !ctx.show_bar);
      this.debugTab = "overview";
      this.openMenu = null;
      this.traceData = null;
      this.logsData = null;
      this.cacheData = null;
      this.anonProbe = null;
      this.toast = "";
      this._onKeyDown = (e) => {
        if (e.altKey && e.shiftKey && e.key.toLowerCase() === "e" && ctx.capabilities?.edit_current && ctx.page?.content_id) {
          e.preventDefault();
          window.location.href = `${adminBase}/articles/${encodeURIComponent(ctx.page.content_id)}`;
        }
        if (e.key === "Escape" && this.openMenu) {
          this.openMenu = null;
          this.render();
        }
      };
      this._onDocClick = (e) => {
        if (this.openMenu && !e.composedPath().includes(this)) {
          this.openMenu = null;
          this.render();
        }
      };
    }

    connectedCallback() {
      this.applyHostOffset();
      this.render();
      document.addEventListener("keydown", this._onKeyDown);
      document.addEventListener("click", this._onDocClick);
      if (this.debugOpen && ctx.debug_enabled) this.loadDebugData();
    }

    disconnectedCallback() {
      document.removeEventListener("keydown", this._onKeyDown);
      document.removeEventListener("click", this._onDocClick);
      document.documentElement.style.removeProperty("--pressprout-admin-bar-height");
      document.documentElement.style.removeProperty("margin-block-start");
    }

    applyHostOffset() {
      if (ctx.show_bar && !this.collapsed) {
        document.documentElement.style.setProperty("--pressprout-admin-bar-height", "36px");
        document.documentElement.style.setProperty("margin-block-start", "36px");
      } else {
        document.documentElement.style.setProperty("--pressprout-admin-bar-height", "0px");
        document.documentElement.style.removeProperty("margin-block-start");
      }
    }

    showToast(msg) {
      this.toast = msg;
      this.render();
      setTimeout(() => { if (this.toast === msg) { this.toast = ""; this.render(); } }, 3200);
    }

    async savePrefs(patch) {
      if (!sameOrigin) return;
      try {
        await apiFetch("/session/preferences/toolbar", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(patch),
        });
      } catch { /* ignore */ }
    }

    async loadDebugData() {
      if (!sameOrigin || !ctx.capabilities?.debug_bar) return;
      const tasks = [];
      if (ctx.debug?.trace_id && !this.traceData) {
        tasks.push(apiFetch(`/diagnostics/${encodeURIComponent(ctx.debug.trace_id)}`).then((d) => { this.traceData = d; }).catch(() => {}));
      }
      tasks.push(apiFetch("/diagnostics/logs?limit=100").then((d) => { this.logsData = d; }).catch(() => {}));
      tasks.push(apiFetch("/cache/stats").then((d) => { this.cacheData = d; }).catch(() => {}));
      await Promise.all(tasks);
      this.render();
    }

    async purgeCache() {
      if (!sameOrigin || !ctx.capabilities?.cache_purge) return;
      try {
        const res = await apiFetch("/cache/purge", { method: "POST" });
        this.showToast(`Cache purged (${res.cleared_entries ?? 0} entries, gen ${res.settings_generation ?? "?"})`);
        this.cacheData = await apiFetch("/cache/stats").catch(() => this.cacheData);
        this.render();
      } catch (e) {
        this.showToast(`Cache purge failed: ${e.message}`);
      }
    }

    async probeAnonymous(trace) {
      if (!ctx.page?.content_id || this.probing) return;
      const report = (text) => {
        this.anonProbe = text;
        const status = this.shadowRoot.querySelector("[data-probe-result]");
        if (status) status.textContent = text;
      };
      this.probing = true;
      report(trace ? "Tracing uncached render…" : "Checking anonymous cache…");
      try {
        if (trace) {
          const result = await apiFetch(`/content/${encodeURIComponent(ctx.page.content_id)}/diagnostics`, { method: "POST" });
          report(`Uncached render: ${result.cache} · ${fmtDur(result.duration_us || 0)} · ${result.sql_calls || 0} SQL`);
        } else {
          const url = new URL(location.origin);
          url.pathname = ctx.page.path;
          const response = await fetch(url, {method: "HEAD", credentials: "omit", mode: "same-origin", redirect: "error", cache: "no-store"});
          if (!response.ok) throw new Error(`HTTP ${response.status}`);
          report(`Cache-Status: ${response.headers.get("Cache-Status") || "unknown"}`);
        }
      } catch (e) {
        report(`${trace ? "Trace" : "Cache check"} failed: ${e.message}`);
      } finally {
        this.probing = false;
      }
    }

    render() {
      const caps = ctx.capabilities || {};
      const page = ctx.page || {};
      const dbg = ctx.debug || null;
      const env = (ctx.environment || "").toLowerCase();
      const envTone = env === "production" ? "prod" : env === "staging" ? "staging" : env ? "local" : "";

      const deskLinks = [
        { label: "Dashboard", href: `${adminBase}/` },
        caps.create_types?.length ? { label: "Articles", href: `${adminBase}/articles` } : null,
        caps.media ? { label: "Media", href: `${adminBase}/media` } : null,
        caps.menus ? { label: "Menus", href: `${adminBase}/menus` } : null,
        caps.design ? { label: "Themes & Design", href: `${adminBase}/themes/design` } : null,
        caps.forms ? { label: "Forms", href: `${adminBase}/forms` } : null,
        caps.analytics ? { label: "Analytics", href: `${adminBase}/analytics` } : null,
        caps.diagnostics ? { label: "Diagnostics & Logs", href: `${adminBase}/tools/diagnostics` } : null,
        caps.settings ? { label: "Queue & Jobs", href: `${adminBase}/tools/queue` } : null,
        caps.users ? { label: "Users & Roles", href: `${adminBase}/users` } : null,
        caps.settings ? { label: "Settings", href: `${adminBase}/settings` } : null,
      ].filter(Boolean);

      const newItems = (caps.create_types || []).map((t) => ({
        label: t.label,
        href: `${adminBase}/articles/new?type=${encodeURIComponent(t.key)}`,
      }));

      const reqErrs = dbg?.errors ?? 0;
      const reqWarns = dbg?.warnings ?? 0;
      const totalErrs = this.logsData?.counts?.errors ?? dbg?.total_errors ?? 0;
      const totalWarns = this.logsData?.counts?.warnings ?? dbg?.total_warnings ?? 0;

      const styles = `
        :host { all: initial; font-family: system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; font-size: 13px; line-height: 1.4; color: #e8ecf1; }
        * { box-sizing: border-box; }
        a { color: inherit; text-decoration: none; }
        button { font: inherit; color: inherit; background: none; border: 0; cursor: pointer; padding: 0; }
        .bar { position: fixed; top: 0; left: 0; right: 0; height: 36px; z-index: 2147483000; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 0 10px; background: #161b22; color: #e8ecf1; border-bottom: 1px solid #2d3540; box-shadow: 0 2px 8px rgba(0,0,0,.22); }
        .group { display: flex; align-items: center; gap: 4px; min-width: 0; }
        .btn { display: inline-flex; align-items: center; gap: 6px; height: 26px; padding: 0 9px; border-radius: 5px; font-weight: 500; white-space: nowrap; transition: background .12s; }
        .btn:hover, .btn[aria-expanded="true"] { background: rgba(255,255,255,.11); }
        .btn-primary { background: #2f6f4e; color: #fff; }
        .btn-primary:hover { background: #39865f; }
        .pill { display: inline-flex; align-items: center; gap: 4px; height: 20px; padding: 0 7px; border-radius: 999px; font-size: 11px; font-weight: 600; letter-spacing: .02em; }
        .pill-env-local { background: #4a3a14; color: #ffd97d; border: 1px solid #8a6a1f; }
        .pill-env-staging { background: #143652; color: #8fd0ff; border: 1px solid #27689e; }
        .pill-env-prod { background: #4c1d24; color: #ffb3bc; border: 1px solid #9e3545; }
        .pill-warn { background: #5a3e0c; color: #ffd670; }
        .pill-err { background: #6b1d24; color: #ffb4bc; }
        .pill-log-err { background: #2c2530; color: #d6a9b1; border: 1px solid #4d333c; }
        .pill-ok { background: #1d4330; color: #9be8be; }
        @media (max-width: 960px) {
          .hide-md { display: none !important; }
        }
        @media (max-width: 720px) {
          .bar { padding: 0 6px; gap: 4px; }
          .btn { padding: 0 6px; gap: 4px; font-size: 12px; }
          .hide-sm { display: none !important; }
        }
        @media (max-width: 480px) {
          .hide-xs { display: none !important; }
        }
        .menu-wrap { position: relative; }
        .menu { position: absolute; top: 32px; left: 0; min-width: 196px; padding: 5px; border-radius: 7px; background: #1c222b; border: 1px solid #303946; box-shadow: 0 10px 28px rgba(0,0,0,.4); z-index: 2147483010; display: flex; flex-direction: column; gap: 1px; }
        .menu.right { left: auto; right: 0; }
        .menu a, .menu button { display: flex; align-items: center; justify-content: space-between; width: 100%; text-align: left; padding: 6px 9px; border-radius: 5px; font-size: 12.5px; }
        .menu a:hover, .menu button:hover { background: rgba(255,255,255,.09); }
        .menu hr { border: 0; border-top: 1px solid #2d3540; margin: 4px 0; }
        .collapsed-pill { position: fixed; top: 10px; right: 12px; z-index: 2147483000; display: inline-flex; align-items: center; gap: 6px; height: 32px; padding: 0 12px; border-radius: 999px; background: #161b22; color: #e8ecf1; border: 1px solid #303946; box-shadow: 0 4px 14px rgba(0,0,0,.32); font-weight: 600; }
        .collapsed-pill:hover { background: #212936; }
        .toast { position: fixed; top: 44px; right: 12px; z-index: 2147483020; padding: 7px 12px; border-radius: 6px; background: #1f2937; color: #f3f4f6; border: 1px solid #3b4758; box-shadow: 0 8px 20px rgba(0,0,0,.35); font-size: 12.5px; }
        .dbg-fab { position: fixed; bottom: 12px; right: 12px; z-index: 2147483000; display: inline-flex; align-items: center; gap: 7px; height: 32px; padding: 0 12px; border-radius: 999px; background: #161b22; color: #e8ecf1; border: 1px solid #303946; box-shadow: 0 4px 16px rgba(0,0,0,.36); font-weight: 600; }
        .drawer { position: fixed; left: 0; right: 0; bottom: 0; height: 320px; max-height: 62vh; z-index: 2147483005; background: #12161c; color: #e5eaf0; border-top: 2px solid #2f6f4e; box-shadow: 0 -8px 30px rgba(0,0,0,.45); display: flex; flex-direction: column; }
        .drawer-head { display: flex; align-items: center; justify-content: space-between; padding: 0 10px; height: 36px; background: #181e26; border-bottom: 1px solid #2a3340; gap: 8px; }
        .tabs { display: flex; align-items: center; gap: 2px; overflow-x: auto; }
        .tab { height: 28px; padding: 0 10px; border-radius: 5px; font-size: 12px; font-weight: 600; color: #9fb0c4; display: inline-flex; align-items: center; gap: 5px; white-space: nowrap; }
        .tab:hover { color: #fff; background: rgba(255,255,255,.07); }
        .tab.active { color: #fff; background: #263242; }
        .drawer-body { flex: 1; overflow: auto; padding: 12px 14px; font-size: 12.5px; }
        .kv { display: grid; grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); gap: 8px; margin-bottom: 12px; }
        .card { background: #181e27; border: 1px solid #28313e; border-radius: 6px; padding: 8px 10px; }
        .card-label { font-size: 11px; color: #8ea0b5; text-transform: uppercase; letter-spacing: .04em; }
        .card-val { font-size: 14px; font-weight: 600; margin-top: 2px; word-break: break-all; }
        table { width: 100%; border-collapse: collapse; margin-top: 6px; font-size: 12px; }
        th, td { text-align: left; padding: 6px 8px; border-bottom: 1px solid #232b36; vertical-align: top; }
        th { color: #93a4b8; font-weight: 600; background: #161c24; position: sticky; top: 0; }
        code { font-family: ui-monospace, SFMono-Regular, Consolas, monospace; font-size: 11.5px; background: #1e2631; padding: 1px 5px; border-radius: 4px; }
        .waterfall { display: flex; height: 14px; border-radius: 4px; overflow: hidden; background: #1e2631; margin: 8px 0 12px; }
        .wf-sql { background: #3b82f6; }
        .wf-render { background: #10b981; }
        .wf-other { background: #64748b; }
        .action-row { display: flex; flex-wrap: wrap; gap: 8px; margin: 8px 0 12px; }
        .action-btn { padding: 5px 10px; border-radius: 5px; background: #253040; border: 1px solid #37465b; font-size: 12px; font-weight: 600; }
        .action-btn:hover { background: #2f3e52; }
      `;

      let barHTML = "";
      if (ctx.show_bar && this.collapsed) {
        barHTML = `<button class="collapsed-pill" data-act="expand" title="Expand Pressprout Admin Bar">
          <span>Pressprout</span>
          ${dbg ? `<span class="pill pill-ok">${dbg.duration_ms.toFixed(1)} ms</span>` : ""}
          ${reqErrs > 0 ? `<span class="pill pill-err" title="Errors on this request">${reqErrs} err</span>` : totalErrs > 0 ? `<span class="pill pill-log-err" title="Instance error log count (0 on this request)">${totalErrs} log</span>` : ""}
        </button>`;
      } else if (ctx.show_bar) {
        barHTML = `<nav class="bar" aria-label="Pressprout Admin Bar">
          <div class="group">
            <div class="menu-wrap">
              <button class="btn" data-menu="desk" aria-expanded="${this.openMenu === "desk"}">
                <strong>Pressprout</strong> ▾
              </button>
              ${this.openMenu === "desk" ? `<div class="menu">${deskLinks.map((l) => `<a href="${esc(l.href)}">${esc(l.label)}</a>`).join("")}</div>` : ""}
            </div>
            ${env ? `<span class="pill pill-env-${envTone} hide-xs">${esc(env.toUpperCase())}</span>` : ""}
            ${caps.edit_current && page.content_id ? `<a class="btn btn-primary" href="${adminBase}/articles/${encodeURIComponent(page.content_id)}" title="Edit (Alt+Shift+E)">Edit <span class="hide-sm">${esc(page.type_label || page.type_key || "Page")}</span></a>` : ""}
            ${page.has_newer_draft && page.content_id ? `<a class="pill pill-warn hide-sm" href="${adminBase}/articles/${encodeURIComponent(page.content_id)}" title="Unpublished draft exists">Draft Rev ${page.latest_revision}</a>` : ""}
            ${page.status === 404 && caps.redirects ? `<a class="btn btn-primary" href="${adminBase}/seo/redirects?source=${encodeURIComponent(page.path || "")}">Create Redirect</a>` : ""}
            ${newItems.length ? `<div class="menu-wrap hide-md">
              <button class="btn" data-menu="new" aria-expanded="${this.openMenu === "new"}">+ New ▾</button>
              ${this.openMenu === "new" ? `<div class="menu">${newItems.map((i) => `<a href="${esc(i.href)}">${esc(i.label)}</a>`).join("")}</div>` : ""}
            </div>` : ""}
            ${caps.design ? `<a class="btn hide-md" href="${adminBase}/themes/design">Design</a>` : ""}
          </div>
          <div class="group">
            ${caps.cache_purge && sameOrigin ? `<button class="btn hide-md" data-act="purge" title="Purge site HTML cache">Cache: Purge</button>` : ""}
            ${caps.debug_bar ? `<button class="btn" data-act="toggle-debug" title="Toggle Debug Bar">
              Debug
              ${dbg ? `<span class="pill pill-ok hide-sm">${dbg.duration_ms.toFixed(1)} ms · ${dbg.sql_calls} SQL</span>` : ""}
              ${dbg && dbg.repeated_sql > 0 ? `<span class="pill pill-warn hide-sm">N+1 ×${dbg.repeated_sql}</span>` : ""}
              ${reqErrs > 0 ? `<span class="pill pill-err" title="Errors on this request">${reqErrs} err</span>` : reqWarns > 0 ? `<span class="pill pill-warn" title="Warnings on this request">${reqWarns} warn</span>` : totalErrs > 0 ? `<span class="pill pill-log-err hide-sm" title="Instance error log count (0 on this request)">${totalErrs} log</span>` : totalWarns > 0 ? `<span class="pill pill-warn hide-sm" title="Instance warning log count (0 on this request)">${totalWarns} log</span>` : ""}
            </button>` : ""}
            <button class="btn hide-xs" data-act="collapse" title="Collapse toolbar to corner pill">⌃</button>
            <div class="menu-wrap">
              <button class="btn" data-menu="user" aria-expanded="${this.openMenu === "user"}"><span class="hide-xs">${esc(ctx.username || "Account")}</span> ▾</button>
              ${this.openMenu === "user" ? `<div class="menu right">
                <a href="${adminBase}/profile">Profile &amp; Preferences</a>
                ${caps.cache_purge && sameOrigin ? `<button data-act="purge">Purge Site Cache</button>` : ""}
                ${caps.debug_bar && sameOrigin ? `<button data-act="toggle-debug-pref">${ctx.debug_enabled ? "Disable Debug Bar for me" : "Enable Debug Bar for me"}</button>` : ""}
                <hr>
                <button data-act="hide-bar">Hide Admin Bar</button>
              </div>` : ""}
            </div>
          </div>
        </nav>`;
      }

      let debugHTML = "";
      if (ctx.debug_enabled && !this.debugOpen && !ctx.show_bar) {
        debugHTML = `<button class="dbg-fab" data-act="toggle-debug">
          Debug · ${dbg ? `${dbg.duration_ms.toFixed(1)} ms · ${dbg.sql_calls} SQL` : "Ready"}
          ${reqErrs > 0 ? `<span class="pill pill-err">${reqErrs} err</span>` : totalErrs > 0 ? `<span class="pill pill-log-err">${totalErrs} log</span>` : ""}
        </button>`;
      } else if (this.debugOpen && caps.debug_bar) {
        debugHTML = this.renderDrawer(dbg, page, totalWarns, totalErrs);
      }

      const focused = this.shadowRoot.activeElement?.dataset.act;
      this.shadowRoot.innerHTML = `<style>${styles}</style>${barHTML}${this.toast ? `<div class="toast">${esc(this.toast)}</div>` : ""}${debugHTML}`;
      this.bindEvents();
      if (focused === "probe-anon" || focused === "trace-render") {
        this.shadowRoot.querySelector(`[data-act="${focused}"]`)?.focus({preventScroll: true});
      }
    }

    renderDrawer(dbg, page, totalWarns, totalErrs) {
      const t = this.traceData;
      const totalUS = t?.duration_us || (dbg ? Math.round(dbg.duration_ms * 1000) : 0);
      const sqlUS = (t?.operations || []).reduce((acc, o) => acc + (o.duration_us || 0), 0);
      const renderUS = t?.render_us || 0;
      const sqlPct = totalUS > 0 ? Math.min(100, Math.round((sqlUS / totalUS) * 100)) : 0;
      const renderPct = totalUS > 0 ? Math.min(100 - sqlPct, Math.round((renderUS / totalUS) * 100)) : 0;
      const otherPct = Math.max(0, 100 - sqlPct - renderPct);

      let body = "";
      if (!ctx.debug_enabled) {
        body = `<p>Per-user Debug Bar capture is currently turned off for your account. Enable it below or in Profile › Preferences so every request captures a full live trace.</p>
          <div class="action-row"><button class="action-btn" data-act="toggle-debug-pref">Enable Debug Bar for all my requests</button></div>`;
      } else if (this.debugTab === "overview") {
        body = `
          <div class="waterfall" title="SQL ${sqlPct}% · Render ${renderPct}% · Other ${otherPct}%">
            <div class="wf-sql" style="width:${sqlPct}%"></div>
            <div class="wf-render" style="width:${renderPct}%"></div>
            <div class="wf-other" style="width:${otherPct}%"></div>
          </div>
          <div class="kv">
            <div class="card"><div class="card-label">Route &amp; Status</div><div class="card-val">${esc(t?.method || "GET")} ${esc(t?.route_path || page.path || "/")} · ${page.status || t?.status_code || 200}</div></div>
            <div class="card"><div class="card-label">Total Time</div><div class="card-val">${fmtDur(totalUS)} (Render ${fmtDur(renderUS)})</div></div>
            <div class="card"><div class="card-label">SQL Queries</div><div class="card-val">${t?.sql_calls ?? dbg?.sql_calls ?? 0} calls · ${(t?.repeated_sql?.length ?? dbg?.repeated_sql ?? 0)} N+1 shapes</div></div>
            <div class="card"><div class="card-label">Cache Decision</div><div class="card-val">${esc(t?.cache || dbg?.cache || "—")} (${esc(t?.outcome || dbg?.outcome || "—")})</div></div>
            <div class="card"><div class="card-label">Revision / Theme Gen</div><div class="card-val">Rev ${t?.revision || page.revision || "—"} · Theme gen ${t?.theme_generation || "—"}</div></div>
            <div class="card"><div class="card-label">Trace ID</div><div class="card-val"><code>${esc(dbg?.trace_id || t?.id || "—")}</code></div></div>
          </div>
          <div class="action-row">
            <a class="action-btn" href="${adminBase}/tools/diagnostics">Open Full Inspector in Desk</a>
            ${page.content_id ? `<button class="action-btn" data-act="probe-anon">Probe Anonymous Cache</button>` : ""}
            ${page.content_id && sameOrigin ? `<button class="action-btn" data-act="trace-render">Trace uncached render</button>` : ""}
            ${ctx.capabilities?.cache_purge ? `<button class="action-btn" data-act="purge">Purge Site Cache</button>` : ""}
          </div>
        `;
      } else if (this.debugTab === "sql") {
        const ops = t?.operations || [];
        const rep = t?.repeated_sql || [];
        body = `
          <div class="kv">
            <div class="card"><div class="card-label">Total SQL Calls</div><div class="card-val">${t?.sql_calls ?? dbg?.sql_calls ?? 0}</div></div>
            <div class="card"><div class="card-label">Repeated Shapes (N+1)</div><div class="card-val">${rep.length}</div></div>
            <div class="card"><div class="card-label">Captured Timeline Time</div><div class="card-val">${fmtDur(sqlUS)}</div></div>
          </div>
          ${rep.length ? `<strong>Repeated SQL Shapes (N+1 Warning)</strong><table><thead><tr><th>Operation</th><th>Calls</th><th>Total Time</th><th>Fingerprint</th></tr></thead><tbody>${rep.map((r) => `<tr><td><code>${esc(r.name)}</code></td><td><span class="pill pill-warn">${r.calls}×</span></td><td>${fmtDur(r.duration_us)}</td><td><code>${esc(r.fingerprint)}</code></td></tr>`).join("")}</tbody></table>` : ""}
          <table><thead><tr><th>#</th><th>Operation</th><th>Duration</th><th>Fingerprint</th></tr></thead><tbody>${ops.length ? ops.map((o, i) => `<tr><td>${i + 1}</td><td><code>${esc(o.name)}</code></td><td>${fmtDur(o.duration_us)}</td><td><code>${esc(o.fingerprint)}</code></td></tr>`).join("") : `<tr><td colspan="4">No SQL operations captured on this request.</td></tr>`}</tbody></table>
        `;
      } else if (this.debugTab === "cache") {
        const c = this.cacheData;
        const hitRate = c && (c.hits + c.misses) > 0 ? `${Math.round((c.hits / (c.hits + c.misses)) * 100)}%` : "—";
        body = `
          <div class="kv">
            <div class="card"><div class="card-label">This Request</div><div class="card-val">${esc(t?.cache || dbg?.cache || "bypass_cookie")}</div></div>
            <div class="card"><div class="card-label">Instance Hit Ratio</div><div class="card-val">${hitRate} (${c?.hits ?? 0} hits / ${c?.misses ?? 0} misses)</div></div>
            <div class="card"><div class="card-label">Memory Used</div><div class="card-val">${c ? `${fmtBytes(c.bytes)} / ${fmtBytes(c.max_bytes)} (${c.entries}/${c.max_entries})` : "—"}</div></div>
            <div class="card"><div class="card-label">Bypasses / Evictions</div><div class="card-val">${c ? `${c.bypasses} bypasses · ${c.evictions} evictions` : "—"}</div></div>
          </div>
          <div class="action-row">
            ${page.content_id ? `<button class="action-btn" data-act="probe-anon">Probe Anonymous Cache</button>` : ""}
            ${page.content_id && sameOrigin ? `<button class="action-btn" data-act="trace-render">Trace uncached render</button>` : ""}
            ${ctx.capabilities?.cache_purge ? `<button class="action-btn" data-act="purge">Purge Site Cache</button>` : ""}
          </div>
        `;
      } else if (this.debugTab === "theme") {
        const lk = t?.template_lookup;
        body = `
          <div class="kv">
            <div class="card"><div class="card-label">Winning Template</div><div class="card-val"><code>${esc(t?.template || dbg?.template || "—")}</code></div></div>
            <div class="card"><div class="card-label">Source</div><div class="card-val">${esc(t?.template_source || "—")}</div></div>
            <div class="card"><div class="card-label">Locale</div><div class="card-val">${esc(lk?.locale || page.locale || "—")}</div></div>
            <div class="card"><div class="card-label">Navigation Menu</div><div class="card-val">${esc(t?.navigation_key || "—")} ${t?.navigation_generation != null ? `(gen ${t.navigation_generation})` : ""}</div></div>
          </div>
          ${lk ? `<table><thead><tr><th>Field</th><th>Values</th></tr></thead><tbody>
            <tr><td>Lookup candidates</td><td>${(lk.candidates || []).map((c) => `<code>${esc(c)}</code>`).join(" → ") || "—"}</td></tr>
            <tr><td>Theme inheritance</td><td>${(lk.packages || []).map((p) => `<code>${esc(p)}</code>`).join(" → ") || "—"}</td></tr>
            <tr><td>Shared templates</td><td>${(lk.dependencies || []).map((d) => `<code>${esc(d)}</code>`).join(", ") || "—"}</td></tr>
            <tr><td>Message catalogs</td><td>${(lk.catalogs || []).map((c) => `<code>${esc(c)}</code>`).join(" → ") || "—"}</td></tr>
          </tbody></table>` : "<p>Template lookup details are available when rendering a page.</p>"}
        `;
      } else if (this.debugTab === "blocks") {
        const br = t?.block_renders || [];
        const oh = t?.outbound_http || [];
        body = `
          <div class="kv">
            <div class="card"><div class="card-label">Module Block Calls</div><div class="card-val">${t?.block_render_calls ?? 0}</div></div>
            <div class="card"><div class="card-label">Omitted Blocks</div><div class="card-val">${t?.omitted_module_blocks ?? 0}</div></div>
            <div class="card"><div class="card-label">Outbound HTTP Calls</div><div class="card-val">${oh.length}</div></div>
          </div>
          ${br.length ? `<table><thead><tr><th>Module</th><th>Block</th><th>Version</th><th>Calls</th><th>Failures</th><th>Total</th><th>Max</th></tr></thead><tbody>${br.map((b) => `<tr><td><code>${esc(b.module)}</code></td><td><code>${esc(b.block)}</code></td><td>v${b.version}</td><td>${b.calls}</td><td>${b.failures}</td><td>${fmtDur(b.duration_us)}</td><td>${fmtDur(b.max_duration_us)}</td></tr>`).join("")}</tbody></table>` : "<p>No module block renders on this request.</p>"}
        `;
      } else if (this.debugTab === "logs") {
        const items = this.logsData?.items || [];
        body = `
          <div class="action-row">
            <button class="action-btn" data-act="refresh-debug">Refresh Logs</button>
            <a class="action-btn" href="${adminBase}/tools/diagnostics">Open Full Log Viewer</a>
          </div>
          <table><thead><tr><th>Time</th><th>Level</th><th>Message</th><th>Source</th><th>Attrs</th></tr></thead><tbody>
            ${items.length ? items.map((e) => `<tr>
              <td><code>${esc(new Date(e.time).toLocaleTimeString())}</code></td>
              <td><span class="pill ${e.level === "error" ? "pill-err" : "pill-warn"}">${esc(e.level.toUpperCase())}</span></td>
              <td>${esc(e.message)}${e.trace_id && e.trace_id === dbg?.trace_id ? ` <span class="pill pill-ok">this request</span>` : ""}</td>
              <td><code>${esc(e.source || "—")}</code></td>
              <td>${e.attrs ? Object.entries(e.attrs).map(([k, v]) => `<code>${esc(k)}=${esc(v)}</code>`).join(" ") : "—"}</td>
            </tr>`).join("") : `<tr><td colspan="5">No warnings or errors recorded on this instance.</td></tr>`}
          </tbody></table>
        `;
      }

      if (page.content_id && ctx.debug_enabled && ["overview", "cache"].includes(this.debugTab)) {
        body += `<div role="status" data-probe-result>${esc(this.anonProbe)}</div>`;
      }

      const tabs = [
        { id: "overview", label: "Overview" },
        { id: "sql", label: `SQL (${t?.sql_calls ?? dbg?.sql_calls ?? 0})` },
        { id: "cache", label: "Cache" },
        { id: "theme", label: "Theme & Templates" },
        { id: "blocks", label: "Blocks & Modules" },
        { id: "logs", label: `Errors & Warnings (${totalErrs}/${totalWarns})` },
      ];

      return `<section class="drawer" aria-label="Pressprout Debug Bar">
        <div class="drawer-head">
          <div class="tabs">${tabs.map((tb) => `<button class="tab ${this.debugTab === tb.id ? "active" : ""}" data-tab="${tb.id}">${esc(tb.label)}</button>`).join("")}</div>
          <div class="group">
            <button class="btn" data-act="refresh-debug" title="Refresh">↻</button>
            <button class="btn" data-act="toggle-debug" title="Close Debug Bar">✕</button>
          </div>
        </div>
        <div class="drawer-body">${body}</div>
      </section>`;
    }

    bindEvents() {
      this.shadowRoot.querySelectorAll("[data-menu]").forEach((el) => {
        el.addEventListener("click", (e) => {
          e.stopPropagation();
          const m = el.getAttribute("data-menu");
          this.openMenu = this.openMenu === m ? null : m;
          this.render();
        });
      });
      this.shadowRoot.querySelectorAll("[data-tab]").forEach((el) => {
        el.addEventListener("click", () => {
          this.debugTab = el.getAttribute("data-tab");
          this.render();
        });
      });
      this.shadowRoot.querySelectorAll("[data-act]").forEach((el) => {
        el.addEventListener("click", async () => {
          const act = el.getAttribute("data-act");
          if (act === "collapse") {
            this.collapsed = true;
            this.openMenu = null;
            this.applyHostOffset();
            this.render();
            this.savePrefs({ collapsed: true });
          } else if (act === "expand") {
            this.collapsed = false;
            this.applyHostOffset();
            this.render();
            this.savePrefs({ collapsed: false });
          } else if (act === "hide-bar") {
            ctx.show_bar = false;
            this.openMenu = null;
            this.applyHostOffset();
            this.render();
            this.savePrefs({ show_admin_bar: false });
          } else if (act === "toggle-debug") {
            this.debugOpen = !this.debugOpen;
            this.render();
            if (this.debugOpen) this.loadDebugData();
          } else if (act === "toggle-debug-pref") {
            const next = !ctx.debug_enabled;
            await this.savePrefs({ debug_bar_enabled: next });
            window.location.reload();
          } else if (act === "refresh-debug") {
            this.traceData = null;
            this.loadDebugData();
          } else if (act === "purge") {
            this.purgeCache();
          } else if (act === "probe-anon" || act === "trace-render") {
            this.probeAnonymous(act === "trace-render");
          }
        });
      });
    }
  }

  customElements.define("pressprout-admin-bar", PressproutAdminBar);
})();
