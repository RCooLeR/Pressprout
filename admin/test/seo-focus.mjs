import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({
  entryPoints:[fileURLToPath(new URL("../src/seo-focus-values.ts", import.meta.url))],
  bundle:true, platform:"node", format:"esm", write:false,
});
const {focusDocument, focusCounter, wordTokenizer} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const block = (number, type, attrs) => ({id:id(number), type, attrs, version:1});
const run = (text, marks) => ({type:"text", text, ...(marks ? {marks} : {})});
const paragraph = (...content) => ({type:"paragraph", content});
const item = (number, ...content) => ({id:id(number), content});

test("focus analysis counts approved variants once across native public text units", () => {
  const doc = focusDocument(JSON.stringify({
    format:"pressprout.blocks", version:1, list_blocks:[id(3)], blocks:[
      block(1, "core.heading", {text:"М’ЯКА ВОДА", level:2}),
      block(2, "core.rich-text", {document:{type:"doc", content:[
        paragraph(run("мʼяк", [{type:"bold"}]), run("а "), run("вода", [{type:"link", attrs:{href:"/м’яка-вода"}}])),
        paragraph(run("м’яка")),
        paragraph(run("вода")),
        paragraph(run("Нем’яка вода")),
      ]}}),
      block(3, "core.list", {ordered:false, items:[
        {...item(11, run("дуже мʼякої води")), list:{ordered:false, items:[item(12, run("м'яка вода"))]}},
        item(13, run("м’яка")),
        item(14, run("вода")),
      ]}),
      block(4, "core.list", {ordered:false, items:[item(15, run("м’яка вода"))]}),
      block(5, "wordpress.classic-source", {text:"м’яка вода"}),
      {...block(6, "core.heading", {level:3, document:{type:"doc", content:[
        paragraph(run("м’яка", [{type:"italic"}]), {type:"hardBreak"}, run("вода")),
      ]}}), version:2},
      {...block(7, "core.heading", {level:3, document:{type:"doc", content:[paragraph(run("м’яка вода")), paragraph()]}}), version:2},
    ],
    seo:{title:"мʼяка вода", description:"м’якої води", social_title:"м’яка вода"},
  }));
  const {words} = wordTokenizer("uk");
  const matches = focusCounter(["м’яка вода", "м’якої води", "дуже м’якої води", "М'ЯКА  ВОДА"], words);
  assert.deepEqual(doc.headings, ["М’ЯКА ВОДА", "м’яка вода"]);
  assert.equal(matches.text(doc.headings), 2);
  assert.equal(matches.text(doc.body), 3);
  assert.equal(matches.text([doc.titleOverride]), 1);
  assert.equal(matches.text([doc.descriptionOverride]), 1);
  assert.equal(focusCounter(["води"], words).text(["вода"]), 0);
  assert.equal(focusCounter(["їжак"], words).text(["і\u0308жак"]), 1);
});

test("legacy text contains no cross-block spans and English words use boundaries", () => {
  const doc = focusDocument(JSON.stringify([
    {type:"paragraph", text:"New"},
    {type:"paragraph", text:"York New York City"},
    {type:"heading", text:"NEW   YORK CITY"},
    {type:"heading", text:"A New Yorkshire Town"},
    {type:"core.list", text:"New York"},
  ]));
  const matches = focusCounter(["New York", "York City", "New York City"], wordTokenizer("en").words);
  assert.equal(matches.text(doc.headings), 1);
  assert.equal(matches.text(doc.body), 1);
  assert.equal(matches.text(["new-york-city"]), 1);
  assert.equal(focusDocument("{"), undefined);
});
