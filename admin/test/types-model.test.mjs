import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The field group builder's model (field types, choices, copies, clones, editor tabs, checks
// before saving), the type settings form rules, group addresses and the per-type admin menu,
// without a browser.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
  define:{"process.env.NODE_ENV":'"production"'}, stdin:{
    contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/types/builder/field-types';
      export * from './features/types/builder/schema-model';
      export {cloneSelection} from './features/types/builder/clone-fields';
      export {cleanSettings, settingsProblem} from './features/types/type-edit';
      export {deletedFieldIDs, groupPath, parseGroupPath} from './features/types/types-api';
      export {typeMenu, menuTypes, typeMenuIcon} from './features/types/type-menu';
      export {resolveTypeQuery, typeQueryValue} from './features/types/type-ref';
      export {isReusableSectionType} from './sections';
      export {buildDeskMenu} from './desk/registry';
      export {deskFeatures} from './desk/features';
      export {deskMenuSections} from './desk/menu-sections';
      export {translateMessage} from './desk-language';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const m = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
await Promise.all(m.deskLocales.map(m.loadDeskLocale));

const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
let sequence = 500;
const nextID = () => id(sequence++);

test("stored fields show as ACF field types and a new type resets type-specific settings", () => {
  const cases = [
    [{kind:"text"}, "text"], [{kind:"text", text_editor:"textarea"}, "textarea"], [{kind:"text", text_editor:"html_source"}, "wysiwyg"],
    [{kind:"text", text_editor:"color"}, "color_picker"], [{kind:"text", choices:[{value:"a", label:"A"}]}, "select"],
    [{kind:"json", choice_list:true}, "checkbox"], [{kind:"json"}, "json"], [{kind:"boolean"}, "true_false"], [{kind:"decimal"}, "number"],
    [{kind:"reference", reference_editor:"image"}, "image"], [{kind:"reference", reference_editor:"image", reference_list:true}, "gallery"],
    [{kind:"reference", reference_editor:"article", reference_list:true}, "relationship"], [{kind:"reference"}, "reference_id"],
    [{kind:"container", layout:"repeater"}, "repeater"], [{kind:"container", layout:"group"}, "group"],
    [{kind:"container", layout:"flexible", one_layout:true}, "flexible_content"], [{kind:"container", layout:"layout"}, "layout"],
    [{kind:"container", layout:"custom"}, "container"],
    [{kind:"text", presentation:{format:"email"}}, "email"], [{kind:"text", presentation:{format:"url"}}, "url"],
    [{kind:"text", presentation:{format:"time"}}, "time_picker"], [{kind:"text", presentation:{control:"message"}}, "message"],
    [{kind:"text", choices:[{value:"a", label:"A"}], presentation:{control:"radio"}}, "radio"],
    [{kind:"text", choices:[{value:"a", label:"A"}], presentation:{control:"button_group"}}, "button_group"],
    [{kind:"decimal", presentation:{control:"range"}}, "range"], [{kind:"integer", presentation:{control:"range"}}, "range"],
    [{kind:"json", presentation:{format:"link"}}, "link"], [{kind:"boolean", presentation:{control:"switch"}}, "true_false"],
  ];
  for (const [shape, type] of cases) assert.equal(m.fieldTypeOf({id:id(1), key:"k", ...shape}), type, JSON.stringify(shape));
  // A new select without choices yet keeps showing as a select.
  assert.equal(m.fieldTypeOf({id:id(1), key:"k", kind:"text"}, "select"), "select");
  assert.equal(m.fieldTypeOf({id:id(1), key:"k", kind:"boolean"}, "select"), "true_false");
  const before = {id:id(1), key:"k", label:"Format", kind:"text", max_length:20, editor_default:"x", required:true, public:true};
  const gallery = m.withFieldType(before, "gallery");
  assert.deepEqual(gallery, {id:id(1), key:"k", label:"Format", kind:"reference", reference_editor:"image", reference_list:true, required:true, public:true});
  const image = m.withFieldType(before, "image");
  assert.equal(image.public, undefined, "single references are never public");
  assert.deepEqual(m.withFieldType({...before, choices:[{value:"a", label:"A"}]}, "checkbox").choices, [{value:"a", label:"A"}]);
  const flexible = m.withFieldType(before, "flexible_content");
  assert.equal(flexible.one_layout, true);
  assert.equal(flexible.layout, "flexible");
  // A type change keeps the width and drops settings of the old type; messages store nothing.
  const decorated = {...before, presentation:{width:50, placeholder:"x", format:"email"}};
  assert.deepEqual(m.withFieldType(decorated, "button_group").presentation, {width:50, control:"button_group"});
  const message = m.withFieldType(decorated, "message");
  assert.deepEqual([message.required, message.public, message.presentation], [undefined, undefined, {width:50, control:"message"}]);
  assert.equal("presentation" in m.withFieldType(before, "text"), false);
});

test("the type picker offers layouts only inside flexible content and no references in private groups", () => {
  const ids = options => m.availableFieldTypes(options).map(type => type.id);
  assert.deepEqual(ids({insideFlexible:true, references:true}), ["layout"]);
  assert.ok(!ids({insideFlexible:false, references:true}).includes("layout"));
  assert.ok(ids({insideFlexible:false, references:true}).includes("gallery"));
  const privateTypes = ids({insideFlexible:false, references:false});
  for (const reference of ["image", "gallery", "file", "post_object", "relationship", "reference_id"]) assert.ok(!privateTypes.includes(reference), reference);
  assert.ok(privateTypes.includes("repeater"));
});

test("choices read and write as ACF lines and report duplicates", () => {
  assert.deepEqual(m.parseChoices("paperback : Paperback\n\nhardcover : Hard cover\nebook\n"), {choices:[
    {value:"paperback", label:"Paperback"}, {value:"hardcover", label:"Hard cover"}, {value:"ebook", label:"ebook"}], problem:""});
  assert.equal(m.formatChoices([{value:"a", label:"A"}, {value:"b", label:"b"}]), "a : A\nb");
  assert.equal(m.parseChoices("a\na : again").problem, "Use distinct choice values.");
  assert.equal(m.parseChoices(Array.from({length:1025}, (_, index) => `v${index}`).join("\n")).problem, "Use at most 1,024 choices.");
  // A colon without spaces belongs to the value, as in a time or a URL.
  assert.deepEqual(m.parseChoices("10:30").choices, [{value:"10:30", label:"10:30"}]);
});

test("checks before saving cover choices, layouts and tabs as well as the original limits", () => {
  const byID = fields => new Map(fields.map(field => [field.id, field]));
  const checkbox = {id:id(1), key:"tags", kind:"json", choice_list:true};
  assert.equal(m.fieldProblem(checkbox, byID([checkbox])), "Add at least one choice.");
  const flexible = {id:id(2), key:"sections", kind:"container", layout:"flexible", one_layout:true};
  assert.equal(m.fieldProblem(flexible, byID([flexible])), "Add at least one layout.");
  const layout = {id:id(3), key:"quote", kind:"container", layout:"layout", parent_id:flexible.id};
  assert.equal(m.fieldProblem(flexible, byID([flexible, layout])), "");
  assert.equal(m.fieldProblem({id:id(4), key:"", kind:"text"}, new Map()), "Enter a key of at most 128 UTF-8 bytes.");
  assert.equal(m.fieldProblem({id:id(5), key:"x", kind:"text", editor_tab:{group_id:id(6), id:id(7), label:" ", placement:"top"}}, new Map()), "Enter a tab label.");
});

test("duplicates keep their scope, clones get new identities and drop what crosses groups", () => {
  sequence = 500;
  const repeater = {id:id(1), key:"chapters", label:"Chapters", kind:"container", layout:"repeater", min_rows:1};
  const title = {id:id(2), key:"title", kind:"text", parent_id:repeater.id, required:true};
  const flag = {id:id(3), key:"signed", kind:"boolean"};
  const note = {id:id(4), key:"note", kind:"text", conditions:[[{field_id:flag.id, operator:"==", value:"1"}]],
    editor_tab:{group_id:id(8), id:id(9), label:"More", placement:"top"}};
  const fields = [repeater, title, flag, note];
  const copies = m.duplicateField(fields, repeater, nextID, label => `Copy of ${label}`);
  assert.equal(copies.length, 2);
  assert.equal(copies[0].key, "chapters_copy");
  assert.equal(copies[0].label, "Copy of Chapters");
  assert.equal(copies[0].min_rows, undefined, "minimums go so existing content stays valid");
  assert.equal(copies[1].parent_id, copies[0].id);
  assert.equal(copies[1].required, undefined);
  const noteCopy = m.duplicateField(fields, note, nextID, label => `Copy of ${label}`)[0];
  assert.deepEqual(noteCopy.conditions, note.conditions, "a duplicate keeps conditions on fields beside it");
  assert.notEqual(noteCopy.editor_tab.id, note.editor_tab.id);

  const target = [{id:id(20), key:"note", kind:"text"}];
  const cloned = m.cloneSelection(fields, [note.id, repeater.id], target, true, nextID);
  assert.deepEqual(cloned.map(field => field.key), ["chapters", "title", "note_clone"]);
  assert.equal(cloned.find(field => field.key === "note_clone").conditions, undefined, "conditions on fields left behind are dropped");
  assert.ok(cloned.every(field => !fields.some(source => source.id === field.id)));
  const references = [{id:id(30), key:"cover", kind:"reference", reference_editor:"image", public:true}, {id:id(31), key:"lead", kind:"text", public:true, filterable:true}];
  const privateClone = m.cloneSelection(references, [id(30), id(31)], [], false, nextID);
  assert.deepEqual(privateClone.map(field => [field.key, field.public, field.filterable]), [["lead", undefined, undefined]]);
});

test("editor tabs share an identity by label and a group by placement within one scope", () => {
  sequence = 700;
  const a = {id:id(1), key:"a", kind:"text"};
  const b = {id:id(2), key:"b", kind:"text"};
  const nested = {id:id(3), key:"c", kind:"text", parent_id:id(9)};
  const first = m.assignEditorTab([a, b, nested], a, "Details", "top", nextID);
  const withA = [{...a, editor_tab:first}, b, nested];
  assert.deepEqual(m.assignEditorTab(withA, b, "Details", "top", nextID), first);
  const other = m.assignEditorTab(withA, b, "Media", "top", nextID);
  assert.equal(other.group_id, first.group_id);
  assert.notEqual(other.id, first.id);
  assert.notEqual(m.assignEditorTab(withA, nested, "Details", "top", nextID).group_id, first.group_id, "another scope starts its own tab set");
  assert.equal(m.assignEditorTab(withA, a, "  ", "top", nextID), undefined);
});

test("a merge keeps the conditions, choices and tabs a reader changed", () => {
  const base = {fields:[{id:id(1), key:"a", kind:"text", choices:[{value:"x", label:"X"}]}]};
  const local = {fields:[{...base.fields[0], choices:[{value:"x", label:"X"}, {value:"y", label:"Y"}], conditions:[[{field_id:id(2), operator:"!=empty"}]]}]};
  const latest = {fields:[{...base.fields[0], label:"Renamed"}, {id:id(2), key:"b", kind:"text"}]};
  const merged = m.rebaseSchema(base, local, latest).fields;
  assert.equal(merged[0].label, "Renamed");
  assert.equal(merged[0].choices.length, 2);
  assert.deepEqual(merged[0].conditions, local.fields[0].conditions);
  assert.equal(merged.length, 2);
});

test("a merge keeps deletions of either side, and a deletion names the outermost field", () => {
  const text = (number, parent) => ({id:id(number), key:`f${number}`, kind:"text", ...(parent ? {parent_id:id(parent)} : {})});
  const rows = {id:id(5), key:"rows", kind:"container", layout:"repeater", retired:true};
  const base = {fields:[text(1), {...text(2), retired:true}, rows, text(6, 5), text(3)]};
  const local = {fields:[text(1), text(3), {...text(4), required_to_publish:true}]};
  const latest = {fields:[{...text(1), label:"Renamed"}, {...text(2), retired:true}, rows, text(6, 5), text(7)]};
  // Here the editor deleted 2 and the rows and added 4; meanwhile somebody deleted 3 and added 7.
  const merged = m.rebaseSchema(base, local, latest).fields;
  assert.deepEqual(merged.map(field => field.id).sort(), [id(1), id(4), id(7)]);
  assert.equal(merged.find(field => field.id === id(1)).label, "Renamed");
  assert.deepEqual(m.deletedFieldIDs(latest.fields, merged), [id(2), id(5)]);
  assert.deepEqual(m.deletedFieldIDs(base.fields, base.fields), []);
  const publish = m.rebaseSchema({fields:[text(1)]}, {fields:[{...text(1), required_to_publish:true}]}, {fields:[{...text(1), retired:true}]}).fields[0];
  assert.equal(publish.required_to_publish, true);
  assert.equal(publish.retired, true);
});

test("type settings follow the server limits and drop empty values", () => {
  assert.equal(m.settingsProblem({singular_label:"Book", plural_label:"Books", menu_position:8}), undefined);
  assert.deepEqual(m.settingsProblem({singular_label:" Book"}).field, "singular_label");
  assert.deepEqual(m.settingsProblem({plural_label:" Books"}).field, "plural_label");
  assert.deepEqual(m.settingsProblem({menu_label:"m".repeat(65)}).problem, {message:"Use at most {count} characters.", values:{count:64}});
  assert.equal(m.settingsProblem({description:"Line one\nline two"}), undefined);
  assert.equal(m.settingsProblem({all_items_label:"All\nbooks"}).field, "all_items_label");
  assert.equal(m.settingsProblem({menu_position:100}).field, "menu_position");
  assert.deepEqual(m.cleanSettings({singular_label:"", plural_label:"", menu_label:"Library", hide_from_menu:false, menu_position:0, supports:["seo", "editor"]}),
    {menu_label:"Library", supports:["editor", "seo"]});
  assert.deepEqual(m.cleanSettings({singular_label:"Hardcover"}), {singular_label:"Hardcover"});
  assert.deepEqual(m.cleanSettings({supports:[]}), {supports:[]});
});

test("field group addresses name the location and key", () => {
  assert.equal(m.groupPath({location:"type", key:id(1)}), `types/fields/type/${id(1)}`);
  assert.deepEqual(m.parseGroupPath(`type/${id(1)}`), {location:"type", key:id(1)});
  assert.deepEqual(m.parseGroupPath("options/site-brand"), {location:"options", key:"site-brand"});
  for (const bad of ["options", "type/not-an-id", "options/Brand", "pages/brand", "tag/brand/extra"]) assert.equal(m.parseGroupPath(bad), undefined, bad);
});

test("each visible type gets its own menu section with its list and Add new", () => {
  const operator = {username:"op", role:"admin", public_origin:"https://example.test", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]};
  const types = [
    {type_id:id(3), key:"book", namespace:"library", label:"Book", settings:{plural_label:"Books", menu_position:6, menu_icon:"guides"}},
    {type_id:id(1), key:"post", namespace:"core", label:"Post"},
    {type_id:id(2), key:"event", namespace:"site", label:"Event", settings:{hide_from_menu:true}},
    {type_id:id(4), key:"reusable-section", namespace:"core", label:"Reusable section"},
  ];
  assert.deepEqual(m.menuTypes(types).map(type => type.key), ["book", "post"]);
  assert.equal(m.typeMenuIcon("unknown"), "articles");
  const menu = m.buildDeskMenu(m.deskFeatures, m.deskMenuSections, operator, {screen:"articles", href:"/admin/articles?type=book&s=moby"}, {canCreate:true, types});
  const ids = menu.map(section => section.id);
  assert.ok(ids.indexOf(`type:${id(1)}`) < ids.indexOf(`type:${id(3)}`), "Posts defaults to order 5 above menu_position 6");
  assert.ok(ids.indexOf(`type:${id(3)}`) < ids.indexOf("media"), "a menu position of 6 sits above Media");
  assert.ok(ids.indexOf("media") < ids.indexOf("editorial"));
  assert.ok(!ids.includes(`type:${id(2)}`));
  assert.ok(!ids.includes("articles"), "top-level Articles section is replaced by per-type sections and Editorial");
  const posts = menu.find(section => section.id === `type:${id(1)}`);
  assert.deepEqual(posts.items.map(item => item.href),
    ["/admin/articles?type=post", "/admin/articles/new?type=post", "/admin/taxonomies/category", "/admin/taxonomies/tag"],
    "Categories and Tags attach under Posts when Posts is visible");
  const books = menu.find(section => section.id === `type:${id(3)}`);
  assert.equal(m.translateMessage("en", books.label.catalog, books.label.key), "Books");
  assert.deepEqual(books.items.map(item => [m.translateMessage("en", item.label.catalog, item.label.key, item.label.values), item.href]),
    [["All Books", "/admin/articles?type=book"], ["Add new Book", "/admin/articles/new?type=book"]]);
  assert.deepEqual(books.items.map(item => m.translateMessage("uk", item.label.catalog, item.label.key, item.label.values)), ["Усі: Books", "Додати: Book"]);
  assert.equal(books.current, true, "a search inside Books keeps Books current");
  assert.equal(menu.find(section => section.id === "editorial").current, false);
  const editing = m.buildDeskMenu(m.deskFeatures, m.deskMenuSections, operator, {screen:"articles", href:`/admin/articles/${id(9)}`}, {canCreate:true, types});
  assert.equal(editing.filter(section => section.current).map(section => section.id).join(), "editorial", "per-type entries never claim the editor");
  const reader = m.buildDeskMenu(m.deskFeatures, m.deskMenuSections, {...operator, capabilities:["content", "publish"]}, {screen:"articles", href:"/admin/articles"}, {canCreate:false, types});
  assert.deepEqual(reader.find(section => section.id === `type:${id(1)}`).items.length, 1, "Add new needs the right to create");
  assert.equal(reader.some(section => section.id === "types"), false);

  // Two types sharing a key get namespace-qualified links; a custom reusable-section stays visible.
  const colliding = [
    {type_id:id(1), key:"page", namespace:"core", label:"Page"},
    {type_id:id(2), key:"page", namespace:"library", label:"Catalogue page", settings:{plural_label:"Catalogue pages"}},
    {type_id:id(3), key:"book", namespace:"library", label:"Book"},
    {type_id:id(4), key:"reusable-section", namespace:"core", label:"Reusable section"},
    {type_id:id(5), key:"reusable-section", namespace:"custom", label:"Custom section"},
  ];
  assert.deepEqual(m.menuTypes(colliding).map(type => `${type.namespace}/${type.key}`), ["library/book", "library/page", "custom/reusable-section", "core/page"]);
  assert.equal(m.isReusableSectionType(colliding[3]), true);
  assert.equal(m.isReusableSectionType(colliding[4]), false);
  const dupMenu = m.buildDeskMenu(m.deskFeatures, m.deskMenuSections, operator, {screen:"articles", href:"/admin/articles?type=library%2Fpage"}, {canCreate:true, types:colliding});
  assert.deepEqual(dupMenu.find(section => section.id === `type:${id(1)}`).items.map(item => item.href),
    ["/admin/articles?type=core%2Fpage", "/admin/articles/new?type=core%2Fpage", "/admin/pages/tree", "/admin/pages/sections"]);
  const catSection = dupMenu.find(section => section.id === `type:${id(2)}`);
  assert.deepEqual(catSection.items.map(item => item.href),
    ["/admin/articles?type=library%2Fpage", "/admin/articles/new?type=library%2Fpage"]);
  assert.equal(catSection.current, true);
  assert.equal(dupMenu.find(section => section.id === `type:${id(1)}`).current, false);
  assert.deepEqual(dupMenu.find(section => section.id === `type:${id(3)}`).items.map(item => item.href),
    ["/admin/articles?type=book", "/admin/articles/new?type=book"], "unique keys keep short addresses");
  assert.equal(m.resolveTypeQuery("page", colliding).status, "ambiguous");
  assert.equal(m.resolveTypeQuery("library/page", colliding).type?.type_id, id(2));
  assert.equal(m.resolveTypeQuery("core/page", colliding).type?.type_id, id(1));
  assert.equal(m.resolveTypeQuery("book", colliding).type?.type_id, id(3));
});

test("the Content types section lists types, Add new type, Field groups and Import and export", () => {
  const operator = {username:"op", role:"admin", public_origin:"https://example.test", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]};
  const menu = m.buildDeskMenu(m.deskFeatures, m.deskMenuSections, operator, {screen:"field-groups", href:"/admin/types/fields/type/" + id(1)}, {canCreate:true, types:[]});
  const section = menu.find(entry => entry.id === "types");
  assert.deepEqual(section.items.map(item => [item.label.key, item.href, item.current]), [
    ["All types", "/admin/types", false], ["Add new type", "/admin/types/new", false],
    ["Field groups", "/admin/types/fields", true], ["Import and export", "/admin/types/tools", false]]);
  assert.equal(section.href, "/admin/types");
});

test("Tab rows edit whole runs of neighbouring fields, as ACF's Tab field does", () => {
  const tab = (tabID, label = "Content", group = id(90), placement = "top") => ({group_id: group, id: tabID, label, placement});
  const fields = [
    {id: id(1), key: "intro", kind: "text"},
    {id: id(2), key: "body", kind: "text", editor_tab: tab(id(91))},
    {id: id(3), key: "image", kind: "text", editor_tab: tab(id(91))},
    {id: id(4), key: "seo", kind: "text", editor_tab: tab(id(92), "SEO")},
    {id: id(5), key: "notes", kind: "text"},
  ];
  assert.deepEqual(fields.map((_, index) => m.tabStartingAt(fields, index)?.label), [undefined, "Content", undefined, "SEO", undefined]);
  // Renaming and placing reach every field of the tab or its set.
  assert.deepEqual(m.renameEditorTab(fields, id(91), "Main").map(field => field.editor_tab?.label), [undefined, "Main", "Main", "SEO", undefined]);
  assert.deepEqual(m.placeEditorTabs(fields, id(90), "left").map(field => field.editor_tab?.placement), [undefined, "left", "left", "left", undefined]);
  // Removing a tab hands its fields to the tab before it, or to no tab.
  const merged = m.removeEditorTab(fields, fields, 3);
  assert.deepEqual(merged.map(field => field.editor_tab?.id), [undefined, id(91), id(91), id(91), undefined]);
  const untabbed = m.removeEditorTab(fields, fields, 1);
  assert.deepEqual(untabbed.map(field => field.editor_tab?.id), [undefined, undefined, undefined, id(92), undefined]);
  assert.equal(Object.hasOwn(untabbed[1], "editor_tab"), false);
  // Starting a tab splits the run it is in and joins that tab set.
  const split = m.startEditorTab(fields, fields, 2, "Media", nextID);
  assert.deepEqual(split.map(field => field.editor_tab?.label), [undefined, "Content", "Media", "SEO", undefined]);
  assert.equal(split[2].editor_tab.group_id, id(90));
  assert.notEqual(split[2].editor_tab.id, id(91));
  // After the last tab, a new tab covers the field and joins the set before it.
  const trailing = m.startEditorTab(fields, fields, 4, "More", nextID);
  assert.deepEqual([trailing[4].editor_tab.label, trailing[4].editor_tab.group_id], ["More", id(90)]);
  // Fields before any tab start a new set that covers only themselves, up to the next tab.
  const leading = m.startEditorTab(fields, fields, 0, "Start", nextID);
  assert.deepEqual(leading.map(field => field.editor_tab?.label), ["Start", "Content", "Content", "SEO", undefined]);
  assert.equal(leading[0].editor_tab.group_id, id(90));
});

test("field visibility helpers support private, theme_only, and public_api", () => {
  const priv = {id: id(1), key: "a", kind: "text"};
  const legacyPub = {id: id(2), key: "b", kind: "text", public: true};
  const themeOnly = {id: id(3), key: "c", kind: "text", public: true, visibility: "theme_only"};
  const pubAPI = {id: id(4), key: "d", kind: "text", visibility: "public_api"};
  assert.equal(m.fieldThemeVisible(priv), false);
  assert.equal(m.fieldPublicAPIVisible(priv), false);
  assert.equal(m.fieldThemeVisible(legacyPub), true);
  assert.equal(m.fieldPublicAPIVisible(legacyPub), true);
  assert.equal(m.fieldThemeVisible(themeOnly), true);
  assert.equal(m.fieldPublicAPIVisible(themeOnly), false);
  assert.equal(m.fieldThemeVisible(pubAPI), true);
  assert.equal(m.fieldPublicAPIVisible(pubAPI), true);
  assert.equal(m.withFieldType(themeOnly, "image").visibility, undefined);
  assert.equal(m.withFieldType(themeOnly, "message").visibility, undefined);
  const base = {site_id: id(1), type_id: id(2), namespace: "n", key: "k", label: "L", fields: [legacyPub]};
  const local = {...base, fields: [{...legacyPub, visibility: "theme_only"}]};
  const latest = {...base, fields: [{...legacyPub, label: "Renamed"}]};
  const rebased = m.rebaseSchema(base, local, latest);
  assert.equal(rebased.fields[0].visibility, "theme_only");
  assert.equal(rebased.fields[0].label, "Renamed");
});
