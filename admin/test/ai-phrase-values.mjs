import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL("../src/ai-phrase-values.ts", import.meta.url))],
  bundle: true, platform: "node", format: "esm", write: false});
const {parseReviewPhrases, compareReviewPhrases} = await import(
  `data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

test("phrase input keeps literal wording, normalizes equivalent Unicode and preserves first occurrence order", () => {
  assert.deepEqual(parseReviewPhrases("  Café\r\nCafe\u0301\r\n  Київ  \n\n18:00\rResearch  library"), {
    phrases: ["Café", "Київ", "18:00", "Research  library"],
  });
  assert.deepEqual(parseReviewPhrases(" \n "), {phrases: []});
  assert.deepEqual(parseReviewPhrases("🟢".repeat(4096)).phrases, ["🟢".repeat(4096)]);
  for (const input of ["🟢".repeat(4097), "x".repeat(4097), Array.from({length: 33}, (_, i) => String(i)).join("\n")]) {
    assert.ok(parseReviewPhrases(input).error);
    assert.deepEqual(parseReviewPhrases(input).phrases, []);
  }
});

test("event review distinguishes inflections, embedded times and lookalikes while accepting a later complete match", () => {
  const {phrases} = parseReviewPhrases("Київ\n18:00\nLibrary\nRoom\nчитальна зала\nКод-А\nCafé\nC++\n[A+B]");
  const text = "Київська і Київ. 118:00; library, Roomy. Читальна зала. Код-A. Cafe\u0301, C++ і [A+B].";
  assert.deepEqual(compareReviewPhrases(text, phrases), {
    present: ["Київ", "Café", "C++", "[A+B]"],
    missing: ["18:00", "Library", "Room", "читальна зала", "Код-А"],
  });
  assert.deepEqual(compareReviewPhrases("", phrases), {present: [], missing: phrases});
  assert.deepEqual(compareReviewPhrases("Doors open at 18:00.", ["18:00"]), {present: ["18:00"], missing: []});
});
