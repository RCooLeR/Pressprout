import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({
  stdin:{contents:`export * from "./src/features/editor/seo-checks.ts"; export {focusDocument} from "./src/seo-focus-values.ts";`,
    resolveDir:fileURLToPath(new URL("../", import.meta.url)), loader:"ts"},
  bundle:true, platform:"node", format:"esm", write:false,
});
const {seoChecks, seoScore, bodyImageAlts, focusDocument} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const body = (blocks, seo) => JSON.stringify({format:"pressprout.blocks", version:1, blocks, ...(seo ? {seo} : {})});
const paragraph = (number, text) => ({id:id(number), type:"core.paragraph", version:1, attrs:{text}});
const heading = (number, text) => ({id:id(number), type:"core.heading", version:1, attrs:{level:2, text}});
const image = (number, alt) => ({id:id(number), type:"core.image", version:1, attrs:{version_id:id(900 + number), alt, caption:""}});
const byID = analysis => Object.fromEntries(analysis.checks.map(check => [check.id, check]));
const filler = count => Array.from({length:count}, (_, index) => `word${index}`).join(" ");

test("a draft without a focus phrase reports the missing phrase and no score", () => {
  const raw = body([paragraph(1, "Seed packets explain sowing.")]);
  const analysis = seoChecks({locale:"en", phrases:[], title:"Seed packets", description:"", slug:"seed-packets", path:"/en/seed-packets",
    doc:focusDocument(raw), imageAlts:bodyImageAlts(raw)});
  const checks = byID(analysis);
  assert.equal(analysis.score, undefined);
  assert.equal(checks.phrase.state, "fail");
  assert.equal(checks["phrase-title"], undefined, "phrase checks need a phrase");
  assert.equal(checks["description-length"].state, "fail");
  assert.equal(checks["title-length"].state, "pass");
  assert.equal(checks.length.state, "fail");
});

test("phrase placement checks follow the title, description, slug, first paragraph and subheadings", () => {
  const raw = body([
    paragraph(1, "A seed packet tells you when to sow."),
    heading(2, "Reading a seed packet"),
    paragraph(3, filler(320)),
    image(4, "The back of a seed packet"),
  ]);
  const analysis = seoChecks({locale:"en", phrases:["seed packet", "seed packets"], title:"How to read a seed packet",
    description:"Sowing depth and spacing: what each line on the back of a seed packet means for your garden beds this spring.",
    slug:"how-to-read-a-seed-packet", path:"/en/how-to-read-a-seed-packet", doc:focusDocument(raw), imageAlts:bodyImageAlts(raw)});
  const checks = byID(analysis);
  for (const key of ["phrase-title", "phrase-description", "phrase-slug", "phrase-first-paragraph", "phrase-text", "phrase-subheading", "image-alt"]) {
    assert.equal(checks[key].state, "pass", key);
  }
  assert.equal(checks.length.state, "improve", "300–599 words is a partial pass");
  assert.equal(checks.length.values.count, 332);
  assert.equal(checks["phrase-title-start"].state, "improve", "the phrase starts in the second half of the title");
  assert.equal(checks["description-length"].state, "improve", "under 120 characters");
  assert.ok(analysis.score > 50 && analysis.score < 100, String(analysis.score));
});

test("misses fail and the score counts improvements by half", () => {
  const raw = body([paragraph(1, "Compost needs air and water.")]);
  const analysis = seoChecks({locale:"en", phrases:["seed packet"], title:"Compost basics", description:"", slug:"compost",
    path:"/en/"+"compost-".repeat(12), doc:focusDocument(raw), imageAlts:[]});
  const checks = byID(analysis);
  assert.equal(checks["phrase-title"].state, "fail");
  assert.equal(checks["phrase-slug"].state, "fail");
  assert.equal(checks["phrase-text"].state, "fail");
  assert.equal(checks["phrase-description"], undefined, "no description to search");
  assert.equal(checks["image-alt"].message, "Add an image to the text.");
  assert.equal(checks["path-length"].state, "improve");
  assert.equal(seoScore([{group:"basic", state:"pass"}, {group:"additional", state:"improve"}, {group:"title", state:"fail"}]), 63);
});

test("density, invalid drafts and Ukrainian word boundaries", () => {
  const dense = body([paragraph(1, "насіння насіння насіння і грунт")]);
  const checks = byID(seoChecks({locale:"uk", phrases:["насіння"], title:"Насіння для саду", description:"", slug:"nasinnia",
    path:"/uk/nasinnia", doc:focusDocument(dense), imageAlts:[]}));
  assert.equal(checks["phrase-title"].state, "pass");
  assert.equal(checks["phrase-title-start"].state, "pass");
  assert.equal(checks.density.state, "improve");
  assert.equal(checks.density.values.density, 60);
  const invalid = byID(seoChecks({locale:"en", phrases:["seed"], title:"Seed", description:"Seed", slug:"seed", path:"",
    doc:undefined, imageAlts:[]}));
  assert.equal(invalid["phrase-text"], undefined, "body checks wait for valid JSON");
  assert.equal(invalid.length, undefined);
  assert.equal(invalid["phrase-slug"].state, "pass");
  assert.deepEqual(bodyImageAlts("not json"), []);
});
