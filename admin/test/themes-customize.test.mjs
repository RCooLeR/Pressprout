import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Customize: token values checked and normalized as the server does (internal/themes/tokens.go),
// the values a customization stores, and the sample's roles.
const load = async path => {
  const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL(path, import.meta.url))], bundle: true, platform: "node", format: "esm", write: false});
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
};
const model = await load("../src/features/themes/customize-model.ts");
const {themesMessages} = await load("../src/features/themes/themes-messages.ts");
const flyouts = await load("../src/desk/menu-flyouts.ts");

const tokens = [
  {key: "accent", type: "color", label: "Accent", value: "#556744"},
  {key: "body-font", type: "font", label: "Body font", value: "Georgia, serif"},
  {key: "measure", type: "length", label: "Width", value: "42rem"},
  {key: "surface", type: "color", label: "Background", value: "#fbfaf4"},
  {key: "text", type: "color", label: "Text", value: "#283027"},
  {key: "title-align", type: "choice", label: "Title", value: "start", options: ["start", "center"]},
];

test("normalizes and checks token values like the server", () => {
  assert.equal(model.normalizeTokenValue({type: "color"}, " #AABBCC "), "#aabbcc");
  assert.equal(model.normalizeTokenValue({type: "font"}, "Inter,  system-ui ,sans-serif"), "Inter, system-ui, sans-serif");
  for (const [type, value] of [["color", "#aabbcc"], ["length", "1.5rem"], ["length", "0"], ["length", "60%"],
    ["font", "\"Source Serif\", Georgia, serif"], ["font", "system-ui"]]) {
    assert.equal(model.validTokenValue({type}, value), true, `${type} ${value}`);
  }
  for (const [type, value] of [["color", "#abc"], ["color", "red"], ["length", "12"], ["length", "calc(1rem + 2px)"],
    ["font", "Georgia; } body { color: red"], ["font", "\"Geor\\\"gia\""], ["font", ""]]) {
    assert.equal(model.validTokenValue({type}, value), false, `${type} ${value}`);
  }
  assert.equal(model.validTokenValue({type: "choice", options: ["start", "center"]}, "center"), true);
  assert.equal(model.validTokenValue({type: "choice", options: ["start", "center"]}, "end"), false);
});

test("stores only the values that differ from the theme", () => {
  const values = {...model.tokenValues(tokens), accent: "#AA3300", measure: "42rem", "body-font": "Inter,sans-serif"};
  assert.deepEqual(model.changedValues(tokens, values), {accent: "#aa3300", "body-font": "Inter, sans-serif"});
  assert.deepEqual(model.changedValues(tokens, model.tokenValues(tokens)), {});
  assert.deepEqual(model.invalidTokens(tokens, {...values, measure: "wide"}).map(token => token.key), ["measure"]);
  assert.equal(model.sameValues({a: "1"}, {a: "1"}), true);
  assert.equal(model.sameValues({a: "1"}, {a: "1", b: "2"}), false);
  const properties = model.tokenProperties(tokens, {...values, measure: "wide"});
  assert.equal(properties["--theme-accent"], "#aa3300");
  assert.equal("--theme-measure" in properties, false);
});

test("finds the sample roles by token key and type", () => {
  assert.deepEqual(model.sampleRoles(tokens), {surface: "surface", text: "text", accent: "accent", link: "accent", muted: undefined,
    bodyFont: "body-font", headingFont: "body-font", measure: "measure"});
  assert.ok(Math.abs(model.contrast("#000000", "#ffffff") - 21) < 0.01);
});

test("every Customize text has a catalog message", () => {
  for (const group of model.tokenGroups) assert.ok(Object.hasOwn(themesMessages, group.label), group.label);
  for (const key of ["Enter a colour as #rrggbb.", "Enter a number with px, rem, em, ch, ex, vw, vh or %.",
    "Enter font families separated by commas; quote names with spaces.", "Choose one of the options.", "Customize", "Customized theme"]) {
    assert.ok(Object.hasOwn(themesMessages, key), key);
  }
});

test("a flyout opens upward only where it would not fit below", () => {
  // A 300 px flyout from a section 100 px from the top fits below in a 720 px window.
  assert.equal(flyouts.flyoutOpensUp(100, 140, 300, 720), false);
  // Near the bottom it opens upward, ending at the section's bottom edge.
  assert.equal(flyouts.flyoutOpensUp(600, 640, 300, 720), true);
  // Taller than either side: the side with more room wins.
  assert.equal(flyouts.flyoutOpensUp(300, 340, 900, 720), false);
  assert.equal(flyouts.flyoutOpensUp(500, 540, 900, 720), true);
});
