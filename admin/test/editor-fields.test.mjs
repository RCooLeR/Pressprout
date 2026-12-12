import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Field groups as edit screen boxes (the editor's grouping and the builder's group model), the
// account's server-kept box layout and editor choices, and the move of this browser's old values.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
  define:{"process.env.NODE_ENV":'"production"'}, stdin:{
    contents:`export * from './features/editor/field-groups';
      export * from './features/editor/editor-preferences';
      export {boxLayoutState, typeLayout, startCollapsed} from './features/editor/editor-boxes';
      export * from './features/types/builder/schema-groups-model';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const m = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const field = (number, extra = {}) => ({id:id(number), key:`f${number}`, kind:"text", ...extra});

test("a schema without groups keeps one Custom fields box", () => {
  const fields = [field(1), field(2)];
  assert.deepEqual(m.fieldGroups(fields).map(group => [group.key, group.position, group.fields.length]), [["fields", "normal", 2]]);
  assert.deepEqual(m.fieldGroups([], []), []);
  assert.equal(m.fieldGroupBoxID({key:"fields"}), "fields:fields");
});

test("groups order by position and order, and sub-fields follow their top-level field", () => {
  const fields = [
    field(1),
    field(2, {kind:"container", layout:"group", group:"side"}),
    field(3, {parent_id:id(2)}),
    field(4, {group:"hero"}),
    field(5, {group:"gone"}),
    field(6, {group:"late"}),
  ];
  const groups = [
    {key:"main", title:"Details", label_placement:"left"},
    {key:"side", title:"Notes", position:"side", collapsed:true},
    {key:"late", position:"normal", order:-2, style:"seamless"},
    {key:"hero", position:"after_title", order:5},
    {key:"empty"},
  ];
  const result = m.fieldGroups(fields, groups);
  assert.deepEqual(result.map(group => group.key), ["hero", "late", "main", "side"]);
  assert.deepEqual(result.find(group => group.key === "main").fields.map(f => f.key), ["f1", "f5"]);
  assert.deepEqual(result.find(group => group.key === "side").fields.map(f => f.key), ["f2", "f3"]);
  const main = result.find(group => group.key === "main");
  assert.equal(main.labelsLeft, true);
  assert.equal(main.title, "Details");
  assert.equal(result.find(group => group.key === "late").seamless, true);
  assert.equal(result.find(group => group.key === "side").collapsed, true);
});

test("the builder adds, moves and removes groups without losing a field's box", () => {
  let groups = m.addSchemaGroup([], "Field group 2");
  assert.deepEqual(groups, [{key:"fields"}, {key:"group-2", title:"Field group 2"}]);
  groups = m.addSchemaGroup(groups, "Field group 3");
  assert.equal(groups[2].key, "group-3");
  const fields = [field(1), field(2, {group:"group-2"}), field(3, {kind:"container", layout:"group", group:"group-3"}), field(4, {parent_id:id(3)})];
  const byID = new Map(fields.map(f => [f.id, f]));
  assert.equal(m.groupOfField(fields[3], byID, groups), "group-3");
  assert.equal(m.groupOfField(fields[0], byID, groups), "fields");
  assert.deepEqual([...m.fieldsByGroup(fields, groups)].map(([key, members]) => [key, members.length]), [["fields", 1], ["group-2", 1], ["group-3", 2]]);

  // Moving the first group down keeps its fields with it.
  const moved = m.moveSchemaGroup(groups, fields, "fields", 1);
  assert.deepEqual(moved.groups.map(group => group.key), ["group-2", "fields", "group-3"]);
  assert.equal(moved.fields[0].group, "fields");
  assert.equal(moved.fields[1].group, undefined);
  assert.deepEqual([...m.fieldsByGroup(moved.fields, moved.groups)].map(([key, members]) => [key, members.map(f => f.key)]),
    [["group-2", ["f2"]], ["fields", ["f1"]], ["group-3", ["f3", "f4"]]]);

  // Removing a group moves its fields to the first group; one group left means one box.
  const removed = m.removeSchemaGroup(groups, fields, "group-3");
  assert.deepEqual(removed.groups.map(group => group.key), ["fields", "group-2"]);
  assert.equal(removed.fields[2].group, undefined);
  const single = m.removeSchemaGroup(removed.groups, removed.fields, "group-2");
  assert.deepEqual(single.groups, []);
  assert.ok(single.fields.every(f => f.group === undefined));

  assert.deepEqual(m.assignFieldGroup(field(9, {group:"x"}), "fields", groups), field(9));
  assert.equal(m.assignFieldGroup(field(9), "group-3", groups).group, "group-3");
  assert.equal(m.schemaGroupsProblem([{key:"Main"}]), "Enter a group key of lowercase letters, digits, hyphens and underscores.");
  assert.equal(m.schemaGroupsProblem([{key:"a"}, {key:"a"}]), "Each field group needs its own key.");
  assert.equal(m.schemaGroupsProblem(groups), "");
  assert.deepEqual(m.cleanSchemaGroups([{key:"a", title:"  ", position:"normal", order:0, style:"boxed", label_placement:"top", collapsed:false, description:" "},
    {key:"b", title:" Notes ", position:"side", order:3, style:"seamless", label_placement:"left", collapsed:true}]),
    [{key:"a"}, {key:"b", title:"Notes", position:"side", order:3, collapsed:true, style:"seamless", label_placement:"left"}]);
});

test("box layouts follow the account, with default-collapsed boxes the reader opened", () => {
  let layout = {};
  const defaults = new Set([...m.startCollapsed, "fields:notes"]);
  const state = () => m.boxLayoutState(layout, defaults, change => { layout = change(layout); });
  assert.equal(state().isCollapsed("tools"), true);
  assert.equal(state().isCollapsed("seo"), false);
  state().toggle("tools");
  assert.deepEqual(layout, {collapsed:[], opened:["tools"]});
  assert.equal(state().isCollapsed("tools"), false);
  state().toggle("tools");
  assert.equal(state().isCollapsed("tools"), true);
  state().toggle("seo");
  assert.equal(state().isCollapsed("seo"), true);
  state().expand("fields:notes");
  assert.equal(state().isCollapsed("fields:notes"), false);
  state().move("seo", -1, ["workflow", "seo", "tools"]);
  assert.deepEqual(state().ordered(["workflow", "seo", "tools", "revisions"]), ["seo", "workflow", "tools", "revisions"]);
  state().setHidden("discussion", true);
  assert.equal(state().isHidden("discussion"), true);
  state().setHidden("discussion", false);
  assert.equal(state().isHidden("discussion"), false);
  // The raw field values start hidden; turning them on is remembered as shown.
  assert.equal(state().isHidden("field-data"), true);
  state().setHidden("field-data", false);
  assert.equal(state().isHidden("field-data"), false);
  assert.deepEqual(layout.shown, ["field-data"]);
  state().setHidden("field-data", true);
  assert.equal(state().isHidden("field-data"), true);
  const prefs = {boxes:{default:{hidden:["seo"]}, [id(7)]:{hidden:["tags"]}}};
  assert.deepEqual(m.typeLayout(prefs, id(7)), {hidden:["tags"]});
  assert.deepEqual(m.typeLayout(prefs, id(8)), {hidden:["seo"]});
  assert.deepEqual(m.typeLayout({}, ""), {});
});

test("this browser's old layout and editor choices move to the server once", () => {
  const values = new Map([
    [m.legacyBoxesKey, JSON.stringify({order:["seo", "BAD ID", "seo"], collapsed:["tags", "tools"], hidden:["discussion"]})],
    [m.legacyModeKey, JSON.stringify([[id(1).toUpperCase(), "block"], [id(2), "classic"], ["not-an-id", "block"], [id(3), "gutenberg"]])],
  ]);
  const storage = {getItem:key => values.get(key) ?? null};
  assert.deepEqual(m.legacyPreferences(storage), {
    boxes:{default:{order:["seo"], collapsed:["tags", "tools"], opened:["field-data"], hidden:["discussion"]}},
    editors:[{content_id:id(1), editor:"block"}, {content_id:id(2), editor:"classic"}],
  });
  assert.equal(m.legacyPreferences({getItem:() => null}), undefined);
  assert.equal(m.legacyPreferences({getItem:() => "not json"}), undefined);
  assert.equal(m.rememberedEditor({editors:[{content_id:id(1), editor:"block"}]}, id(1).toUpperCase()), "block");
  assert.equal(m.rememberedEditor({}, id(1)), undefined);
  assert.equal(m.rememberedEditor({editors:[{content_id:id(1), editor:"block"}]}, ""), undefined);
  const many = {boxes:Object.fromEntries(Array.from({length:300}, (_, index) => [id(index + 1), {}])),
    editors:Array.from({length:250}, (_, index) => ({content_id:id(index % 240 + 1), editor:"block"}))};
  const clean = m.cleanPreferences({...many, boxes:{...many.boxes, Book:{}}});
  assert.equal(Object.keys(clean.boxes).length, 256);
  assert.equal(clean.boxes.Book, undefined);
  assert.equal(clean.editors.length, 200);
  assert.equal(m.preferencesAccount({site_id:"s", user_id:"u", username:"x"}), "s:u");
  assert.equal(m.preferencesAccount({username:"x"}), "x");
});
