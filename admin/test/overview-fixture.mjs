import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// A mocked desk for the overview browser tests: one operator or editor session, two content
// types and every address the overview reads. Tests change `fixture.state` to vary answers and
// read `fixture.requests` to see what the desk asked for.

export const origin = "http://desk.localhost";
export const timezoneId = "America/New_York";
export const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
export const post = {type_id:id(9), key:"post", label:"Post"};
export const page = {type_id:id(10), key:"page", label:"Page", settings:{plural_label:"Pages"}};
/** A type whose settings leave out the editor: its drafts have no body. */
export const notice = {type_id:id(11), key:"notice", label:"Notice", settings:{supports:["title"]}};

const article = (number, title, visibility, draft, published) => ({
  content_id:id(number), type_id:post.type_id, type_key:"post", version:1, draft_revision:draft, published_revision:published,
  title, locale:"en", slug:"item-" + number, visibility, values:[], schema_version:1,
  body:{format:"pressprout.blocks", version:1, blocks:[{id:id(100 + number), type:"core.paragraph", version:1, attrs:{text:"Body."}}]},
});
export const articles = [article(1, "Live with edits", "public", 3, 2), article(2, "Fresh draft", undefined, 1, undefined)];

let bundle;
async function assets() {
  bundle ??= Promise.all([
    build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"})
      .then(result => result.outputFiles[0].text),
    readFile(new URL("../dist/admin.css", import.meta.url), "utf8"),
  ]);
  return bundle;
}

export function defaultState() {
  return {
    operate: true,
    // Whether a reader without the settings capability may open Analytics, and the summary the dashboard box reads.
    editorAnalytics: false,
    analytics: {enabled:true, from:"2026-09-25", to:"2026-10-01", views:120, previous_views:100, listing_views:30, entrances:45,
      days:[["2026-09-25", 10], ["2026-09-26", 12], ["2026-09-27", 8], ["2026-09-28", 25], ["2026-09-29", 30], ["2026-09-30", 20], ["2026-10-01", 15]].map(([date, views]) => ({date, views})),
      top_articles:[{content_id:"00000000-0000-4000-8000-000000000001", locale:"en", title:"Live with edits", path:"/live-with-edits", status:"published", type_label:"Post", views:60}]},
    // Per address: a status to answer with instead of the normal response, such as {"/api/v1/site/health": 500}.
    failures: {},
    failedPublications: [],
    missingTranslations: [{locale:"en", missing:0}, {locale:"uk", missing:2}],
    created: [],
  };
}

export async function openOverview({viewport = {width:1280, height:900}} = {}) {
  const [script, css] = await assets();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const fixture = {browser, state:defaultState(), requests:[], pageErrors:[]};
  const context = await browser.newContext({locale:"en-US", timezoneId, viewport});
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const {pathname:path, searchParams:query} = new URL(request.url());
    const state = fixture.state;
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
      body:'<!doctype html><html lang="en"><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css});
    if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:script});
    fixture.requests.push({method:request.method(), path, query:Object.fromEntries(query), operate:state.operate});
    if (state.failures[path]) return route.fulfill({status:state.failures[path], contentType:"application/problem+json",
      body:JSON.stringify({type:"urn:pressprout:problem:unavailable", status:state.failures[path], title:"Service unavailable for the test."})});
    const operate = state.operate;
    if (path === "/api/v1/session") return route.fulfill({json:{
      username:operate ? "operator" : "editor", role:operate ? "admin" : "editor", site_id:id(6), user_id:id(operate ? 7 : 8),
      public_origin:"https://public.example", locale:state.locale,
      capabilities:["content", ...(operate ? ["publish", "seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : state.editorAnalytics ? ["analytics"] : [])],
    }});
    if (path === "/api/v1/site/reading") return route.fulfill({json:state.reading ?? {default_locale:"en", locales:[{locale:"en"}, {locale:"uk"}]}});
    if (path === "/api/v1/types") return route.fulfill({json:{items:[post, page, notice]}});
    const type = [post, page, notice].find(item => path === `/api/v1/types/${item.type_id}`);
    if (type) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
    if (path === "/api/v1/content" && request.method() === "POST") {
      const body = request.postDataJSON();
      state.created.push(body);
      return route.fulfill({status:201, json:{...article(30, body.title, undefined, 1, undefined), type_id:body.type_id, locale:body.locale}});
    }
    if (path === "/api/v1/content") {
      if (!query.has("page")) return route.fulfill({json:{items:articles}});
      const status = query.get("status");
      const items = status === "published" ? [{...articles[0], published_at:"2026-09-30T14:05:00Z", modified_at:"2026-10-01T10:00:00Z"}] :
        status === "drafts" ? [{...articles[1], modified_at:"2026-09-29T09:00:00Z"}] : [];
      return route.fulfill({json:{items, total:items.length, page:1, per_page:Number(query.get("per_page") ?? 20)}});
    }
    if (path === "/api/v1/content/counts") return route.fulfill({json:{
      types:[{type_id:post.type_id, key:"post", counts:{all:2, mine:1, published:1, drafts:1, scheduled:0, private:0, ...operate ? {trash:1} : {}}}],
      locales:state.contentLocales ?? (operate ? ["en", "uk"] : ["en"]), ...operate ? {missing_translations:state.missingTranslations} : {},
    }});
    if (path === "/api/v1/content/recent-edits") return route.fulfill({json:{items:[
      {...articles[0], modified_at:"2026-10-01T11:30:00Z", editor:"andrii"},
      {...articles[1], modified_at:"2026-09-30T08:00:00Z", editor:"operator"},
    ]}});
    const candidate = articles.find(item => path === `/api/v1/content/${item.content_id}`);
    if (candidate) return route.fulfill({json:candidate});
    if (path.endsWith("/schedule")) return route.fulfill({status:404, json:{title:"No schedule"}});
    if (path === "/api/v1/reviews") return route.fulfill({json:{items:[{id:"r1"}, {id:"r2"}], next:"page 2"}});
    if (path === "/api/v1/editorial-calendar") {
      if (query.get("state") === "failed") return route.fulfill({json:{items:state.failedPublications}});
      return route.fulfill({json:{items:[{
        schedule_id:id(20), content_id:articles[1].content_id, title:"Fresh draft", locale:"en", revision:1,
        due_at:"2026-10-02T13:00:00Z", timezone:timezoneId, state:"pending", visibility:"public", action:"publish",
      }]}});
    }
    if (path === "/api/v1/mail") return route.fulfill({json:{items:[{mail_id:"m1", state:"unknown"}]}});
    if (path === "/api/v1/mail/health") return route.fulfill({json:{checked_at:"2026-10-01T12:00:00Z", since:"2026-09-01T12:00:00Z",
      counts:{queued:0, leased:0, accepted:4, failed:0, unknown:1}, connections:[], test_sender:true,
      workers:[{worker_id:id(40), started_at:"2026-10-01T08:00:00Z", reported_at:"2026-10-01T11:59:00Z", transport:{configuration:"smtp", connections:[], sender_routes:0, recovery_key:false, failure_alerts:false}}]}});
    if (path === "/api/v1/users/counts") return route.fulfill({json:{total:6, roles:[{role:"admin", count:1}, {role:"editor", count:5}]}});
    if (path === "/api/v1/media/files/months") return route.fulfill({json:{items:[{month:"2026-10", files:3}, {month:"2026-09", files:5}]}});
    if (path === "/api/v1/site/health") return route.fulfill({json:{overdue_publication:state.overdue, database:{engine:"postgres", server_version:"17.2"}, schema:{version:229, required:229, dirty:false}}});
    if (path === "/api/v1/backups") return route.fulfill({json:{configured:true, available:true, omitted:0, truncated:false,
      items:[{name:"site.ppbackup", state:"complete", created_at:"2026-09-30T02:00:00Z", modified_at:"2026-09-30T02:05:00Z", this_site:true, modules:0}]}});
    if (path === "/api/v1/themes/selection") return route.fulfill({json:{generation:3, active:{id:"garden", version:"1.4.0", digest:"sha256-x"}, previous:null}});
    if (path === "/api/v1/diagnostics") return route.fulfill({json:{enabled:true, items:[{id:id(50)}, {id:id(51)}]}});
    if (path === "/api/v1/analytics/summary") return route.fulfill({json:state.analytics});
    return route.fulfill({json:{items:[], layouts:[]}});
  });
  const desk = await context.newPage();
  desk.on("pageerror", error => fixture.pageErrors.push(error));
  desk.setDefaultTimeout(5_000);
  await desk.clock.setFixedTime(new Date("2026-10-01T12:00:00Z"));
  fixture.page = desk;
  fixture.nav = desk.getByRole("navigation", {name:"Workspace", exact:true});
  fixture.main = desk.locator("main#main");
  /** The postbox with this title. */
  fixture.box = title => desk.locator("section.rc-postbox", {has:desk.getByRole("heading", {name:title, exact:true, level:2})});
  /** The box titles of each column, top to bottom. */
  fixture.columns = () => desk.locator(".ps-postbox-column").evaluateAll(columns =>
    columns.map(column => [...column.querySelectorAll(".rc-postbox-title")].map(title => title.textContent)));
  fixture.openOverview = async () => {
    await fixture.nav.getByRole("link", {name:"Overview", exact:true}).click();
    await desk.getByRole("heading", {name:"Overview", exact:true, level:1}).waitFor();
  };
  return fixture;
}
