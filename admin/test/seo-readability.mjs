import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({stdin:{
  contents:`export {focusDocument} from './src/seo-focus-values';
    export {readabilityAnalyzer,readabilityLimits} from './src/seo-readability-values';`,
  resolveDir:fileURLToPath(new URL("..",import.meta.url)),
},bundle:true,platform:"node",format:"esm",write:false});
const {focusDocument,readabilityAnalyzer,readabilityLimits} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const paragraph = text => ({kind:"paragraph",text});
const analyze = (locale,...texts) => readabilityAnalyzer(locale)(texts.map(paragraph));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
const block = (number,type,attrs,version=1) => ({id:id(number),type,attrs,version});
const p = (...content) => ({type:"paragraph",content});
const run = (text,marks) => ({type:"text",text,...(marks ? {marks} : {})});

test("readability follows article-language sentence boundaries, including common abbreviations and dialogue", () => {
  const cases = [
    ["en-US","Dr. Green arrived. Prof. Robinson stayed.",2],
    ["en","We reviewed e.g. Apples. Later we left.",2],
    ["en","She said, “Why?” and left. He stayed.",2],
    ["en","She said “Go.” Next we left.",2],
    ["en","1. First note. 2. Second note. 3) Next note.",3],
    ["en","Visit https://EXAMPLE.COM/Article/Item?Section=2. Next read example.org.",2],
    ["uk-UA","Проф. Шевченко пішов. Вона лишилась.",2],
    ["uk","Див. табл. 2. Далі текст.",2],
    ["uk","У 2024 р. Вона поїхала.",2],
    ["uk","М. Київ розвивається. «Є зміни». Підсумок.",3],
    ["uk","«Працюємо!» — сказала вона. Пішов дощ.",2],
  ];
  for (const [locale,text,count] of cases) assert.equal(analyze(locale,text).sentences,count,text);
});

test("readability uses documented thresholds, bounded examples, and consecutive in-paragraph openings", () => {
  const sentence = n => [ "First", ...Array(n-1).fill("word") ].join(" ")+".";
  const at = analyze("en",Array(4).fill(sentence(readabilityLimits.sentence)).join(" "));
  assert.equal(at.longSentences.count,0);
  assert.equal(at.longParagraphs.count,0);
  const above = analyze("en",Array(4).fill(sentence(readabilityLimits.sentence+1)).join(" "));
  assert.equal(above.longSentences.count,4);
  assert.equal(above.longSentences.examples.length,3);
  assert.equal(above.longParagraphs.count,1);
  assert.equal(above.longParagraphs.examples[0].words,104);
  assert.equal(above.repeatedOpenings.count,1);
  assert.equal(above.repeatedOpenings.examples[0].sentences,4);
  const withLink = analyze("en",sentence(25).slice(0,-1)+" https://example.net/the/title?Page=2.");
  assert.equal(withLink.longSentences.count,0);
  for (const [value,words] of [
    ["П’ять ранків ми працювали. Пʼять ранків йшов дощ. П'ять ранків було хмарно.","п'ять ранків"],
    ["First notes are ready. First notes are here. First notes were concise.","first notes"],
  ]) {
    const analysis = analyze(value.startsWith("П") ? "uk" : "en",value);
    assert.equal(analysis.repeatedOpenings.count,1);
    assert.equal(analysis.repeatedOpenings.examples[0].opening,words);
  }
  assert.equal(analyze("en","First notes are new. First notes are old.","First notes are brief.").repeatedOpenings.count,0);
  assert.equal(analyze("en","First notes are new. Some changed. First notes are old. First notes are brief.").repeatedOpenings.count,0);
});

test("shared extraction counts authored paragraphs and headings once without draft-only data or opaque blocks", () => {
  const doc = focusDocument(JSON.stringify({format:"pressprout.blocks",version:1,list_blocks:[id(4)],blocks:[
    block(1,"core.heading",{text:"Opening title",level:2}),
    block(2,"core.heading",{level:3,document:{type:"doc",content:[p(run("Rich "),run("heading",[{type:"bold"}]))]}},2),
    block(3,"core.rich-text",{blockquote:true,document:{type:"doc",content:[
      p(run("Italic ",[{type:"italic"}]),run("runs"),{type:"hardBreak"},run("continue.")),p(run("Separate paragraph.")),
    ]}}),
    block(4,"core.list",{ordered:false,items:[{id:id(40),content:[run("List text.")]}]}),
    block(5,"core.image",{version_id:id(50),alt:"Alt text.",caption:"Caption."}),
    block(6,"wordpress.classic-source",{text:"Private ACF identifiers."}),
    block(7,"core.html",{html:"<p>Opaque block.</p>"}),
    {...block(8,"core.paragraph",{text:"Unsupported nested container."}),children:[block(80,"core.paragraph",{text:"Duplicate child."})]},
  ],seo:{description:"Metadata."}}));
  assert.deepEqual(doc.passages,[
    {kind:"heading",text:"Opening title"},{kind:"heading",text:"Rich heading"},
    paragraph("Italic runs continue."),paragraph("Separate paragraph."),
  ]);
  assert.deepEqual(doc.body,["Italic runs continue.","Separate paragraph.","List text.","Caption."]);
  assert.equal(readabilityAnalyzer("en")(doc.passages).sentences,4);
  assert.deepEqual(focusDocument('[{"type":"paragraph","text":"Legacy one."},{"type":"heading","text":"Legacy title"}]').passages,
    [paragraph("Legacy one."),{kind:"heading",text:"Legacy title"}]);
  assert.equal(focusDocument("{"),undefined);
});
