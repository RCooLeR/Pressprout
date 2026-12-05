import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Users and roles without a browser: the grant rules the forms check before they send anything,
// password generation, and the addresses and menu of the users screens.
async function load() {
  const {outputFiles} = await build({bundle: true, format: "esm", platform: "browser", write: false, jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'}, stdin: {
      contents: `export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/users/roles-model';
        export {resolveDeskScreen, buildDeskMenu} from './desk/registry';
        export {deskFeatures} from './desk/features';
        export {deskMenuSections} from './desk/menu-sections';
        export {usersMessages} from './features/users/users-messages';
        export {translateMessage} from './desk-language';`,
      resolveDir: fileURLToPath(new URL("../src/", import.meta.url)), loader: "ts",
    }});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

const operator = {username: "operator", role: "admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin: ""};
const translator = {username: "olena", role: "translator", locale: "uk", capabilities:["content"],   public_origin: ""};
const article = "50000000-0000-4000-8000-000000000001";

test("grants are trimmed, administrators hold the whole site and scope problems are found early", async () => {
  const {grantBody, grantProblem, sameGrant, bulkGrant} = await load();
  assert.deepEqual(grantBody({role: "admin", locale: "uk", content_id: article}), {role: "admin"});
  assert.deepEqual(grantBody({role: "editor", locale: " uk ", content_id: ""}), {role: "editor", locale: "uk"});
  assert.equal(grantProblem({role: "translator", locale: "  "}), "locale-required");
  assert.equal(grantProblem({role: "editor", content_id: "not-a-uuid"}), "article-invalid");
  assert.equal(grantProblem({role: "editor", content_id: "00000000-0000-0000-0000-000000000000"}), "article-invalid");
  assert.equal(grantProblem({role: "translator", locale: "uk", content_id: article}), "");
  assert.equal(sameGrant({role: "editor", locale: ""}, {role: "editor"}), true);
  assert.equal(sameGrant({role: "editor", locale: "uk"}, {role: "editor"}), false);
  assert.deepEqual(bulkGrant({role: "translator", locale: "uk", content_id: article}, "admin"), {role: "admin"});
  assert.deepEqual(bulkGrant({role: "editor", locale: "uk"}, "publisher"), {role: "publisher", locale: "uk"});
  assert.equal(bulkGrant({role: "editor"}, "translator"), undefined);
});

test("usernames and passwords follow the server's rules and generated passwords are usable", async () => {
  const {validUsername, passwordUsable, generatePassword, roleOrder} = await load();
  assert.equal(validUsername("New.Writer_2"), true);
  assert.equal(validUsername("-leading"), false);
  assert.equal(validUsername("a".repeat(65)), false);
  assert.equal(passwordUsable("fourteen chars"), false);
  assert.equal(passwordUsable("fifteen chars!!"), true);
  assert.equal(passwordUsable("ж".repeat(513)), false);
  const generated = new Set(Array.from({length: 20}, () => generatePassword()));
  assert.equal(generated.size, 20);
  for (const password of generated) assert.ok(passwordUsable(password) && password.length === 24, password);
  assert.deepEqual(roleOrder(["custom:b", "translator", "admin", "custom:a"], [{id: "custom:a", label: "Zeta"}, {id: "custom:b", label: "Alpha"}]),
    ["admin", "translator", "custom:b", "custom:a"]);
});

test("users screens have addresses, operator-only menus and a profile for everyone", async () => {
  const {resolveDeskScreen, buildDeskMenu, deskFeatures, deskMenuSections, usersMessages, translateMessage} = await load();
  const open = (path, session = operator) => resolveDeskScreen(deskFeatures, {path, query: new URLSearchParams()}, session);
  assert.deepEqual([open("users").screen?.id, open("users").rest], ["users", ""]);
  assert.deepEqual([open(`users/${article}`).screen?.id, open(`users/${article}`).rest], ["users", article]);
  assert.equal(open("users/new").screen?.id, "user-new");
  assert.equal(open("users/roles").screen?.id, "user-roles");
  assert.equal(open("profile").screen?.id, "profile");
  assert.equal(open("integration-keys", translator).screen?.id, "integration-keys");
  assert.equal(open(`user-integration-keys/${article}`).screen?.id, "user-integration-keys");
  for (const id of ["users", "user-new", "user-roles", "user-integration-keys"]) {
    assert.equal(deskFeatures.flatMap(feature => feature.screens).find(screen => screen.id === id).visible(translator), false, id);
  }
  const menu = session => buildDeskMenu(deskFeatures, deskMenuSections, session, {href: "/admin/"}, {canCreate: false})
    .find(section => section.id === "users")?.items.map(item => item.href);
  assert.deepEqual(menu(operator), ["/admin/users", "/admin/users/new", "/admin/users/roles", "/admin/profile", "/admin/integration-keys"]);
  assert.deepEqual(menu(translator), ["/admin/profile", "/admin/integration-keys"]);
  assert.equal(translateMessage("uk", usersMessages, "Profile"), "Профіль");
  assert.equal(translateMessage("pl", usersMessages, "Add user"), "Dodaj użytkownika");
});
