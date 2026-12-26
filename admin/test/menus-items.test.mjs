import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The menus screen's editable item model: round trips to the saved form, the checks that
// mirror the server's, and keys suggested from menu names.
const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/features/menus/menu-items.ts", import.meta.url))], bundle:true, platform:"node", format:"esm", write:false});
const items = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

test("round-trips saved entries through editable items", () => {
  assert.equal(items.maxMenuItems, 300);
  const entries = [
    {label:"Home", url:"/"},
    {label:"About", content_id:"0190a0b0-0000-7000-8000-000000000001", query:"?edition=2026", title:"Who we are", children:[
      {label:"Team", term_id:"0190a0b0-0000-7000-8000-000000000002", query:"?sort=az", new_tab:true, rel:"nofollow", class:"menu-cta"},
    ]},
    {label:"Visit", group:true, class:"menu-group is-wide", children:[{label:"Map", url:"#map"}]},
  ];
  const editable = items.editableItems(entries);
  assert.deepEqual(editable.map(item => item.kind), ["url", "article", "group"]);
  assert.equal(new Set(items.editableItems(entries).map(item => item.id)).size, 3);
  assert.deepEqual(items.savedEntries(editable), entries);
  assert.equal(items.itemCount(editable), 5);
  assert.equal(items.itemsDepth(editable), 2);
  assert.equal(items.queryProblem(""), "");
  assert.equal(items.queryProblem("?edition=2026&page=2"), "");
  assert.notEqual(items.queryProblem("edition=2026"), "");
  assert.notEqual(items.queryProblem("?a=1#frag"), "");
});

test("checks items as the server does", () => {
  assert.equal(items.urlProblem("/about"), "");
  assert.equal(items.urlProblem("#map"), "");
  assert.equal(items.urlProblem("https://example.com/a?b=c"), "");
  for (const bad of ["javascript:alert(1)", "//example.com", "http://example.com", "about", "/a b", "https://"]) {
    assert.notEqual(items.urlProblem(bad), "", bad);
  }
  assert.equal(items.labelProblem(" "), "Enter a navigation label.");
  assert.equal(items.labelProblem("x".repeat(161)), "Use 160 characters or fewer.");
  assert.equal(items.labelProblem("я".repeat(160)), "");
  assert.equal(items.titleProblem(""), "");
  assert.equal(items.titleProblem("Line\nbreak"), "Enter a plain-text title or leave it blank.");
  assert.equal(items.relProblem("nofollow noreferrer", true), "");
  assert.equal(items.relProblem("opener", true), "Remove opener to open this link in a new tab.");
  assert.equal(items.relProblem("nofollow nofollow", false), "Use relationship words such as nofollow, separated by spaces.");
  assert.equal(items.classProblem(""), "");
  assert.equal(items.classProblem(" menu-cta  is-new "), "");
  for (const bad of ["1st", "a:hover", "dup dup", "a".repeat(65), Array.from({length:15}, () => "abcdefghij").map((word, i) => word + i).join(" ")]) {
    assert.equal(items.classProblem(bad), "Use CSS class names such as menu-cta, separated by spaces, up to 160 characters.", bad);
  }
  assert.deepEqual(items.savedEntries([items.newMenuItem({label:"Home", url:"/", className:"  menu-cta   is-new "})]), [{label:"Home", url:"/", class:"menu-cta is-new"}]);
  const group = items.newMenuItem({kind:"group", label:"Visit"});
  assert.equal(items.itemProblems(group).group, "Add a sub item to this group before saving.");
  const broken = items.newMenuItem({kind:"url", label:"", url:"ftp://x"});
  assert.deepEqual(items.invalidItems([group, {...broken, children:[]}]), [group.id, broken.id]);
});

test("suggests a menu key from its name and validates keys", () => {
  assert.equal(items.suggestMenuKey("Main menu"), "main-menu");
  assert.equal(items.suggestMenuKey("  Café & Garden — 2026 "), "cafe-garden-2026");
  assert.equal(items.suggestMenuKey("2026 footer"), "footer");
  assert.equal(items.suggestMenuKey("Головне меню"), "");
  assert.equal(items.suggestMenuKey("a".repeat(60)).length, 48);
  assert.equal(items.validMenuKey("footer-links"), true);
  for (const bad of ["Footer", "footer--links", "-footer", "1footer", "footer_links", "a".repeat(49)]) assert.equal(items.validMenuKey(bad), false, bad);
  assert.equal(items.nameProblem(""), "");
  assert.equal(items.nameProblem("Main\tmenu"), "Enter a plain-text name on one line.");
});
