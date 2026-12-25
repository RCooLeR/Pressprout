import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";

// A small in-memory server for the article list's browser tests: the numbered list with its
// filters and sorting, the filters endpoint, and the article, Trash, publication and schedule
// writes the list's actions use, and permanent deletion from Trash. It checks If-Match like the
// real API.

export async function buildDesk() {
  const root = fileURLToPath(new URL("../", import.meta.url));
  const [script, styles] = await Promise.all([
    build({absWorkingDir:root, entryPoints:["src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"}),
    build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]}),
  ]);
  return {script:script.outputFiles[0].text, styles:styles.outputFiles[0].text};
}

export const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
export const types = [{type_id:id(1), key:"post", label:"Post"}, {type_id:id(2), key:"page", label:"Page",
  settings:{path_template:"/{locale}/about/{slug}"}}];
export const marta = id(91), andrii = id(92);
export const growing = id(81), soil = id(82);

/** A library row with everything the list shows; `state` is published, private, scheduled or draft. */
export function article(number, title, {type = 0, locale = "en", state = "draft", owner = marta, day = number, group = number,
  categories = [], path} = {}) {
  const at = `2026-11-${String(day).padStart(2, "0")}T09:30:00Z`;
  const live = state === "published" || state === "private";
  return {
    content_id:id(number), type_id:types[type].type_id, type_key:types[type].key, locale, title, slug:`entry-${number}`,
    version:1, draft_revision:1, trashed:false, owner_id:owner, author:owner === marta ? "marta" : "andrii", modified_at:at,
    ...(live ? {published_revision:1, visibility:state === "published" ? "public" : "private", path:path ?? `/${locale}/entry-${number}`,
      published_at:at, generation:1} : {}),
    ...(state === "scheduled" ? {scheduled_at:`2026-12-${String(day).padStart(2, "0")}T08:00:00Z`, schedule_action:"publish", schedule_generation:3} : {}),
    categories:categories.map(term => ({term_id:term, label:term === growing ? (locale === "uk" ? "Вирощування" : "Growing") : "Soil"})),
    group, schema_version:1, body:{format:"pressprout.blocks", version:1, blocks:[]}, values:[], term_ids:categories,
  };
}

const stateOf = item => item.published_revision && item.visibility === "public" ? "published" :
  item.published_revision ? "private" : item.scheduled_at ? "scheduled" : "draft";
const dateOf = item => item.published_revision ? item.published_at : item.scheduled_at ?? item.modified_at;

export function librarySession(overrides = {}) {
  return {username:"marta", role:"admin", user_id:marta, capabilities:["content", "publish"],
    public_origin:"https://public.example", ...overrides};
}

/**
 * Routes the desk page, its assets and the API. `state.articles` is the data; `state.requests`
 * records each API call as "METHOD path?query"; set `state.failNext` to make the next list read fail.
 */
export function libraryRoutes(desk, state) {
  const visible = item => {
    const scope = state.session;
    return (!scope.locale || item.locale === scope.locale) && (!scope.content_id || item.content_id === scope.content_id);
  };
  const withTaken = item => {
    if (item.published_revision || !item.last_path) return item;
    const taken = state.articles.some(other => other !== item && !!other.published_revision && other.path === item.last_path);
    return {...item, last_path_taken: taken || undefined};
  };
  const row = item => {
    const {group, body, values, term_ids, schema_version, ...summary} = withTaken(item);
    return {...summary, translations:state.articles.filter(other => other.group === group && other !== item && !other.trashed && visible(other))
      .map(other => ({content_id:other.content_id, locale:other.locale, title:other.title, state:stateOf(other)}))};
  };
  return async route => {
    const activeTypes = state.types ?? types;
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
    const reply = (json, status = 200) => route.fulfill({status, json});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/style.css"></head><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:desk.script});
    if (path === "/style.css") return route.fulfill({contentType:"text/css", body:desk.styles});
    state.requests.push(`${method} ${path}${url.search}`);
    const query = Object.fromEntries(url.searchParams);
    if (path === "/api/v1/session") return reply(state.session);
    if (path === "/api/v1/types") return reply({items:activeTypes});
    if (path.startsWith("/api/v1/types/")) return reply({version:1, definition:{...activeTypes.find(type => path.endsWith(type.type_id)), fields:[]}});
    if (path === "/api/v1/content" && method === "POST") {
      const body = request.postDataJSON();
      const createdType = activeTypes.find(type => type.type_id === body.type_id);
      const created = {content_id:id(500 + (state.created?.length ?? 0)), type_id:body.type_id, type_key:createdType?.key ?? "", locale:body.locale,
        title:body.title, slug:body.slug, body:body.body, values:body.values ?? [], version:1, draft_revision:1, schema_version:1};
      (state.created ??= []).push(body);
      state.articles.push({...created, trashed:false, owner_id:state.session.user_id, author:state.session.username, modified_at:"2026-11-29T09:00:00Z", categories:[], term_ids:[], group:500});
      return reply(created, 201);
    }
    if (path === "/api/v1/content/filters") {
      const active = state.articles.filter(item => !item.trashed && visible(item) &&
        (!query.type_id || item.type_id === query.type_id) && (!query.type_key || item.type_key === query.type_key) &&
        (!query.locale || item.locale === query.locale));
      const count = test => active.filter(test).length;
      return reply({
        counts:{all:active.length, mine:count(item => item.owner_id === state.session.user_id), published:count(item => stateOf(item) === "published"),
          drafts:count(item => stateOf(item) === "draft"), scheduled:count(item => stateOf(item) === "scheduled"),
          private:count(item => stateOf(item) === "private"),
          ...(state.session.capabilities?.includes("publish") ? {trash:state.articles.filter(item => item.trashed && visible(item) &&
            (!query.type_id || item.type_id === query.type_id) && (!query.type_key || item.type_key === query.type_key)).length} : {})},
        authors:[...new Map(active.map(item => [item.owner_id, {user_id:item.owner_id, username:item.author}])).values()]
          .sort((a, b) => a.username.localeCompare(b.username)),
        months:[...new Set(active.map(item => dateOf(item).slice(0, 7)))].sort().reverse(),
        locales:[...new Set(active.map(item => item.locale))].sort(),
        categories:[...new Set(active.flatMap(item => item.term_ids))].map(term => ({term_id:term,
          labels:term === growing ? {en:"Growing", uk:"Вирощування"} : {en:"Soil"}})),
      });
    }
    if (path === "/api/v1/content" && method === "GET") {
      assert.ok(query.page, "the list reads numbered pages");
      if (state.failNext) { state.failNext = false; return reply({title:"Temporarily unavailable."}, 503); }
      const trash = query.status === "trash";
      let rows = state.articles.filter(item => item.trashed === trash && visible(item) &&
        (!query.type_id || item.type_id === query.type_id) && (!query.type_key || item.type_key === query.type_key) &&
        (!query.locale || item.locale === query.locale) &&
        (!query.author || item.owner_id === query.author) && (!query.category || item.term_ids.includes(query.category)) &&
        (!query.month || dateOf(item).startsWith(query.month)) && (!query.q || item.title.toLowerCase().includes(query.q.toLowerCase())) &&
        (trash || !query.status || (query.status === "mine" ? item.owner_id === state.session.user_id : query.status === "drafts" ?
          stateOf(item) === "draft" : stateOf(item) === query.status)));
      const orderby = query.orderby || "date";
      const descending = query.order ? query.order === "desc" : orderby === "date";
      const key = item => orderby === "title" ? item.title.toLowerCase() : orderby === "author" ? item.author : dateOf(item);
      rows = rows.sort((a, b) => key(a) < key(b) ? -1 : key(a) > key(b) ? 1 : 0);
      if (descending) rows.reverse();
      const page = Number(query.page), perPage = Number(query.per_page);
      return reply({items:rows.slice((page - 1) * perPage, page * perPage).map(row), total:rows.length, page, per_page:perPage});
    }
    const match = /^\/api\/v1\/content\/([^/]+)(\/[a-z]+)?$/.exec(path);
    const item = match && state.articles.find(candidate => candidate.content_id === match[1]);
    if (item) {
      const action = match[2] ?? "";
      const version = request.headers()["if-match"];
      const write = method !== "GET" && action !== "/schedule";
      if (write && version !== `"${item.version}"`) return reply({title:"The article changed."}, 412);
      if (action === "" && method === "GET") return reply(withTaken(item));
      if (action === "" && method === "DELETE") {
        if (!state.session.capabilities?.includes("settings")) return reply({title:"Deleting an article permanently requires the site-wide settings capability."}, 403);
        if (!item.trashed) return reply({type:"urn:pressprout:problem:content-not-trashed", title:"Move the article to Trash first."}, 409);
        if (item.blocked) return reply({type:"urn:pressprout:problem:content-purge-blocked", title:"Blocked.", sections:1, leased_deliveries:0}, 409);
        state.articles = state.articles.filter(other => other !== item);
        return reply({content_id:item.content_id, revisions:item.draft_revision, menu_items:item.menuItems ?? 0, revoked_packages:0});
      }
      if (action === "" && method === "PUT") {
        const body = request.postDataJSON();
        Object.assign(item, {title:body.title, slug:body.slug, term_ids:body.term_ids, version:item.version + 1, draft_revision:item.draft_revision + 1});
        return reply(item);
      }
      if (action === "/trash") {
        if (method === "PUT") Object.assign(item, {trashed:true, last_path:item.path ?? item.last_path, published_revision:undefined, visibility:undefined, path:undefined,
          published_at:undefined, scheduled_at:undefined});
        else item.trashed = false;
        item.version += 1;
        return reply(withTaken(item));
      }
      if (action === "/publication") {
        if (method === "POST") {
          const body = request.postDataJSON();
          (state.publications ??= []).push({id:item.content_id, ...body});
          Object.assign(item, {published_revision:body.revision, visibility:body.visibility, path:body.path, last_path:undefined, last_path_taken:undefined,
            published_at:"2026-11-28T10:00:00Z", scheduled_at:undefined, generation:(item.generation ?? 0) + 1});
        } else {
          const body = request.postDataJSON();
          if (body?.draft_schedule_generation !== undefined && body.draft_schedule_generation !== (item.schedule_generation ?? 0)) return reply({title:"Schedule changed."}, 409);
          Object.assign(item, {scheduled_at:undefined, schedule_generation:undefined, schedule_action:undefined});
          if (!item.published_revision) return reply(withTaken(item));
          Object.assign(item, {last_path:item.path ?? item.last_path, published_revision:undefined, visibility:undefined, path:undefined, published_at:undefined});
        }
        item.version += 1;
        return reply(withTaken(item));
      }
      if (action === "/schedule") {
        if (method === "GET") {
          if (item.scheduled_at) return reply({generation:3, state:"pending"});
          return query.optional === "true" ? route.fulfill({status:204}) : reply({title:"Not found."}, 404);
        }
        if (method === "PUT") {
          if (version !== `"${item.version}"`) return reply({title:"The article changed."}, 412);
          const body = request.postDataJSON();
          (state.schedules ??= []).push({id:item.content_id, ...body});
          Object.assign(item, {scheduled_at:body.due_at, schedule_action:body.action, schedule_generation:body.expected_generation + 1});
          return reply({...body, generation:1, state:"pending"});
        }
        item.scheduled_at = undefined;
        return reply({generation:4, state:"canceled"});
      }
    }
    return reply({items:[], layouts:[]});
  };
}
