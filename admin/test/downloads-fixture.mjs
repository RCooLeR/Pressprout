import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";

// A mocked desk for the Downloads browser suites: the real bundle and stylesheet, a signed-in
// operator and an in-memory model of the download endpoints that records every API request.

export const origin = "http://desk.localhost";
export const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const day = 86_400_000;
export const today = () => new Date(Math.floor(Date.now() / day) * day);
export const isoDay = time => new Date(time).toISOString().slice(0, 10);

let bundle;
async function deskBundle() {
  bundle ??= Promise.all([
    build({entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic"}),
    build({absWorkingDir: fileURLToPath(new URL("../", import.meta.url)), entryPoints: ["styles/desk.scss"], plugins: [deskSassPlugin()],
      bundle: true, write: false, external: ["/admin/*"]}),
  ]).then(([script, styles]) => ({script: script.outputFiles[0].text, styles: styles.outputFiles[0].text}));
  return bundle;
}

export function version(number, name, type = "application/pdf") {
  return {version_id: id(number), file_id: id(number + 500), name, detected_type: type, bytes: 4_402_118, sha256: "9f2c".padEnd(64, "a"),
    uploaded_at: "2026-11-20T10:00:00Z", created_at: "2026-11-20T10:00:00Z", editorial: false, grants_issued: 0, transfers: 0, notes: "", notes_revision: 0};
}

/** The site's downloads, newest first, as the list endpoint orders them with order=newest. */
export function model() {
  const past = new Date(Date.now() - 30 * day).toISOString();
  const packages = [
    {package_id: id(1), label: "Field guide", grant_quota: 500, grants_issued: 212, download_limit: 3, revoked: false, version_count: 2, transfers: 1284,
      terms_required: true, password_protected: false, created_at: "2026-11-02T14:10:00Z", terms_version: 2, password_version: 0, revision: 1,
      versions: [{...version(11, "field-guide-v2.pdf"), grants_issued: 38, transfers: 61}, {...version(10, "field-guide.pdf"), uploaded_at: "2026-11-02T14:00:00Z", grants_issued: 174, transfers: 1223}]},
    {package_id: id(2), label: "Planting calendar", grant_quota: 0, grants_issued: 9, account_download_limit: 5, revoked: false, version_count: 1, transfers: 96,
      terms_required: false, password_protected: true, created_at: "2026-10-19T08:00:00Z", terms_version: 0, password_version: 1, revision: 1,
      versions: [version(12, "planting-calendar.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")]},
    {package_id: id(3), label: "Seed catalogue 2026", grant_quota: 0, grants_issued: 40, revoked: true, version_count: 1, transfers: 530,
      terms_required: false, password_protected: false, created_at: "2026-08-14T08:00:00Z", terms_version: 0, password_version: 0, revision: 1, versions: [version(13, "seed-catalogue.pdf")]},
    {package_id: id(4), label: "Member handbook", grant_quota: 0, grants_issued: 300, revoked: false, expires_at: past, version_count: 1, transfers: 2019,
      terms_required: true, password_protected: false, created_at: "2025-12-01T08:00:00Z", terms_version: 4, password_version: 0, revision: 1, versions: [version(14, "handbook.pdf")]},
  ];
  const grants = [
    {grant_id: id(901), version_id: id(11), file_name: "field-guide-v2.pdf", issued_at: "2026-11-28T09:00:00Z", expires_at: new Date(Date.now() + day).toISOString(),
      revoked: false, current: true, download_limit: 3, downloads_used: 1, account_bound: true, terms_accepted: 2},
    {grant_id: id(900), version_id: id(10), file_name: "field-guide.pdf", issued_at: "2026-11-12T09:00:00Z", expires_at: "2026-11-12T10:00:00Z",
      revoked: false, current: true, download_limit: 3, downloads_used: 3, account_bound: false, terms_accepted: 1},
  ];
  const library = [version(20, "field-guide-v3.pdf"), version(11, "field-guide-v2.pdf"), version(21, "seed-list.csv", "text/csv")];
  const users = [{user_id: id(601), username: "alder", version: 1, role: "subscriber"}, {user_id: id(602), username: "alma", version: 1, role: "subscriber"}, {user_id: id(603), username: "birch", version: 1, role: "subscriber"}];
  return {packages, grants, library, users, canIssue: true, created: undefined, revoked: [], revokedGrants: [], added: [], passwords: [],
    labels: [], limits: [], impacts: [], notes: [], removed: [], issued: []};
}

const summary = item => Object.fromEntries(Object.entries(item).filter(([key]) => !["versions", "terms_version", "password_version", "revision"].includes(key)));
/** What a limits change does to the issued grants, computed the way the server describes it. */
function impact(data, item, body) {
  const live = data.grants.filter(grant => !grant.revoked && grant.current && Date.parse(grant.expires_at) > Date.now());
  const stopped = live.filter(grant => body.download_limit > 0 && grant.downloads_used >= body.download_limit).length;
  const shortened = body.expires_at ? live.filter(grant => Date.parse(grant.expires_at) > Date.parse(body.expires_at)).length : 0;
  return {active_grants: live.length, exhausted_grants: stopped, shortened_grants: shortened, affected_grants: stopped + shortened,
    exhausted_accounts: 0, quota_reached: body.quota > 0 && item.grants_issued >= body.quota};
}
const state = item => item.revoked ? "revoked" : item.expires_at && Date.parse(item.expires_at) <= Date.now() ? "expired" : "active";

/** Opens a browser page on the mocked desk. extra(route, url, request) may answer first. */
export async function openDesk({data = model(), extra, locale = "en-US", viewport} = {}) {
  const {script, styles} = await deskBundle();
  const requests = [];
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const page = await browser.newPage({locale, viewport});
  page.setDefaultTimeout(6_000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (payload, status = 200) => route.fulfill({json: payload, status});
    if (/^\/admin\/[^.]*$/.test(url.pathname)) return route.fulfill({contentType: "text/html",
      body: '<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (url.pathname === "/style.css") return route.fulfill({contentType: "text/css", body: styles});
    if (url.pathname === "/bundle.js") return route.fulfill({contentType: "application/javascript", body: script});
    if (url.pathname.startsWith("/api/v1/")) requests.push(`${method} ${url.pathname}${url.search}`);
    if (extra && await extra(route, url, request, data)) return;
    if (url.pathname === "/api/v1/session") return json({username: "operator", role: "admin", site_id: id(98), user_id: id(99),
      public_origin: "https://public.example", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]});
    if (url.pathname === "/api/v1/users" && method === "GET") {
      const prefix = url.searchParams.get("prefix") ?? "";
      return json({items: data.users.filter(user => user.username.startsWith(prefix)).slice(0, Number(url.searchParams.get("limit") ?? 50))});
    }
    if (url.pathname === "/api/v1/downloads/packages/counts") {
      const count = name => data.packages.filter(item => state(item) === name).length;
      return json({all: data.packages.length, active: count("active"), expired: count("expired"), revoked: count("revoked")});
    }
    if (url.pathname === "/api/v1/downloads/packages" && method === "GET") {
      const status = url.searchParams.get("status") ?? "";
      const search = (url.searchParams.get("s") ?? "").toLowerCase();
      const limit = Number(url.searchParams.get("limit") ?? 50);
      const after = url.searchParams.get("after");
      let rows = data.packages.filter(item => (!status || state(item) === status) && item.label.toLowerCase().includes(search));
      if (after) rows = rows.slice(rows.findIndex(item => item.package_id === after) + 1);
      const page = rows.slice(0, limit).map(summary);
      return json({items: page, ...(rows.length > limit ? {next: page[page.length - 1].package_id} : {})});
    }
    if (url.pathname === "/api/v1/downloads/packages" && method === "POST") {
      data.created = request.postDataJSON();
      data.createdBody = request.postData();
      data.packages.unshift({package_id: id(50), label: data.created.label, grant_quota: data.created.quota ?? 0, grants_issued: 0,
        download_limit: data.created.download_limit, account_download_limit: data.created.account_download_limit, revoked: false,
        expires_at: data.created.expires_at, version_count: data.created.version_ids.length, transfers: 0, terms_required: !!data.created.terms,
        password_protected: false, created_at: new Date().toISOString(), terms_version: data.created.terms ? 1 : 0, password_version: 0,
        versions: data.created.version_ids.map(versionID => ({...data.library.find(item => item.version_id === versionID)}))});
      return json({package_id: id(50)}, 201);
    }
    const one = /^\/api\/v1\/downloads\/packages\/([^/]+)(\/.*)?$/.exec(url.pathname);
    if (one) {
      const item = data.packages.find(candidate => candidate.package_id === one[1]);
      if (!item) return json({title: "Not found", detail: "The resource was not found."}, 404);
      const rest = one[2] ?? "";
      if (rest === "" && method === "GET") return json(item);
      if (rest === "/files" && method === "POST") {
        const versionID = request.postDataJSON().version_id;
        data.added.push(versionID);
        const picked = data.library.find(candidate => candidate.version_id === versionID);
        item.versions = [{...picked, grants_issued: 0, transfers: 0}, ...item.versions];
        item.version_count = item.versions.length;
        return json(item);
      }
      if (rest === "/revoke" && method === "POST") {
        data.revoked.push(item.package_id);
        item.revoked = true;
        for (const grant of data.grants) grant.current = false;
        return route.fulfill({status: 204, body: ""});
      }
      if (rest === "/label" && method === "PUT") {
        const body = request.postDataJSON();
        data.labels.push({tag: request.headers()["if-match"], label: body.label});
        if (request.headers()["if-match"] !== `"${item.revision}"`) return json(item, 412);
        item.label = body.label;
        item.revision++;
        return json(item);
      }
      if (rest === "/limits/impact" && method === "POST") return json(impact(data, item, request.postDataJSON()));
      if (rest === "/limits" && method === "PUT") {
        const body = request.postDataJSON();
        data.limits.push({tag: request.headers()["if-match"], body});
        const problem = (status, code, detail) => json({type: "urn:pressprout:problem:" + code, title: detail, detail, status}, status);
        if (request.headers()["if-match"] !== `"${item.revision}"`) return json(item, 412);
        if (item.revoked) return problem(409, "download-closed", "The download is revoked.");
        if ((body.account_download_limit === 0) !== !item.account_download_limit) return problem(409, "download-account-mode", "The account limit cannot change between 0 and above 0.");
        if (body.expires_at && Date.parse(body.expires_at) <= Date.now()) return problem(422, "invalid", "The expiry must be in the future.");
        const result = impact(data, item, body);
        for (const grant of data.grants) grant.download_limit = body.download_limit;
        Object.assign(item, {grant_quota: body.quota, download_limit: body.download_limit || undefined,
          account_download_limit: body.account_download_limit || undefined, expires_at: body.expires_at ?? undefined});
        item.revision++;
        return json({package: item, impact: result});
      }
      const file = /^\/files\/([^/]+)(\/notes)?$/.exec(rest);
      if (file && file[2] && method === "PUT") {
        const bound = item.versions.find(candidate => candidate.version_id === file[1]);
        if (!bound) return json({title: "Not found"}, 404);
        const body = request.postDataJSON();
        data.notes.push({tag: request.headers()["if-match"], version: file[1], notes: body.notes});
        if (request.headers()["if-match"] !== `"${bound.notes_revision}"`) return json({version_id: bound.version_id, notes: bound.notes, notes_revision: bound.notes_revision}, 412);
        bound.notes = body.notes.trim();
        bound.notes_revision++;
        return json({version_id: bound.version_id, notes: bound.notes, notes_revision: bound.notes_revision});
      }
      if (file && !file[2] && method === "DELETE") {
        const bound = item.versions.find(candidate => candidate.version_id === file[1]);
        const problem = (code, detail) => json({type: "urn:pressprout:problem:" + code, title: detail, detail, status: 409}, 409);
        if (!bound) return json({title: "Not found"}, 404);
        if (bound.grants_issued > 0 && !bound.archivable) return problem("download-version-granted", "Grants were issued for this version.");
        if (item.versions.length < 2) return problem("download-last-version", "The last version cannot be removed.");
        data.removed.push(bound.version_id);
        item.versions = item.versions.filter(candidate => candidate !== bound);
        item.version_count = item.versions.length;
        return json(item);
      }
      if (rest === "/grants" && method === "POST") {
        const body = request.postDataJSON();
        data.issued.push(body);
        if (item.account_download_limit && !body.account_id) return json({title: "Invalid", detail: "An account is required."}, 422);
        return json({grant_id: id(950), package_id: item.package_id, version_id: body.version_id, expires_at: new Date(Date.now() + body.ttl_seconds * 1000).toISOString(),
          download_limit: item.download_limit ?? 0, ...(body.account_id ? {account_id: body.account_id} : {}), token: "pp_grant_SECRET-TOKEN-123",
          download_url: "https://public.example/downloads/grant/pp_grant_SECRET-TOKEN-123", terms_url: "https://public.example/downloads/terms/" + id(950)}, 201);
      }
      if (rest === "/grants") {
        const before = url.searchParams.get("before");
        const limit = Number(url.searchParams.get("limit") ?? 20);
        let rows = item.package_id === id(1) ? data.grants : [];
        if (before) rows = rows.slice(rows.findIndex(grant => grant.grant_id === before) + 1);
        return json({items: rows.slice(0, limit), can_issue: data.canIssue, ...(rows.length > limit ? {next: rows[limit - 1].grant_id} : {})});
      }
      if (rest === "/password" && method === "PUT") {
        const body = request.postDataJSON();
        data.passwords.push({tag: request.headers()["if-match"], body});
        if (body.password !== undefined && [...body.password].length < 15) return json({title: "Invalid", detail: "Use a password of at least 15 characters."}, 422);
        if (request.headers()["if-match"] !== `"${item.password_version}"`) {
          return json({package_id: item.package_id, enabled: item.password_protected, version: item.password_version}, 412);
        }
        item.password_version++;
        item.password_protected = body.password !== undefined;
        return json({package_id: item.package_id, enabled: item.password_protected, version: item.password_version});
      }
      if (rest === "/statistics/daily") {
        const from = Date.parse(url.searchParams.get("from"));
        const until = Date.parse(url.searchParams.get("until"));
        const days = [];
        for (let time = from; time < until; time += day) days.push({day: isoDay(time), transfers: time + day === until ? 7 : 2, bytes: 4096});
        return json({package_id: item.package_id, from: url.searchParams.get("from"), until: url.searchParams.get("until"), days});
      }
      // Raw JSON: the byte total is beyond JavaScript's exact integers, and the desk keeps it exact.
      if (rest === "/statistics") return route.fulfill({contentType: "application/json", body: JSON.stringify({package_id: item.package_id,
        from: url.searchParams.get("from"), until: url.searchParams.get("until"), grants_issued: 4, get_requests: 12, head_requests: 2, range_requests: 3,
        full_responses: 8, partial_responses: 2, not_modified: 1, failed_responses: 1, unfinished_requests: 0, bytes_written: 0}).replace('"bytes_written":0', '"bytes_written":9007199254740993')});
      if (rest === "/terms" && method === "GET") return json({version: item.terms_version, text: item.terms_version ? "Keep it to yourself." : "", acceptances: 174});
    }
    const grant = /^\/api\/v1\/downloads\/grants\/([^/]+)\/revoke$/.exec(url.pathname);
    if (grant && method === "POST") {
      data.revokedGrants.push(grant[1]);
      const found = data.grants.find(candidate => candidate.grant_id === grant[1]);
      if (found) found.revoked = true;
      return route.fulfill({status: 204, body: ""});
    }
    if (url.pathname === "/api/v1/media/selections") return json({items: data.library});
    if (/^\/api\/v1\/media\/versions\/[^/]+\/preview$/.test(url.pathname)) return json({title: "Not found"}, 404);
    return json({items: [], layouts: []});
  });
  return {browser, page, requests, errors, data};
}
