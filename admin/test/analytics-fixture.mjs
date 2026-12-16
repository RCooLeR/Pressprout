import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";

// A mocked desk for the Analytics browser suite: the real bundle and stylesheet, a signed-in
// reader and an in-memory model of the statistics endpoints that records every API request.

export const origin = "http://desk.localhost";
export const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const dayMs = 86_400_000;
export const isoDay = time => new Date(time).toISOString().slice(0, 10);
const todayStart = () => Math.floor(Date.now() / dayMs) * dayMs;

let bundle;
async function deskBundle() {
  bundle ??= Promise.all([
    build({entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic"}),
    build({absWorkingDir: fileURLToPath(new URL("../", import.meta.url)), entryPoints: ["styles/desk.scss"], plugins: [deskSassPlugin()],
      bundle: true, write: false, external: ["/admin/*"]}),
  ]).then(([script, styles]) => ({script: script.outputFiles[0].text, styles: styles.outputFiles[0].text}));
  return bundle;
}

const zero = {views: 0, listing_views: 0, search_views: 0, social_views: 0, referred_views: 0, direct_views: 0, internal_views: 0, other_referrer_views: 0, searches: 0, empty_searches: 0, other_searches: 0, bot_requests: 0};

export const operatorSession = {username: "operator", role: "admin", site_id: id(98), user_id: id(99), public_origin: "https://public.example",
  capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]};
export const editorSession = {...operatorSession, username: "editor", role: "editor", capabilities: ["content"]};

export function model() {
  const articles = [
    {content_id: id(1), locale: "en", title: "Planting a shade bed", path: "/en/shade-bed", status: "published", type_label: "Posts", views: 1904},
    {content_id: id(2), locale: "uk", title: "Компост за шість тижнів", path: "/uk/kompost", status: "published", type_label: "Posts", views: 1377},
    {content_id: id(3), locale: "en", title: "Seed swap draft", status: "unpublished", type_label: "Pages", views: 12},
    {content_id: id(4), locale: "en", title: "", status: "deleted", views: 3},
  ];
  const listings = [
    {kind: "home", ref: "", locale: "en", views: 640},
    {kind: "archive", ref: "", locale: "en", views: 410},
    {kind: "posts", ref: id(30), locale: "en", views: 120, title: "Journal"},
    {kind: "posts", ref: id(31), locale: "uk", views: 90},
    {kind: "type", ref: "content/recipe", locale: "en", views: 75, title: "Recipes"},
    {kind: "type", ref: "content/gone", locale: "en", views: 4},
    {kind: "term", ref: id(40), locale: "en", views: 60, title: "Composting", group: "category"},
    {kind: "term", ref: id(41), locale: "en", views: 33, title: "Shade", group: "tag"},
    {kind: "term", ref: id(42), locale: "uk", views: 2},
  ];
  return {articles, listings, setting: {not_found_monitor: true, version: 0}, saved: []};
}

function days(from, to, make) {
  const list = [];
  for (let time = Date.parse(from + "T00:00:00Z"), index = 0; time <= Date.parse(to + "T00:00:00Z"); time += dayMs, index++) list.push(make(isoDay(time), index));
  return list;
}

function range(url) {
  const to = url.searchParams.get("to") ?? isoDay(todayStart());
  const from = url.searchParams.get("from") ?? isoDay(Date.parse(to + "T00:00:00Z") - 29 * dayMs);
  return {from, to};
}

/** Opens a browser page on the mocked desk. */
export async function openDesk({data = model(), session = operatorSession, viewport, colorScheme} = {}) {
  const {script, styles} = await deskBundle();
  const requests = [];
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const page = await browser.newPage({locale: "en-US", viewport, colorScheme});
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
    if (url.pathname === "/api/v1/session") return json(session);
    if (url.pathname.startsWith("/api/v1/analytics/") && !session.capabilities?.includes("analytics")) {
      return json({title: "Site statistics require a site-wide operator, editor or publisher grant."}, 403);
    }
    const {from, to} = range(url);
    if (url.pathname === "/api/v1/analytics/overview") {
      const daily = days(from, to, (date, index) => ({...zero, date, views: 40 + (index * 7) % 30, referred_views: 12, direct_views: 20, internal_views: 8 + (index * 7) % 30,
        listing_views: 15 + index % 5, search_views: 7, social_views: 2, entrances: 32, searches: 4, empty_searches: 1, not_found: 3}));
      const sum = key => daily.reduce((total, day) => total + day[key], 0);
      const totals = {...zero, views: sum("views"), listing_views: sum("listing_views"), search_views: sum("search_views"), social_views: sum("social_views"),
        entrances: sum("entrances"), referred_views: sum("referred_views"), direct_views: sum("direct_views"), internal_views: sum("internal_views"),
        searches: sum("searches"), empty_searches: sum("empty_searches"), bot_requests: 77, not_found: sum("not_found")};
      return json({not_found_monitor: data.setting.not_found_monitor, from, to, comparison_available: daily.length <= 365, previous_from: isoDay(Date.parse(from + "T00:00:00Z") - daily.length * dayMs),
        previous_to: isoDay(Date.parse(from + "T00:00:00Z") - dayMs), totals, previous: {...totals, views: Math.round(totals.views / 2)}, days: daily,
        top_articles: data.articles.slice(0, 3), top_listings: data.listings.slice(0, 5),
        top_referrers: [{host: "google.com", views: 220, category: "search"}, {host: "news.example.org", views: 48, category: "other"}],
        top_searches: [{locale: "en", term: "tomatoes", searches: 58, empty: 0}, {locale: "en", term: "greywater", searches: 17, empty: 17}],
        hidden_terms: 160, hidden_searches: 214, retention: {days: 730, search_days: 90, not_found_days: 30, term_threshold: 3}});
    }
    if (url.pathname === "/api/v1/analytics/articles") {
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      // Forty-three items: the first four from the model, then filler rows.
      const rows = [...data.articles, ...Array.from({length: 39}, (_, index) => ({content_id: id(100 + index), locale: "en", title: `Note ${index + 1}`,
        path: `/en/note-${index + 1}`, status: "published", type_label: "Posts", views: 2 - index % 2}))];
      return json({from, to, page, per_page: perPage, total: rows.length, items: rows.slice((page - 1) * perPage, page * perPage)});
    }
    const one = /^\/api\/v1\/analytics\/articles\/([^/]+)$/.exec(url.pathname);
    if (one) {
      if (one[1] === id(404)) return json({title: "The resource was not found."}, 404);
      const items = [{...data.articles[0], views: 0}, {content_id: id(11), locale: "uk", title: "Тінистий квітник", path: "/uk/tinova-klumba", status: "published", type_label: "Posts", views: 0}];
      const daily = days(from, to, (date, index) => ({date, by_item: [10 + index % 5, 4 + index % 3]})).map(day => ({...day, views: day.by_item[0] + day.by_item[1]}));
      for (const day of daily) day.by_item.forEach((value, index) => { items[index].views += value; });
      return json({content_id: one[1], from, to, items, days: daily, comparison_available: daily.length <= 365, previous_views: 120});
    }
    if (url.pathname === "/api/v1/analytics/listings") {
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json({from, to, page, per_page: perPage, total: data.listings.length, listing_views: data.listings.reduce((sum, item) => sum + item.views, 0),
        items: data.listings.slice((page - 1) * perPage, page * perPage)});
    }
    if (url.pathname === "/api/v1/analytics/referrers") {
      return json({from, to, page: 1, per_page: 50, total: 2,
        items: [{host: "google.com", views: 220, category: "search"}, {host: "news.example.org", views: 48, category: "other"}],
        totals: {...zero, views: 1000, referred_views: 280, direct_views: 520, internal_views: 200, other_referrer_views: 12},
        categories: {search: 220, social: 30, direct: 520, other: 30}, entrances: 800});
    }
    if (url.pathname === "/api/v1/analytics/searches") {
      if (data.expired) return json({from, to, search_from: "2099-01-01", page: 1, per_page: 50, total: 0, items: [], hidden_terms: 0, hidden_searches: 0, searches: 10, empty_searches: 10, other_searches: 0, threshold: 3, search_days: 90});
      const emptyFirst = url.searchParams.get("sort") === "empty";
      const items = [{locale: "en", term: "tomatoes", searches: 58, empty: 0}, {locale: "en", term: "greywater", searches: 17, empty: 17}];
      return json({from, to, page: 1, per_page: 50, total: 2, items: emptyFirst ? items.reverse() : items, hidden_terms: 160, hidden_searches: 214,
        searches: 289, empty_searches: 31, other_searches: 4, threshold: 3, search_days: 90});
    }
    if (url.pathname === "/api/v1/analytics/not-found") {
      const end = isoDay(todayStart());
      const start = isoDay(todayStart() - 29 * dayMs);
      return json({enabled: data.setting.not_found_monitor, from: start, to: end, total: 90, days: days(start, end, date => ({date, hits: 3})),
        items: data.probes ? Array.from({length:100}, (_, i) => ({path:`/probe/${i}.php`, hits:9, last_seen:new Date().toISOString()})) : [{path: "/wp-login.php", hits: 60, last_seen: new Date().toISOString()}, {path: "/old/guide", hits: 30, last_seen: new Date().toISOString()}],
        can_redirect: !!session.capabilities?.includes("seo")});
    }
    if (url.pathname === "/api/v1/analytics/settings") {
      if (!session.capabilities?.includes("analytics")) return json({title: "Statistics settings require the analytics capability."}, 403);
      if (method === "PUT") {
        data.saved.push({tag: request.headers()["if-match"], body: request.postDataJSON()});
        data.setting = {not_found_monitor: request.postDataJSON().not_found_monitor, version: data.setting.version + 1};
      }
      return route.fulfill({json: data.setting, headers: {ETag: `"${data.setting.version}"`}});
    }
    return json({items: [], layouts: []});
  });
  return {browser, page, requests, errors, data};
}
