import assert from "node:assert/strict";
import test from "node:test";
import {allowedRichTextLink, fromEditorDocument, fromEditorRuns, normalizeRichTextRel, renderedRichTextLink, toEditorDocument, toEditorRuns} from "../src/rich-document.ts";

test("rich documents and list items preserve combined marks and line breaks", () => {
  const marks = ["bold", "italic", "strike", "code", "superscript"].map(type => ({type}));
  marks.push({type: "link", attrs: {href: "/article#section"}});
  const runs = [{type: "text", text: "label", marks}, {type: "hardBreak"}, {type: "text", text: "word"}];
  const doc = {type: "doc", content: [{type: "paragraph", content: runs}, {type: "paragraph"}]};
  assert.deepEqual(fromEditorDocument(toEditorDocument(doc)), doc);
  assert.deepEqual(fromEditorRuns(toEditorRuns(runs)), runs);
});

test("native scripts compose with other marks and reject baseline conflicts", () => {
  const run = (...types) => [{type:"text",text:"2",marks:types.map(type=>({type}))}];
  assert.deepEqual(fromEditorRuns(toEditorRuns(run("italic", "subscript"))), run("italic", "subscript"));
  for (const types of [["superscript","subscript"], ["subscript","superscript"], ["superscript","superscript"], ["subscript","subscript"]]) {
    assert.equal(toEditorRuns(run(...types)), undefined);
  }
});

test("editor defaults accommodate empty documents and Go's optional fields", () => {
  const doc = {type: "doc", content: [{type: "paragraph", content: null}, {type: "paragraph", content: [
    {type: "text", text: "word", marks: null},
    {type: "hardBreak", text: null, marks: null},
  ]}]};
  assert.deepEqual(toEditorDocument(doc), {type: "doc", content: [
    {type: "paragraph"},
    {type: "paragraph", content: [{type: "text", text: "word"}, {type: "hardBreak"}]},
  ]});
  assert.deepEqual(toEditorDocument({type: "doc", content: []}), {type: "doc", content: [{type: "paragraph"}]});
  assert.deepEqual(fromEditorRuns(toEditorRuns([])), []);
  assert.equal(toEditorDocument({type: "doc", content: null}), undefined);
  assert.equal(toEditorRuns(null), undefined);
});

test("native and list links preserve authored options while rendered new-tab links add noopener", () => {
  const attrs = {href:"/article", target:"_BLANK", rel:"Me\tfriend\r\nATTACHMENT WP.Plugin_2-tag ME nofollow"};
  const runs = [{type:"text", text:"label", marks:[{type:"link", attrs}]}];
  const expected = {href:"/article", target:"_blank", rel:"me friend attachment wp.plugin_2-tag nofollow"};
  assert.deepEqual(fromEditorRuns(toEditorRuns(runs))[0].marks[0].attrs, expected);
  assert.deepEqual(renderedRichTextLink(attrs), {...expected, rel:expected.rel + " noopener"});
  assert.deepEqual(renderedRichTextLink({href:"/existing", target:"_blank", rel:"noopener"}), {href:"/existing",target:"_blank",rel:"noopener"});
  assert.deepEqual(renderedRichTextLink({href:"/current", target:"_SELF", rel:""}), {href:"/current",target:"_self"});
  const plain = toEditorRuns([{type:"text", text:"name", marks:[{type:"link", attrs:{href:"/article"}}]}]);
  plain.content[0].content[0].marks[0].attrs = {href:"/article", target:null, rel:null};
  assert.deepEqual(fromEditorRuns(plain)[0].marks[0].attrs, {href:"/article"});
});

test("portable link relationship tokens keep ASCII and byte length bounds", () => {
  const maxSize = ["a".repeat(63), "b".repeat(63), "c".repeat(63), "1".repeat(64)].join(" ");
  assert.equal(maxSize.length, 256);
  assert.equal(normalizeRichTextRel(maxSize), maxSize);
  assert.equal(normalizeRichTextRel(maxSize + " "), undefined);
  for (const invalid of ["a".repeat(65), "me OpEnEr attachment", "me\u2028", "Kelvin", "_plugin", ".plugin", "-plugin", "plug/in", "me:friend"]) {
    assert.equal(normalizeRichTextRel(invalid), undefined, invalid);
  }
});

test("unsupported rich text uses the legacy fallback", () => {
  for (const options of [
    {target:"named"}, {target:"_BLANK"}, {target:null}, {rel:null}, {rel:"opener"}, {rel:"nofollow ugc"},
    {rel:"nofollow\vugc"}, {rel:"nofollow ".repeat(30)}, {title:"unsupported"},
  ]) {
    const link = {type:"link", attrs:{href:"/article", ...options}};
    assert.equal(toEditorRuns([{type:"text", text:"legacy", marks:[link]}]), undefined);
  }
  assert.equal(toEditorRuns([{type: "text", text: "legacy", marks: [{type: "bold"}, {type: "bold"}]}]), undefined);
  assert.equal(toEditorDocument({type: "doc", content: [{type: "heading", content: []}]}), undefined);
});

test("rich text links require HTTPS or a relative URL", () => {
  const valid = ["https://example.com/word?q=a&b=c", "/en/article", "another#section", "#id", "?next=/article"];
  const invalid = ["//example.com/word", "/%2fexample.com/", "http://example.com/", "javascript:alert(1)",
    "java\nscript:alert(1)", "\\example.com", "https:without-a-host", "https://a@example.com/", "/%5Cpath",
    "https:///example.test", "https://%65xample.test", "https://example.test/%", "/path#%"];
  for (const href of valid) assert.equal(allowedRichTextLink(href), true, href);
  for (const href of invalid) assert.equal(allowedRichTextLink(href), false, href);
});
