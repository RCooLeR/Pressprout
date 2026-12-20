import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Desk addresses, the screen registry and the per-catalog translations, without a browser. The
// real feature list is checked too: unique screen ids and addresses, and menu entries that point
// at existing screens and sections.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
    define:{"process.env.NODE_ENV":'"production"'}, stdin:{
      contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export {deskHref, isDeskAddress} from './desk/router';
        export {trashMessages} from './features/content/trash-messages';
        export {buildDeskMenu, deskMessage, defineDeskFeature, resolveDeskScreen} from './desk/registry';
        export {deskFeatures} from './desk/features';
        export {capabilityShown, moduleOn} from './desk/modules';
        export {deskMenuSections} from './desk/menu-sections';
        export {defineMessages} from './desk-language-packs';
        export {translateMessage} from './desk-language';`,
      resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts",
    }});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

const operator = {username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin:""};
const editor = {username:"editor", role:"editor", capabilities:["content"],   public_origin:""};

test("desk addresses keep screens apart from the bundle and drop empty filters", async () => {
  const {deskHref, isDeskAddress} = await load();
  assert.equal(deskHref("articles", {type:"post", s:"", after:undefined}), "/admin/articles?type=post");
  assert.equal(deskHref("/tools/404"), "/admin/tools/404");
  assert.equal(deskHref(""), "/admin/");
  const url = path => new URL(path, "http://desk.example");
  assert.equal(isDeskAddress(url("/admin/")), true);
  assert.equal(isDeskAddress(url("/admin/articles/50000000-0000-4000-8000-000000000001")), true);
  assert.equal(isDeskAddress(url("/admin/admin.js")), false);
  assert.equal(isDeskAddress(url("/admin/chunks/workspace")), false);
  assert.equal(isDeskAddress(url("/admin/social/google")), false);
  assert.equal(isDeskAddress(url("/api/v1/session")), false);
});

test("the registry resolves exact paths, aliases, prefixes and index claims", async () => {
  const {resolveDeskScreen, defineDeskFeature, deskMessage} = await load();
  const title = deskMessage({Things:"Речі"}, "Things");
  const feature = defineDeskFeature({key:"sample", menu:[], screens:[
    {id:"list", path:"things", aliases:[""], prefix:true, title, visible:() => true, render:() => null},
    {id:"settings", path:"settings/things", title, visible:() => true, render:() => null},
    {id:"events", path:"tools/events", title, visible:() => true, render:() => null,
      claimsIndex:(query, session) => session.capabilities.includes("settings") && query.has("event")},
  ]});
  const at = (path, search = "") => ({path, query:new URLSearchParams(search)});
  assert.equal(resolveDeskScreen([feature], at(""), operator).screen.id, "list");
  assert.equal(resolveDeskScreen([feature], at("", "event=1"), operator).screen.id, "events");
  assert.equal(resolveDeskScreen([feature], at("", "event=1"), editor).screen.id, "list");
  assert.deepEqual({...resolveDeskScreen([feature], at("things/42"), operator), screen:undefined}, {screen:undefined, rest:"42"});
  assert.equal(resolveDeskScreen([feature], at("settings/things"), operator).screen.id, "settings");
  assert.equal(resolveDeskScreen([feature], at("settings/other"), operator).screen, undefined);
});

test("the menu shows visible entries in order and marks the exact address as current", async () => {
  const {buildDeskMenu, defineDeskFeature, deskMessage} = await load();
  const m = key => deskMessage({[key]:key}, key);
  const feature = defineDeskFeature({key:"sample", screens:[
    {id:"list", path:"things", prefix:true, title:m("All things"), visible:() => true, render:() => null},
    {id:"secret", path:"secret", title:m("Secret"), visible:session => session.capabilities.includes("settings"), render:() => null},
  ], menu:[
    {section:"articles", screen:"list", label:m("Add thing"), path:"things/new", order:20, visible:(_session, {canCreate}) => canCreate},
    {section:"articles", screen:"list", order:10},
    {section:"tools", screen:"secret", order:10},
  ]});
  const sections = [
    {id:"tools", label:m("Tools"), icon:"diagnostics", order:75},
    {id:"articles", label:m("Articles"), icon:"articles", order:5},
  ];
  const menu = buildDeskMenu([feature], sections, operator, {screen:"list", href:"/admin/things/new"}, {canCreate:true});
  assert.deepEqual(menu.map(section => section.id), ["articles", "tools"]);
  assert.deepEqual(menu[0].items.map(item => [item.label.key, item.href, item.current]),
    [["All things", "/admin/things", false], ["Add thing", "/admin/things/new", true]]);
  assert.equal(menu[0].href, "/admin/things");
  assert.equal(menu[0].current, true);
  const editing = buildDeskMenu([feature], sections, editor, {screen:"list", href:"/admin/things/42"}, {canCreate:false});
  assert.deepEqual(editing.map(section => section.id), ["articles"]);
  assert.deepEqual(editing[0].items.map(item => [item.label.key, item.current]), [["All things", true]]);
});

test("a built-in module that is off hides its screens, menu entries and capability", async () => {
  const {buildDeskMenu, capabilityShown, defineDeskFeature, deskFeatures, deskMenuSections, deskMessage, moduleOn, resolveDeskScreen} = await load();
  const title = deskMessage({Things:"Речі"}, "Things");
  const feature = defineDeskFeature({key:"sample", module:"forms", menu:[{section:"tools", screen:"things", order:1}], screens:[
    {id:"things", path:"tools/things", title, visible:() => true, render:() => null},
    {id:"reports", path:"tools/reports", module:"analytics", title, visible:() => true, render:() => null},
  ]});
  const on = {...operator, modules:["forms", "analytics"]};
  const off = {...operator, modules:["analytics"]};
  const at = path => ({path, query:new URLSearchParams()});
  assert.equal(resolveDeskScreen([feature], at("tools/things"), off).screen.visible(off), false);
  assert.equal(resolveDeskScreen([feature], at("tools/things"), on).screen.visible(on), true);
  assert.equal(resolveDeskScreen([feature], at("tools/reports"), off).screen.visible(off), true);
  assert.deepEqual(buildDeskMenu([feature], deskMenuSections, off, {href:"/admin/"}, {canCreate:true}), []);
  assert.equal(buildDeskMenu([feature], deskMenuSections, on, {href:"/admin/"}, {canCreate:true}).length, 1);
  // A mocked session without a module list has every module on.
  assert.equal(moduleOn(operator, "forms"), true);
  assert.equal(moduleOn(off, "forms"), false);
  assert.equal(capabilityShown(off, "forms"), false);
  assert.equal(capabilityShown(off, "analytics"), true);
  assert.equal(capabilityShown(off, "content"), true);
  // The real screens of switched-off modules are hidden; the Modules screen and core screens stay.
  const screens = new Map(deskFeatures.flatMap(item => item.screens).map(screen => [screen.id, screen]));
  const none = {...operator, capabilities:[...operator.capabilities, "agents"], modules:[], remote_mcp:true, can_manage_network:true, live_editing:true};
  for (const id of ["contributions", "quality", "downloads", "analytics", "consent-settings", "integration-keys", "remote-mcp", "site-sections", "import", "network", "writing", "discussion", "announcements"]) {
    assert.equal(screens.get(id)?.visible(none), false, id);
    assert.equal(screens.get(id)?.visible({...none, modules:undefined}), true, id);
  }
  for (const id of ["modules", "general", "page-tree", "users"]) assert.equal(screens.get(id)?.visible(none), true, id);
});

test("catalog translations stay with their catalog and fall back to English", async () => {
  const {defineMessages, translateMessage, trashMessages} = await load();
  assert.equal(translateMessage("uk", trashMessages, "Delete permanently"), "Видалити назавжди");
  assert.equal(translateMessage("pl", trashMessages, "Delete permanently"), "Usuń trwale");
  assert.equal(translateMessage("uk-UA", trashMessages, "Delete permanently"), "Видалити назавжди");
  assert.equal(translateMessage("en", trashMessages, "Delete permanently"), "Delete permanently");
  // A catalog that includes another uses its translations; its own keys need their own.
  const catalog = defineMessages("test/catalog", ["Saved {count}"], [trashMessages]);
  assert.equal(translateMessage("uk", catalog, "Delete permanently"), "Видалити назавжди");
  assert.equal(translateMessage("pl", catalog, "Saved {count}", {count:3}), "Saved 3");
  assert.deepEqual(Object.keys(catalog).slice(-1), ["Saved {count}"]);
  // An object defineMessages did not create is shown as written.
  assert.equal(translateMessage("uk", {"Books": "Books"}, "Books"), "Books");
});

test("every desk feature declares unique screens and menu entries that resolve", async () => {
  const {deskFeatures, deskMenuSections, resolveDeskScreen} = await load();
  const screens = deskFeatures.flatMap(feature => feature.screens);
  const ids = screens.map(screen => screen.id);
  assert.equal(new Set(ids).size, ids.length, "screen ids are unique");
  const paths = screens.flatMap(screen => [screen.path, ...(screen.aliases ?? [])]);
  assert.equal(new Set(paths).size, paths.length, "screen addresses are unique");
  assert.equal(new Set(deskFeatures.map(feature => feature.key)).size, deskFeatures.length, "feature keys are unique");
  const sections = new Set(deskMenuSections.map(section => section.id));
  for (const feature of deskFeatures) {
    for (const entry of feature.menu) {
      assert.ok(ids.includes(entry.screen), `${feature.key}: menu entry for unknown screen ${entry.screen}`);
      assert.ok(sections.has(entry.section), `${feature.key}: unknown menu section ${entry.section}`);
    }
  }
  for (const screen of screens) {
    const found = resolveDeskScreen(deskFeatures, {path:screen.path, query:new URLSearchParams()}, operator).screen;
    assert.equal(found?.id, screen.id, `${screen.path} opens ${screen.id}`);
    assert.match(screen.path, /^(?:[a-z0-9-]+(?:\/[a-z0-9-]+)*)$/, `${screen.id} has a plain address`);
  }
  assert.equal(resolveDeskScreen(deskFeatures, {path:"", query:new URLSearchParams()}, operator).screen.id, "articles");
  assert.equal(resolveDeskScreen(deskFeatures, {path:"", query:new URLSearchParams("publication_event=e1")}, operator).screen.id, "diagnostics");
});
