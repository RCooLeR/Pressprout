import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The pure parts of the Security screens: textarea lines, Gate policy changes that keep every
// other setting, event counts, adoption totals, number bounds, address scopes, the panel address
// and the Polish catalog.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/security/security-model';
      export {gatePanelSource} from './features/security/gate-panel';
      export {securityMessages} from './features/security/security-messages';
      export {catalogTranslation} from './desk-language-packs';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"tsx",
  }, jsx:"automatic"});
  const module = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(module.deskLocales.map(module.loadDeskLocale));
  return module;
}

const protection = {rate_enabled:true, requests_per_minute:600, not_found_per_minute:30, crawler_requests_per_minute:120, crawler_not_found_per_minute:10,
  login_failures:5, reset_attempts:5, window_minutes:10, lockout_minutes:30, brute_force:true, wordpress_probes:true,
  allow_ips:[], block_ips:[], login_paths:[], reset_paths:[], ignore_404:[]};

test("Gate policy changes keep every other setting and never invent traffic controls", async () => {
  const {withProtection, withMode, lines} = await load();
  const policy = {schema_version:2, mode:"detect-only", exceptions:[{rule_id:942100, route:"/search", method:"GET"}], paranoia_level:2, disabled_rules:[920350], protection};
  const changed = withProtection(policy, {block_ips:lines(" 192.0.2.0/24 \r\n\n198.51.100.7\n")});
  assert.deepEqual(changed.protection.block_ips, ["192.0.2.0/24", "198.51.100.7"]);
  assert.deepEqual({...changed, protection:undefined}, {...policy, protection:undefined});
  assert.equal(changed.protection.requests_per_minute, 600);
  assert.equal(policy.protection.block_ips.length, 0, "the read policy stays untouched");
  assert.equal(withProtection({schema_version:1, mode:"enforce", exceptions:[]}, {brute_force:false}), undefined);
  assert.deepEqual(withMode(policy, "enforce"), {...policy, mode:"enforce"});
});

test("Counts, totals, bounds and scopes", async () => {
  const {eventCounts, filterEvents, adoptionTotals, percent, whole, isAddressScope, addressLockouts} = await load();
  const events = [{action:"blocked"}, {action:"detected"}, {action:"blocked"}];
  assert.deepEqual(eventCounts(events), {blocked:2, detected:1});
  assert.equal(filterEvents(events, "blocked").length, 2);
  assert.equal(filterEvents(events, "").length, 3);
  assert.deepEqual(adoptionTotals([{role:"admin", users:2, authenticator:1, linked_sign_in:0}, {role:"editor", users:5, authenticator:2, linked_sign_in:1}]),
    {users:7, authenticator:3, linked:1});
  assert.equal(percent(199, 200), 99, "never 100% while one account is missing");
  assert.equal(percent(0, 0), 0);
  assert.equal(percent(3, 7), 43);
  assert.equal(whole(" 12 ", 1, 100), 12);
  for (const value of ["", "1.5", "-3", "0", "101", "1e2", "1234567"]) assert.ok(Number.isNaN(whole(value, 1, 100)), value);
  assert.deepEqual(["source", "password-reset-source", "oidc-source", "password-reset-confirm"].filter(isAddressScope).length, 4);
  assert.equal(isAddressScope("account") || isAddressScope("article-password-edition") || isAddressScope("download-password-package"), false);
  assert.equal(addressLockouts({source:2, account:5, "download-password-source":1, "article-password-edition":4}), 3);
});

test("The panel address keeps the site and only known tabs", async () => {
  const {gatePanelSource} = await load();
  assert.equal(gatePanelSource("site-1", "traffic"), "/api/v1/security/aegrail-gate?site=site-1&tab=traffic");
  assert.equal(gatePanelSource("site-1", "../admin"), "/api/v1/security/aegrail-gate?site=site-1&tab=overview");
  assert.equal(gatePanelSource(undefined, null), "/api/v1/security/aegrail-gate?tab=overview");
});

test("Every Security message has a Polish translation that keeps its placeholders", async () => {
  const {securityMessages, catalogTranslation} = await load();
  for (const key of Object.keys(securityMessages)) {
    const polish = catalogTranslation("pl", securityMessages, key);
    assert.ok(polish, `missing Polish for ${key}`);
    const placeholders = text => [...text.matchAll(/\{(\w+)\}/g)].map(match => match[1]).sort();
    assert.deepEqual(placeholders(polish), placeholders(key), key);
    assert.deepEqual(placeholders(securityMessages[key]), placeholders(key), `Ukrainian ${key}`);
  }
});

test("Live traffic filters by Gate action and by text in the address, route or request ID", async () => {
  const {filterHits} = await load();
  const hits = [
    {action:"allowed", ip:"192.0.2.7", route:"Site page", request_id:"aa11"},
    {action:"blocked", ip:"203.0.113.9", route:"/wp-login.php", request_id:"bb22"},
    {action:"detected", route:"/api/…", request_id:"cc33"},
  ];
  assert.equal(filterHits(hits, "", "").length, 3);
  assert.deepEqual(filterHits(hits, "blocked", "").map(hit => hit.request_id), ["bb22"]);
  assert.deepEqual(filterHits(hits, "", " 203.0.113 ").map(hit => hit.request_id), ["bb22"]);
  assert.deepEqual(filterHits(hits, "", "WP-LOGIN").map(hit => hit.request_id), ["bb22"]);
  assert.deepEqual(filterHits(hits, "", "cc3").map(hit => hit.request_id), ["cc33"]);
  assert.equal(filterHits(hits, "allowed", "bb22").length, 0);
});
