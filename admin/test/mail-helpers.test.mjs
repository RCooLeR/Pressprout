import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The pure parts of Tools › Mail: addresses below tools/mail, template versions recorded with a
// message, locale input, template problems, connection rows and worker agreement.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export {mailView} from './features/mail/mail-screen';
      export {templateSource, templateProblems, problemCode} from './features/mail/mail-api';
      export {canonicalLocale, problemMessage, placeholder, actionLabel} from './features/mail/labels';
      export {connectionRows, workersDisagree} from './features/mail/mail-transport';
      export {languageState} from './features/mail/template-list';
      export {designFromText, designText, newBlock, writeDesign, layoutSection, placeBlock, writePattern} from './features/mail/mail-design';
      export {mailMessages} from './features/mail/mail-messages';
      export {catalogTranslation} from './desk-language-packs';
      export {APIError} from './api';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"tsx",
  }, jsx:"automatic"});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

test("addresses below tools/mail open the log, a message, templates, the editor or transport", async () => {
  const {mailView} = await load();
  const none = new URLSearchParams();
  assert.deepEqual(mailView("", none), {view:"log"});
  assert.deepEqual(mailView("templates", none), {view:"templates"});
  assert.deepEqual(mailView("transport", none), {view:"transport"});
  assert.deepEqual(mailView("templates", new URLSearchParams("notification=account.password_reset&locale=uk")), {view:"editor", notification:"account.password_reset"});
  assert.deepEqual(mailView("templates", new URLSearchParams("notification=../x")), {view:"templates"});
  assert.deepEqual(mailView("019AC000-0000-7000-8000-000000000086", none), {view:"detail", id:"019ac000-0000-7000-8000-000000000086"});
  for (const rest of ["templates/", "templates/x", "019ac000", "logs"]) assert.deepEqual(mailView(rest, none), {view:"missing"});
});

test("template versions read as built-in, site versions or tests", async () => {
  const {templateSource} = await load();
  assert.deepEqual(templateSource("account.password_reset.site-v12"), {kind:"site", notification:"account.password_reset", version:12});
  assert.deepEqual(templateSource("public-form.v1"), {kind:"built-in"});
  assert.deepEqual(templateSource("account.password_changed.v1"), {kind:"built-in"});
  assert.deepEqual(templateSource("mail.test"), {kind:"test"});
  assert.deepEqual(templateSource("form.submit.test"), {kind:"test", notification:"form.submit"});
  assert.deepEqual(templateSource("1"), {kind:"other"});
});

test("locale input, problems and labels", async () => {
  const {canonicalLocale, problemMessage, placeholder, actionLabel, templateProblems, problemCode, APIError, mailMessages, catalogTranslation} = await load();
  assert.equal(canonicalLocale(" de-at "), "de-AT");
  assert.equal(canonicalLocale("uk"), "uk");
  for (const bad of ["", "not a locale", "x".repeat(36), "de_AT", "<b>"]) assert.equal(canonicalLocale(bad), "");
  assert.equal(placeholder("reset_link"), "{{reset_link}}");
  assert.equal(actionLabel("form.submit"), "Form submission");
  assert.equal(actionLabel("module.custom"), undefined);
  // Every code the server can send has its own text, and every text is translated.
  for (const code of ["required", "too-long", "multiple-lines", "invalid-text", "invalid-mjml", "malformed-placeholder", "unknown-variable", "variable-not-allowed", "missing-variable"]) {
    for (const field of ["subject", "body"]) {
      const key = problemMessage(field, code);
      assert.notEqual(key, "The template cannot be used.", code);
      assert.ok(Object.hasOwn(mailMessages, key), key);
      assert.ok(catalogTranslation("pl", mailMessages, key), `Polish for ${key}`);
    }
  }
  const refused = new APIError(422, "refused", {type:"urn:pressprout:problem:template", problems:[{field:"body", code:"missing-variable", variable:"reset_link"}]});
  assert.deepEqual(templateProblems(refused), [{field:"body", code:"missing-variable", variable:"reset_link"}]);
  assert.equal(problemCode(new APIError(409, "x", {type:"urn:pressprout:problem:operator-mailbox"})), "operator-mailbox");
  assert.deepEqual(templateProblems(new Error("x")), []);
  for (const key of Object.keys(mailMessages)) assert.ok(catalogTranslation("pl", mailMessages, key) || /^[A-Z0-9 ]+$|^(HTML|SMTP|HTTPS|STARTTLS)$/.test(key), `Polish for ${key}`);
});

test("mail design keeps literal text, escapes attributes and preserves link variables on conversion", async () => {
  const {designFromText, designText, newBlock, writeDesign, deskLocales, catalogTranslation, mailMessages} = await load();
  const source = designFromText("Hello <b> & welcome\n\n{{reset_link}}\n\n", "Reset password");
  assert.match(source, /Hello &lt;b&gt; &amp; welcome/);
  assert.match(source, /href="\{\{reset_link\}\}".*>Reset password<\/mj-button>/);
  const link = newBlock("Button", "Open", "{{invite_link}}");
  const blocks = [newBlock("Text", "Hi {{username}}"), newBlock("Divider"), link];
  const design = blocks => ({sections:[{attrs:{}, columns:[{attrs:{}, blocks}]}]});
  assert.equal(designText(design(blocks)), "Hi {{username}}\n\nOpen\n{{invite_link}}");
  assert.match(writeDesign(design([newBlock("Button", "Open", 'https://example.org/?a="&b=2')])), /a=&quot;&amp;b=2/);
  for (const locale of deskLocales.filter(tag => tag !== "en")) {
    for (const key of ["Design with MJML", "Convert to plain text", "Button link", "Phone preview", "Desktop preview",
      "Add section", "Width", "Column", "Save section", "Save block", "Mobile layout"]) {
      assert.ok(catalogTranslation(locale, mailMessages, key), locale + ": " + key);
    }
  }
});

test("mail layouts retain order when moving blocks and collapsing columns", async () => {
  const {newBlock, designText, layoutSection, placeBlock, writePattern} = await load();
  const row = layoutSection([25, 50, 25]);
  row.columns[0].blocks.push(newBlock("Text", "A"), newBlock("Text", "B"));
  row.columns[1].blocks.push(newBlock("Text", "C"));
  const next = placeBlock({sections:[row]}, {section:0, column:0, block:0}, {section:0, column:2, block:0}).next;
  assert.equal(designText(next), "B\n\nC\n\nA");
  assert.equal(designText({sections:[row]}), "A\n\nB\n\nC");
  const merged = layoutSection([100], next.sections[0]);
  assert.equal(designText({sections:[merged]}), "B\n\nC\n\nA");
  assert.ok(!writePattern(merged).includes("width="));
  assert.ok(writePattern(row).includes('width="50%"'));
});

test("connection rows join the reported configuration with recent attempts", async () => {
  const {connectionRows, workersDisagree, languageState} = await load();
  const transport = {configuration:"routes", sender_routes:0, recovery_key:false, failure_alerts:false, connections:[
    {key:"transactional", transport:"smtp", security:"starttls", authentication:true}]};
  const health = [{key:"transactional", outcomes:{accepted:2}, last_attempt_at:"2026-11-28T10:00:00Z", last_outcome:"accepted"},
    {key:"retired", outcomes:{failed:1}, last_attempt_at:"2026-11-27T10:00:00Z", last_outcome:"failed"}];
  const rows = connectionRows(transport, health);
  assert.deepEqual(rows.map(row => [row.key, Boolean(row.report), row.health?.outcomes]), [["transactional", true, {accepted:2}], ["retired", false, {failed:1}]]);
  assert.deepEqual(connectionRows(undefined, []), []);
  const at = "2026-11-28T10:00:00Z", since = Date.parse("2026-11-28T09:00:00Z");
  assert.equal(workersDisagree([{reported_at:at, transport}, {reported_at:at, transport:{...transport}}], since), false);
  assert.equal(workersDisagree([{reported_at:at, transport}, {reported_at:at, transport:{...transport, recovery_key:true}}], since), true);
  assert.equal(workersDisagree([{reported_at:at, transport}, {reported_at:"2026-11-20T10:00:00Z", transport:{...transport, recovery_key:true}}], since), false);
  const summary = {key:"form.submit", variables:[], built_in_locales:["en"], saved:[{locale:"uk"}]};
  assert.equal(languageState(summary, "uk"), "site");
  assert.equal(languageState(summary, "en"), "built-in");
  assert.equal(languageState(summary, "pl"), "fallback");
});
