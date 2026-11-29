import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Custom role editing rules without a browser: the capability sets the matrix sends, role IDs
// suggested from labels, and the identity catalog's Polish texts.
async function load() {
  const {outputFiles} = await build({bundle: true, format: "esm", platform: "browser", write: false, jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'}, stdin: {
      contents: `export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/users/roles-model';
        export {identityMessages, roleHolders, signedOutAccounts} from './features/users/identity-messages';
        export {catalogTranslation, deskPlural} from './desk-language-packs';`,
      resolveDir: fileURLToPath(new URL("../src/", import.meta.url)), loader: "ts",
    }});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

test("custom role capability sets keep Read drafts and never carry site.operate", async () => {
  const model = await load();
  assert.ok(!model.customCapabilities.includes("site.operate"));
  assert.deepEqual(model.roleCapabilities([]), []);
  assert.deepEqual(model.roleCapabilities(["content.publish", "site.operate", "content.edit", "content.edit"]),
    ["content.read_draft", "content.edit", "content.publish"]);
  assert.deepEqual(model.toggleCapability(["content.read_draft"], "forms.review", true), ["content.read_draft", "forms.review"]);
  // Read drafts stays while another capability needs it, and goes once nothing does.
  assert.deepEqual(model.toggleCapability(["content.read_draft", "forms.review"], "content.read_draft", false), ["content.read_draft", "forms.review"]);
  assert.deepEqual(model.toggleCapability(["content.read_draft", "forms.review"], "forms.review", false), ["content.read_draft"]);
  assert.deepEqual(model.toggleCapability(["content.read_draft"], "content.read_draft", false), []);
  assert.deepEqual(model.toggleCapability(["content.read_draft"], "site.operate", true), ["content.read_draft"]);
  assert.ok(model.sameCapabilities(["content.edit"], ["content.read_draft", "content.edit"]));
  assert.ok(!model.sameCapabilities(["content.edit"], ["content.read_draft"]));
});

test("role IDs and labels follow the server's rules", async () => {
  const model = await load();
  assert.equal(model.roleNameFromLabel("Proof Reader (EN)"), "proof-reader-en");
  assert.equal(model.roleNameFromLabel("Éditeur adjoint"), "editeur-adjoint");
  assert.equal(model.roleNameFromLabel("2nd shift"), "nd-shift");
  assert.equal(model.roleNameFromLabel("Коректор"), "");
  assert.equal(model.roleNameFromLabel("a".repeat(60)).length, 40);
  assert.ok(model.validRoleName("proof-reader"));
  for (const name of ["", "Proof", "1st", "-x", "a".repeat(41), "a_b"]) assert.ok(!model.validRoleName(name), name);
  assert.ok(model.roleLabelUsable("Коректор"));
  for (const label of ["", " Reviewer", "Reviewer ", "я".repeat(65)]) assert.ok(!model.roleLabelUsable(label), label);
});

test("every identity text has a Polish translation and the plurals have every form", async () => {
  const model = await load();
  for (const key of Object.keys(model.identityMessages)) {
    assert.ok(model.catalogTranslation("pl", model.identityMessages, key), `missing Polish text: ${key}`);
  }
  for (const catalog of [model.roleHolders, model.signedOutAccounts]) {
    for (const locale of ["en", "uk", "pl"]) {
      for (const count of [1, 2, 5, 21]) assert.match(model.deskPlural(locale, catalog, count), new RegExp(`\\b${count}\\b`));
    }
  }
});
