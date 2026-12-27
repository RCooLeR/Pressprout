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
        export {libraryState, hasUnpublishedChanges, publicArticleURL, defaultArticlePath, loadLibraryFilters} from './features/content/library/library-api';
        export {failureReason, conflictMessage, formatStatusOutcome, lastPathTakenMessage, quickEditArticle, setArticleStatus, skippedMessage, retagDrafts, termLimitMessage} from './features/content/library/library-actions';
        export {planTags} from './taxonomy-values';
        export {listPrivateGroups} from './features/types/types-api';
        export {loadAllReleases} from './features/themes/themes-api';
        export {deskHref} from './desk/router';
        export {APIError} from './api';
        export {readSchedule} from './schedule-api';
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

test("numbered pages stop at the last valid start and filter choices continue in scope", async t => {
  const {lastLibraryPage, loadLibraryFilters, emptyLibraryQuery, readLibraryQuery} = await load();
  assert.equal(lastLibraryPage(20, 1_000_000), 50001);
  assert.equal(lastLibraryPage(1, 1_000_000), 1000001);
  assert.equal(lastLibraryPage(20, 39), 2);
  assert.equal(lastLibraryPage(0, 39), 1);
  assert.equal(lastLibraryPage(20, -1), 1);
  assert.equal(lastLibraryPage(20, Infinity), 1);
  assert.equal(lastLibraryPage(1, Number.MAX_SAFE_INTEGER), Number.MAX_SAFE_INTEGER);
  assert.equal(readLibraryQuery(new URLSearchParams("month=0000-01")).month, "");
  const query = {...emptyLibraryQuery, type:"post", lang:"uk"};
  const choices = (start, count, field) => Array.from({length:count}, (_, i) => ({[field]:String(i+start)}));
  const months = Array.from({length:241}, (_, i) => new Date(Date.UTC(2026, 9-i, 1)).toISOString().slice(0, 7));
  t.mock.method(globalThis, "fetch", async path => {
    const params = new URL(path, "https://example.test").searchParams;
    assert.equal(params.get("type_key"), "post");
    assert.equal(params.get("locale"), "uk");
    if (!params.has("after")) return Response.json({authors:choices(1,200,"user_id"), categories:choices(1,500,"term_id"), months:months.slice(0,240), next:"abc+"});
    assert.equal(params.get("after"), "abc+");
    return Response.json({authors:choices(200,2,"user_id"), categories:choices(501,1,"term_id"), months:months.slice(240)});
  });
  const {signal} = new AbortController();
  const first = await loadLibraryFilters(query, signal);
  const all = await loadLibraryFilters(query, signal, first);
  assert.equal(all.next, undefined);
  assert.deepEqual(all.authors, choices(1,201,"user_id"));
  assert.deepEqual(all.categories, choices(1,501,"term_id"));
  assert.deepEqual(all.months, months);
});

test("the combined assignment budget counts unique existing and new tags before writing", async t => {
  const {planTags, retagDrafts, termLimitMessage} = await load();
  const selected = new Set(Array.from({length:49}, (_, i) => String(i)));
  const known = new Map([["assigned", {term_id:"1"}], ["existing", {term_id:"99"}]]);
  assert.equal(planTags("Assigned, New, new", selected, known).count, 50);
  assert.equal(planTags("New name, Another new name", selected, known).count, 51);
  assert.equal(planTags("Existing, New", selected, known).count, 51);
  selected.add("99");
  assert.equal(planTags("Existing, Assigned", selected, known).count, 50);
  const item = {content_id:id, version:3};
  const methods = [];
  t.mock.method(globalThis, "fetch", async (path, {method}) => {
    methods.push(method);
    return Response.json({...item, term_ids:[...selected]});
  });
  assert.deepEqual((await retagDrafts([item], "new", true, 50)).failed, [{item, reason:termLimitMessage}]);
  assert.deepEqual((await retagDrafts([item], "99", true, 50)).done, [item]);
  assert.deepEqual(methods, ["GET", "GET"]);
});

test("group and installed theme catalogs consume the final page and reject cursor cycles", async t => {
  const {listPrivateGroups, loadAllReleases} = await load();
  let repeat = false;
  t.mock.method(globalThis, "fetch", async path => {
    const {pathname, searchParams} = new URL(path, "https://example.test");
    assert.equal(searchParams.get("limit"), "100");
    const start = Number(searchParams.get("after"));
    const total = pathname.endsWith("/themes/releases") ? 5001 : 1001;
    const items = Array.from({length:Math.min(100, total - start)}, (_, i) => ({key:String(start+i+1)}));
    return Response.json({items, next:repeat ? "100" : start + 100 < total ? String(start+100) : undefined});
  });
  const {signal} = new AbortController();
  const groups = await listPrivateGroups(signal);
  assert.equal(groups.length, 4004);
  assert.deepEqual(groups.filter(group => group.key === "1001").map(group => group.location), ["options", "category", "tag", "users"]);
  assert.equal((await loadAllReleases(signal)).at(-1).key, "5001");
  repeat = true;
  await assert.rejects(loadAllReleases(signal), /cursor/i);
});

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
  assert.equal(libraryRequest(query, 25, id), `page=2&per_page=25&status=scheduled&type_id=${id}&locale=en&author=${id}&q=tomato`);
  assert.equal(filtersRequest(query), "type_key=post&locale=en");
  assert.equal(filtersRequest(query, id), `type_id=${id}&locale=en`);
  assert.equal(readLibraryQuery(new URLSearchParams(`type=${"a".repeat(64)}/${"b".repeat(64)}`)).type, `${"a".repeat(64)}/${"b".repeat(64)}`);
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
  assert.equal(publicArticleURL({...live, path:"/", public_url:"https://public.example/patents/"}, "https://public.example"), "https://public.example/patents/");
  assert.equal(publicArticleURL({...live, path:"/winners", public_url:"https://public.example/patents/awards/winners"}, "https://public.example"), "https://public.example/patents/awards/winners");
  assert.equal(publicArticleURL({...live, public_url:"javascript:alert(1)"}, "https://public.example"), "https://public.example/uk/%D0%BD%D0%B0%D1%81%D1%96%D0%BD%D0%BD%D1%8F");
  assert.equal(publicArticleURL({...live, visibility:"private", public_url:"https://public.example/patents/secret/"}, "https://public.example"), undefined);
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
  assert.equal(defaultArticlePath({type_id:"post", locale:"en", slug:"x", last_path:"/blog/previous", content_id:id}, paths), "/blog/previous");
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
    if (path.endsWith("/schedule?optional=true")) return Response.json(schedule);
    return Response.json(method === "GET" ? item : {...item, version:4, draft_revision:3});
  });
  assert.equal(await quickEditArticle({...item, scheduled_at:schedule.due_at}, changes, {}), undefined);
  assert.deepEqual(requests, [`GET /api/v1/content/${id}`, `PUT /api/v1/content/${id}`]);
  assert.deepEqual(await quickEditArticle(item, {...changes, status:"published"}, {}), {revision:3, reason:"Publish refused"});
});

test("an optional schedule distinguishes an empty response from a missing article", async t => {
  const {readSchedule, APIError} = await load();
  const replies = [new Response(null, {status:204}), Response.json({generation:3}), Response.json({}, {status:404})];
  t.mock.method(globalThis, "fetch", async (path, {method}) => {
    assert.equal(method, "GET");
    assert.equal(path, `/api/v1/content/${id}/schedule?optional=true`);
    return replies.shift();
  });
  assert.equal(await readSchedule(id), null);
  assert.deepEqual(await readSchedule(id), {generation:3});
  await assert.rejects(readSchedule(id), error => error instanceof APIError && error.status === 404);
});

test("bulk Private skips listed and newly scheduled rows through publication time", async t => {
  const {setArticleStatus, skippedMessage} = await load();
  const rows = ["listed", "stale", "clear"].map(content_id => ({content_id, version:1, draft_revision:1, path:"/" + content_id}));
  rows[0].scheduled_at = "2030-04-01T12:00:00Z";
  const queued = new Set(["listed", "stale"]);
  const live = new Map();
  t.mock.method(globalThis, "fetch", async (path, {body}) => {
    const [key, action] = path.split("/").slice(-2);
    if (action === "schedule?optional=true") return queued.has(key) ? Response.json({state:"pending"}) : new Response(null, {status:204});
    live.set(key, JSON.parse(body).visibility);
    return Response.json({version:2});
  });
  const result = await setArticleStatus(rows, "private", {});
  assert.deepEqual(result.failed, rows.slice(0, 2).map(item => ({item, reason:skippedMessage})));
  assert.deepEqual([...live], [["clear", "private"]]);
  for (const key of queued) live.set(key, "public");
  assert.deepEqual(result.done.map(item => [item.content_id, live.get(item.content_id)]), [["clear", "private"]]);
});

test("bulk status separates changed, unchanged and failed articles and optionally publishes unpublished changes", async t => {
  const {setArticleStatus, formatStatusOutcome, libraryMessages, translateMessage} = await load();
  const translate = (key, values) => translateMessage("en", libraryMessages, key, values);
  const notLive = {content_id:"draft-1", title:"Fresh draft", locale:"en", slug:"fresh", version:1, draft_revision:1};
  const liveClean = {content_id:"live-1", title:"Clean live", locale:"en", slug:"clean", version:2, draft_revision:1, published_revision:1, visibility:"public", path:"/clean"};
  const liveAhead = {content_id:"live-2", title:"Ahead live", locale:"en", slug:"ahead", version:3, draft_revision:2, published_revision:1, visibility:"public", path:"/ahead"};
  const refused = {content_id:"refused-1", title:"Refused", locale:"en", slug:"refused", version:1, draft_revision:1};
  const posts = [];
  t.mock.method(globalThis, "fetch", async (path, {body}) => {
    const parsed = JSON.parse(body);
    posts.push({path, revision:parsed.revision, visibility:parsed.visibility});
    if (path.includes("/refused-1/")) return Response.json({title:"Publish refused"}, {status:403});
    return Response.json({version:9});
  });

  // Safe default: only the unpublished draft is sent; live articles stay untouched and are reported accurately.
  const safe = await setArticleStatus([notLive, liveClean, liveAhead, refused], "published", {types:[]});
  assert.deepEqual(safe.done.map(item => item.content_id), ["draft-1"]);
  assert.deepEqual(safe.unchanged.map(item => item.content_id), ["live-1", "live-2"]);
  assert.deepEqual(safe.failed.map(entry => [entry.item.content_id, entry.reason]), [["refused-1", "Publish refused"]]);
  assert.deepEqual(posts, [{path:"/api/v1/content/draft-1/publication", revision:1, visibility:"public"},
    {path:"/api/v1/content/refused-1/publication", revision:1, visibility:"public"}]);
  assert.equal(formatStatusOutcome(safe, translate),
    "“Fresh draft” updated. 2 articles were already live (1 with unpublished changes still waiting).");

  // Only already-live articles with waiting drafts: zero requests, accurate message.
  posts.length = 0;
  const onlyWaiting = await setArticleStatus([liveAhead, {...liveAhead, content_id:"live-3"}], "published", {types:[]});
  assert.equal(posts.length, 0);
  assert.equal(onlyWaiting.done.length, 0);
  assert.equal(formatStatusOutcome(onlyWaiting, translate),
    "2 articles were already live; their unpublished changes are still waiting.");

  // Explicit opt-in: publishes the latest draft of live articles with unpublished changes, still leaves clean live untouched.
  const optedIn = await setArticleStatus([notLive, liveClean, liveAhead, refused], "published", {types:[]}, {publishUnpublished:true});
  assert.deepEqual(optedIn.done.map(item => item.content_id), ["draft-1", "live-2"]);
  assert.deepEqual(optedIn.unchanged.map(item => item.content_id), ["live-1"]);
  assert.deepEqual(posts, [
    {path:"/api/v1/content/draft-1/publication", revision:1, visibility:"public"},
    {path:"/api/v1/content/live-2/publication", revision:2, visibility:"public"},
    {path:"/api/v1/content/refused-1/publication", revision:1, visibility:"public"},
  ]);
  assert.equal(formatStatusOutcome(optedIn, translate), "2 articles updated. 1 article was already live.");
});

test("republishing an offline article with a taken previous path refuses before posting", async t => {
  const {setArticleStatus, quickEditArticle, lastPathTakenMessage} = await load();
  const offlineFree = {content_id:"free-1", title:"Free", locale:"en", slug:"x", version:2, draft_revision:1, last_path:"/blog/x"};
  const offlineTaken = {content_id:"taken-1", title:"Taken", locale:"en", slug:"y", version:2, draft_revision:1, last_path:"/blog/y", last_path_taken:true};
  const posted = [];
  t.mock.method(globalThis, "fetch", async (path, {body}) => {
    posted.push({path, body: JSON.parse(body)});
    return Response.json({version:3});
  });
  const result = await setArticleStatus([offlineFree, offlineTaken], "published", {types:[]});
  assert.deepEqual(result.done.map(item => item.content_id), ["free-1"]);
  assert.deepEqual(result.failed.map(entry => [entry.item.content_id, entry.reason]), [["taken-1", lastPathTakenMessage]]);
  assert.deepEqual(posted, [{path:"/api/v1/content/free-1/publication", body:{revision:1, path:"/blog/x", visibility:"public"}}]);
  await assert.rejects(
    quickEditArticle(offlineTaken, {title:"Taken", slug:"y", status:"published", timezone:"UTC", publishDraft:false}, {types:[]}),
    error => error instanceof Error && error.message === lastPathTakenMessage,
  );
});
