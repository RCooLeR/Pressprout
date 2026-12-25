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
const userID = "50000000-0000-4000-8000-000000000001";

test("grants are trimmed, administrators hold the whole site and scope problems are found early", async () => {
  const {grantBody, grantProblem, sameGrant, bulkGrant} = await load();
  assert.deepEqual(grantBody({role: "admin", locale: "uk"}), {role: "admin"});
  assert.deepEqual(grantBody({role: "editor", locale: " uk "}), {role: "editor", locale: "uk"});
  assert.equal(grantProblem({role: "translator", locale: "  "}), "locale-required");
  assert.equal(grantProblem({role: "translator", locale: "uk"}), "");
  assert.equal(sameGrant({role: "editor", locale: ""}, {role: "editor"}), true);
  assert.equal(sameGrant({role: "editor", locale: "uk"}, {role: "editor"}), false);
  assert.deepEqual(bulkGrant({role: "translator", locale: "uk"}, "admin"), {role: "admin"});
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
  assert.deepEqual([open(`users/${userID}`).screen?.id, open(`users/${userID}`).rest], ["users", userID]);
  assert.equal(open("users/new").screen?.id, "user-new");
  assert.equal(open("users/roles").screen?.id, "user-roles");
  assert.equal(open("profile").screen?.id, "profile");
  assert.equal(open("integration-keys", translator).screen?.id, "integration-keys");
  assert.equal(open(`user-integration-keys/${userID}`).screen?.id, "user-integration-keys");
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

test("multi-grant normalization, validation, equality and site-timezone end-date conversion", async () => {
  const {
    defaultSiteGrant, normalizeSiteGrants, siteGrantProblem, sameSiteGrants,
    siteGrantsFromUser, endDateToSiteMidnightUTC, utcEndsAtToDateInput, MAX_USER_GRANTS,
  } = await load();
  assert.equal(MAX_USER_GRANTS, 20);
  assert.deepEqual(defaultSiteGrant("translator"), {role: "translator", all_gardens: true, all_locales: false, locales: [], all_types: true});

  // Admin grant always normalizes to unrestricted with no end date.
  assert.deepEqual(normalizeSiteGrants([{
    role: "admin", all_gardens: false, gardens: ["g1"], all_locales: false, locales: ["ja"], all_types: false, types: ["t1"], ends_at: "2026-12-31T00:00:00Z",
  }]), [{role: "admin", all_gardens: true, all_locales: true, all_types: true}]);

  // Validation catches empty selection in any restricted dimension.
  assert.equal(siteGrantProblem({role: "editor", all_gardens: false, gardens: [], all_locales: true, all_types: true}), "garden-required");
  assert.equal(siteGrantProblem({role: "translator", all_gardens: true, all_locales: true, all_types: true}), "locale-required");
  assert.equal(siteGrantProblem({role: "editor", all_gardens: true, all_locales: true, all_types: false, types: []}), "type-required");
  assert.equal(siteGrantProblem({role: "editor", all_gardens: false, gardens: ["g1"], all_locales: false, locales: ["en", "ja"], all_types: false, types: ["t1"]}), "");

  // Equality ignores unsorted duplicate IDs / locales.
  assert.equal(sameSiteGrants(
    [{role: "editor", all_gardens: false, gardens: ["g2", "g1"], all_locales: false, locales: ["uk", "en"], all_types: true}],
    [{role: "editor", all_gardens: false, gardens: ["g1", "g2", "g1"], all_locales: false, locales: ["en", "uk"], all_types: true}],
  ), true);
  assert.equal(sameSiteGrants([], []), true);
  assert.equal(sameSiteGrants([], [defaultSiteGrant("editor")]), false);

  // Legacy ManagedUser without grants array falls back cleanly; empty grants array stays 0 grants.
  assert.deepEqual(siteGrantsFromUser({role: "translator", locale: "uk"}), [{
    role: "translator", all_gardens: true, all_locales: false, locales: ["uk"], all_types: true,
  }]);
  assert.deepEqual(siteGrantsFromUser({role: "", grants: []}), []);

  // End-date conversion: inclusive 2026-06-15 in UTC -> 2026-06-16T00:00:00Z; in Europe/Kyiv (UTC+3 summer) -> 2026-06-15T21:00:00Z.
  const utcEnd = endDateToSiteMidnightUTC("2026-06-15", "UTC");
  assert.equal(utcEnd, "2026-06-16T00:00:00Z");
  assert.equal(utcEndsAtToDateInput(utcEnd, "UTC"), "2026-06-15");

  const kyivSummer = endDateToSiteMidnightUTC("2026-06-15", "Europe/Kyiv");
  assert.equal(kyivSummer, "2026-06-15T21:00:00Z");
  assert.equal(utcEndsAtToDateInput(kyivSummer, "Europe/Kyiv"), "2026-06-15");

  const kyivWinter = endDateToSiteMidnightUTC("2026-01-15", "Europe/Kyiv");
  assert.equal(kyivWinter, "2026-01-15T22:00:00Z");
  assert.equal(utcEndsAtToDateInput(kyivWinter, "Europe/Kyiv"), "2026-01-15");
});
