import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The article list's address, its API requests, and the row helpers, without a browser.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
    define:{"process.env.NODE_ENV":'"production"'}, stdin:{
      contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/content/library/library-query';
        export {libraryState, hasUnpublishedChanges, publicArticleURL, defaultArticlePath} from './features/content/library/library-api';
        export {failureReason, conflictMessage, quickEditArticle, setArticleStatus, skippedMessage} from './features/content/library/library-actions';
        export {deskHref} from './desk/router';
        export {APIError} from './api';
        export {libraryMessages, libraryViewMessages} from './features/content/library/library-messages';
        export {translateMessage} from './desk-language';
        export {catalogTranslation} from './desk-language-packs';`,
      resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts",
    }});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

const id = "0193a5f0-0000-7000-8000-00000000000a";

test("list addresses keep every filter, drop defaults and ignore values the server would refuse", async () => {
  const {readLibraryQuery, libraryHref, changeLibraryQuery, deskHref, emptyLibraryQuery} = await load();
  const query = readLibraryQuery(new URLSearchParams(`status=drafts&type=post&lang=uk&category=${id.toUpperCase()}&author=${id}` +
    "&month=2026-11&s=%20seed%20&orderby=title&order=asc&paged=3"));
  assert.deepEqual(query, {status:"drafts", type:"post", lang:"uk", category:id, author:id, month:"2026-11", s:"seed",
    orderby:"title", order:"asc", paged:3});
  assert.equal(libraryHref(query, deskHref),
    `/admin/articles?status=drafts&type=post&lang=uk&category=${id}&author=${id}&month=2026-11&s=seed&orderby=title&order=asc&paged=3`);
  assert.deepEqual(readLibraryQuery(new URLSearchParams("status=future&category=1&author=x&month=2026-13&orderby=views&order=up&paged=-2")),
    emptyLibraryQuery);
  assert.equal(libraryHref(emptyLibraryQuery, deskHref), "/admin/articles");
  // Any change but the page starts again at page one.
  assert.equal(changeLibraryQuery(query, {type:"page"}).paged, 1);
  assert.equal(changeLibraryQuery(query, {paged:4}).paged, 4);
  assert.equal(changeLibraryQuery(query, {orderby:"date", order:"desc"}).paged, 1);
});

test("Trash keeps its own address and never searches", async () => {
  const {readLibraryQuery, libraryHref, deskHref} = await load();
  const trash = readLibraryQuery(new URLSearchParams("status=published&s=notice&type=post&paged=2"), true);
  assert.equal(trash.status, "trash");
  assert.equal(trash.s, "");
  assert.equal(libraryHref(trash, deskHref), "/admin/trash?type=post&paged=2");
  assert.equal(libraryHref({...trash, status:"", paged:1}, deskHref), "/admin/articles?type=post");
});

test("API requests carry the numbered page and only the filters in use", async () => {
  const {readLibraryQuery, libraryRequest, filtersRequest, librarySort} = await load();
  const query = readLibraryQuery(new URLSearchParams(`status=scheduled&type=post&lang=en&author=${id}&s=tomato&paged=2`));
  assert.equal(libraryRequest(query, 25), `page=2&per_page=25&status=scheduled&type_key=post&locale=en&author=${id}&q=tomato`);
  assert.equal(filtersRequest(query), "type_key=post&locale=en");
  assert.equal(libraryRequest(readLibraryQuery(new URLSearchParams()), 20), "page=1&per_page=20");
  assert.deepEqual(librarySort(readLibraryQuery(new URLSearchParams())), {key:"date", direction:"desc"});
  assert.deepEqual(librarySort(readLibraryQuery(new URLSearchParams("orderby=title"))), {key:"title", direction:"asc"});
  assert.deepEqual(librarySort(readLibraryQuery(new URLSearchParams("orderby=author&order=desc"))), {key:"author", direction:"desc"});
});

test("row states, live links and first publication paths follow the server's fields", async () => {
  const {libraryState, hasUnpublishedChanges, publicArticleURL, defaultArticlePath} = await load();
  assert.equal(libraryState({published_revision:2, visibility:"public"}), "published");
  assert.equal(libraryState({published_revision:2, visibility:"private"}), "private");
  assert.equal(libraryState({scheduled_at:"2026-12-02T08:00:00Z"}), "scheduled");
  assert.equal(libraryState({published_revision:0}), "draft");
  assert.equal(hasUnpublishedChanges({published_revision:2, draft_revision:3}), true);
  assert.equal(hasUnpublishedChanges({draft_revision:3}), false);
  const live = {published_revision:1, visibility:"public", path:"/uk/насіння"};
  assert.equal(publicArticleURL(live, "https://public.example"), "https://public.example/uk/%D0%BD%D0%B0%D1%81%D1%96%D0%BD%D0%BD%D1%8F");
  assert.equal(publicArticleURL({...live, path:"//outside.example/x"}, "https://public.example"), undefined);
  assert.equal(publicArticleURL({...live, visibility:"private"}, "https://public.example"), undefined);
  assert.equal(publicArticleURL(live, "javascript:alert(1)"), undefined);
  const paths = {defaultLocale:"uk", types:[{type_id:"post", key:"post", label:"Post", settings:{path_template:"/{locale}/blog/{slug}"}},
    {type_id:"page", key:"page", label:"Page"}]};
  // The address the Publish box suggests, without a prefix in the default language.
  assert.equal(defaultArticlePath({type_id:"post", locale:"uk", slug:"nasinnia", content_id:id}, paths), "/blog/nasinnia");
  assert.equal(defaultArticlePath({type_id:"post", locale:"en", slug:"seed-packets", content_id:id}, paths), "/en/blog/seed-packets");
  assert.equal(defaultArticlePath({type_id:"page", locale:"en", slug:"seed-packets", content_id:id}, paths), "/en/seed-packets");
  assert.equal(defaultArticlePath({type_id:"gone", locale:"en", slug:" ", content_id:id}, paths), `/en/${id}`);
  assert.equal(defaultArticlePath({type_id:"post", locale:"en", slug:"x", path:"/en/kept", content_id:id}, paths), "/en/kept");
});

test("conflicts read as one message; other failures keep the server's words", async () => {
  const {failureReason, conflictMessage, APIError} = await load();
  for (const status of [404, 409, 412]) assert.equal(failureReason(new APIError(status, "stale")), conflictMessage);
  assert.equal(failureReason(new APIError(422, "This revision needs an approved editorial review before publication.")),
    "This revision needs an approved editorial review before publication.");
});

test("the list's catalogs translate every key to Ukrainian and Polish", async () => {
  const {libraryMessages, libraryViewMessages, translateMessage, catalogTranslation, conflictMessage} = await load();
  for (const catalog of [libraryMessages, libraryViewMessages]) {
    for (const key of Object.keys(catalog)) {
      assert.ok(catalogTranslation("pl", catalog, key), `missing Polish: ${key}`);
      assert.ok(catalog[key], `missing Ukrainian: ${key}`);
    }
  }
  assert.ok(conflictMessage in libraryMessages);
  assert.equal(translateMessage("uk", libraryViewMessages, "Drafts"), "Чернетки");
  assert.equal(translateMessage("uk", libraryMessages, "Draft"), "Чернетка");
  assert.equal(translateMessage("pl", libraryMessages, "{count} articles moved to Trash.", {count:3}), "Przeniesiono do kosza: 3.");
});

test("quick edits leave pending schedules alone and report partial saves", async t => {
  const {quickEditArticle} = await load();
  const item = {content_id:id, title:"Old", version:3, draft_revision:2, path:"/live"};
  const changes = {title:"New", slug:"", status:"unchanged"};
  const schedule = {generation:5, revision:1, visibility:"private", path:"/custom",
    due_at:"2030-04-01T12:00:00Z", end_at:"2030-05-01T12:00:00Z"};
  const requests = [];
  t.mock.method(globalThis, "fetch", async (path, {method}) => {
    requests.push(method + " " + path);
    if (path.endsWith("/publication")) return Response.json({title:"Publish refused"}, {status:403});
    if (path.endsWith("/schedule")) return Response.json(schedule);
    return Response.json(method === "GET" ? item : {...item, version:4, draft_revision:3});
  });
  assert.equal(await quickEditArticle({...item, scheduled_at:schedule.due_at}, changes, {}), undefined);
  assert.deepEqual(requests, [`GET /api/v1/content/${id}`, `PUT /api/v1/content/${id}`]);
  assert.deepEqual(await quickEditArticle(item, {...changes, status:"published"}, {}), {revision:3, reason:"Publish refused"});
});

test("bulk Private skips listed and newly scheduled rows through publication time", async t => {
  const {setArticleStatus, skippedMessage} = await load();
  const rows = ["listed", "stale", "clear"].map(content_id => ({content_id, version:1, draft_revision:1, path:"/" + content_id}));
  rows[0].scheduled_at = "2030-04-01T12:00:00Z";
  const queued = new Set(["listed", "stale"]);
  const live = new Map();
  t.mock.method(globalThis, "fetch", async (path, {body}) => {
    const [key, action] = path.split("/").slice(-2);
    if (action === "schedule") return queued.has(key) ? Response.json({state:"pending"}) : Response.json({}, {status:404});
    live.set(key, JSON.parse(body).visibility);
    return Response.json({version:2});
  });
  const result = await setArticleStatus(rows, "private", {});
  assert.deepEqual(result.failed, rows.slice(0, 2).map(item => ({item, reason:skippedMessage})));
  assert.deepEqual([...live], [["clear", "private"]]);
  for (const key of queued) live.set(key, "public");
  assert.deepEqual(result.done.map(item => [item.content_id, live.get(item.content_id)]), [["clear", "private"]]);
});
