// A mocked desk for the Appearance browser suites: the desk bundle served under the admin
// content security policy, and an in-memory theme API (catalog, details, screenshots, selection
// with its history, visual design, preview links). Not a test file itself.
import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

export const origin = "http://desk.localhost";
export const adminCSP = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'";
export const siteID = "10000000-0000-4000-8000-000000000010";
export const visualID = "pressprout-visual.s1000000000004000.s8000000000000010";
export const customID = "pressprout-custom.s1000000000004000.s8000000000000010";
// A 1×1 PNG: the grid only needs bytes the browser decodes.
export const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64");
export const release = (id, version, digit) => ({id, version, digest:digit.repeat(64)});

let bundle;
export async function deskBundle() {
  bundle ??= build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"})
    .then(result => result.outputFiles[0].text);
  return bundle;
}

export const type = {type_id:"10000000-0000-4000-8000-000000000002", key:"article", label:"Article"};
export const article = {
  content_id:"10000000-0000-4000-8000-000000000001", type_id:type.type_id, title:"Draft for preview", locale:"en",
  slug:"draft-for-preview", version:3, draft_revision:2, schema_version:1, values:[],
  body:{format:"pressprout.blocks", version:1, blocks:[]},
};

/**
 * The theme API state. releases: installed references; details: id@version → details body;
 * selection: {generation (string, sent as an exact JSON number), active, previous}.
 */
export function themeAPI({releases, details, selection, actor = "10000000-0000-4000-8000-000000000009"}) {
  const state = {releases: [...releases], details: {...details}, selection: {...selection}, history: [], requests: [],
    hold: null, rollbackConflict: false, savedDesign: undefined, design: undefined};
  // The history starts with the selection's current generation, recorded from the command line.
  if (selection.generation !== "0") state.history.push({generation: selection.generation, release: selection.active});
  const exact = value => JSON.stringify(value).replace(/"generation":"(\d+)"/g, '"generation":$1');
  const record = (active) => {
    const previous = state.selection.active;
    const generation = String(BigInt(state.selection.generation) + 1n);
    state.selection = {generation, active, previous, actor_id: actor};
    state.history.unshift({generation, release: active, actor_id: actor, actor: "administrator", activated_at: "2026-11-28T14:02:00Z"});
  };
  async function handle(route, role, path, query, method, body, tag) {
    const json = (value, status = 200) => route.fulfill({status, contentType: "application/json", body: typeof value === "string" ? value : exact(value)});
    if (path === "/api/v1/themes/selection" && method === "GET") return json(state.selection);
    if (path === "/api/v1/themes/selection" && method === "PUT") {
      if (state.hold) await state.hold;
      assert.equal(tag, `"${state.selection.generation}"`);
      record(body);
      return json(state.selection);
    }
    if (path === "/api/v1/themes/selection/rollback") {
      if (state.rollbackConflict) {
        state.rollbackConflict = false;
        record(state.releases.at(-1));
        return json({detail: "Theme generation changed."}, 412);
      }
      assert.equal(tag, `"${state.selection.generation}"`);
      record(body.restore_default ? null : state.selection.previous);
      return json(state.selection);
    }
    if (path === "/api/v1/themes/selection/history") {
      const before = query.get("before");
      const rows = state.history.filter(row => !before || Number(row.generation) < Number(before));
      const limit = Number(query.get("limit") ?? 20);
      const page = rows.slice(0, limit);
      return json({items: page.map(row => ({...row, generation: String(row.generation)})), ...(rows.length > limit ? {next: String(page.at(-1).generation)} : {})});
    }
    if (path === "/api/v1/themes/releases") {
      const after = query.get("after");
      const start = after ? state.releases.findIndex(item => `${item.id}@${item.version}` === after) + 1 : 0;
      const limit = Number(query.get("limit") ?? 20);
      const items = state.releases.slice(start, start + limit);
      return json({items, ...(start + limit < state.releases.length ? {next: `${items.at(-1).id}@${items.at(-1).version}`} : {})});
    }
    const releaseMatch = /^\/api\/v1\/themes\/releases\/([^/]+)\/([^/]+)(\/screenshot)?$/.exec(path);
    if (releaseMatch) {
      const [, id, version, screenshot] = releaseMatch.map(part => part && decodeURIComponent(part));
      const known = state.releases.find(item => item.id === id && item.version === version);
      if (!known || query.get("digest") !== known.digest || [...query.keys()].length !== 1) return json({detail: "Not installed."}, 404);
      const described = state.details[`${id}@${version}`] ?? {};
      if (screenshot) return described.screenshot ? route.fulfill({contentType: "image/png", body: png}) : json({detail: "No screenshot."}, 404);
      return json({...known, screenshot: false, theme_api: "^1.0.0", default_locale: "en", visual: id === visualID, customized: id === customID,
        tokens: [], parents: [], templates: [], partials: [], layouts: [], navigation: [{location: "primary", templates: []}], locales: ["en"],
        assets: [], ...described});
    }
    if (path === "/api/v1/themes/customizations" && method === "POST") {
      // Like the server: the base's tokens with the changed values, one release per set of values.
      const base = state.releases.find(item => item.id === body.base.id && item.version === body.base.version && item.digest === body.base.digest);
      if (!base) return json({detail: "Not installed."}, 404);
      const parent = state.details[`${base.id}@${base.version}`];
      const values = Object.entries(body.values).sort(([a], [b]) => a < b ? -1 : 1).map(([key, value]) => key + "=" + value).join(";");
      const serial = String(state.customizations = (state.customizations ?? 0) + 1);
      const saved = state.releases.find(item => item.id === customID && state.details[`${item.id}@${item.version}`]?.values === values) ??
        release(customID, `7${serial}.1.1`, serial.at(-1) === "1" ? "e" : "f");
      if (!state.releases.includes(saved)) {
        state.releases.push(saved);
        state.details[`${saved.id}@${saved.version}`] = {values, customized: true, parents: [{...base, name: parent.name}],
          tokens: parent.tokens.map(token => body.values[token.key] ? {...token, value: body.values[token.key]} : token)};
      }
      return json({release: saved});
    }
    if (path === "/api/v1/themes/design/menus/en" || path === "/api/v1/themes/design/menus/uk") {
      assert.equal(role, "administrator");
      return json({items: [{key: "journal-links", version: 1}]});
    }
    if (path === "/api/v1/themes/design") {
      assert.equal(role, "administrator");
      if (method === "POST") {
        state.savedDesign = body.design;
        const saved = state.releases.some(item => item.id === visualID) ? release(visualID, "412.88.3902", "e") : release(visualID, "412.88.3901", "d");
        if (!state.releases.some(item => item.digest === saved.digest)) state.releases.push(saved);
        return json({design: state.savedDesign, release: saved}, 201);
      }
      if (query.has("id")) {
        const saved = state.releases.find(item => item.id === query.get("id") && item.version === query.get("version"));
        assert.ok(saved && saved.digest === query.get("digest"));
        return json({design: state.savedDesign, release: saved});
      }
      return json({design: state.design ?? {accent: "#a34831", surface: "#faf6ea", text: "#262321", width: "reading", font: "sans", header: "title-tagline"}});
    }
    if (path === `/api/v1/content/${article.content_id}/previews`) return json({id: "test-preview", url: "https://public.example/admin-preview", expires_at: new Date(await route.request().frame().evaluate(() => Date.now() + 60_000)).toISOString()});
    if (path === "/api/v1/types") return json({items: [type]});
    if (path === "/api/v1/types/" + type.type_id) return json({version: 1, definition: {...type, fields: []}});
    if (path === "/api/v1/content") return json({items: [article]});
    if (path === "/api/v1/content/" + article.content_id) return json(article);
    return json({items: [], layouts: []});
  }
  return {state, handle};
}

/** Opens the desk for a role on a fresh context, routing every request to the mock. */
export async function openDesk(browser, api, role, session = {}, {css} = {}) {
  const script = await deskBundle();
  const context = await browser.newContext({locale: "en-US"});
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const {pathname: path, searchParams} = new URL(request.url());
    const method = request.method();
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType: "text/html", headers: {"Content-Security-Policy": adminCSP},
      body: '<!doctype html><html><head>' + (css ? '<link rel="stylesheet" href="/admin.css">' : "") +
        '</head><body><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/bundle.js") return route.fulfill({contentType: "application/javascript", body: script});
    if (path === "/admin.css" && css) return route.fulfill({contentType: "text/css", body: css});
    const body = request.postDataJSON();
    const tag = request.headers()["if-match"];
    api.state.requests.push({role, path, method, tag, body, query: searchParams.toString()});
    if (path === "/api/v1/session") return route.fulfill({json: {
      username: role, role, can_preview: true, public_origin: "https://public.example", site_id: siteID,
      can_list_theme_releases: role !== "legacy", capabilities: ["content", ...(role === "administrator" ? ["themes"] : [])],
      site_languages: {default: "en", locales: ["en", "uk"]}, ...session,
    }});
    return api.handle(route, role, path, searchParams, method, body, tag);
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  const errors = [];
  page.on("pageerror", error => errors.push(error));
  page.on("console", message => { if (message.type() === "error" && /Content Security Policy/i.test(message.text())) errors.push(new Error(message.text())); });
  await page.goto(origin + "/admin/");
  return {page, errors, context};
}

export const calls = (api, role, path, method) => api.state.requests.filter(item => item.role === role && item.path === path && item.method === method);
