import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

async function load() {
  const {outputFiles} = await build({
    bundle: true,
    format: "esm",
    platform: "browser",
    write: false,
    stdin: {
      contents: `export * from './features/settings/limits-model';`,
      resolveDir: fileURLToPath(new URL("../src/", import.meta.url)),
      loader: "ts",
    },
  });
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("limits model covers all 56 fields across 6 tabs and validates bounds and cross-field rules", async () => {
  const {
    limitFields,
    limitsTab,
    limitsTabs,
    toLimitsDraft,
    fingerprintLimits,
    validateLimitsDraft,
    draftToLimitsPayload,
  } = await load();

  assert.equal(limitsTabs.length, 6);
  assert.equal(limitFields.length, 56);
  assert.equal(limitsTab("agents"), "agents");
  assert.equal(limitsTab("unknown"), "media");
  assert.equal(limitsTab(null), "media");

  const defaults = {};
  const bounds = {};
  for (const field of limitFields) {
    defaults[field.key] = 50;
    bounds[field.key] = {min: 1, max: 10000, default: 50};
  }
  defaults.html_cache_max_mib = 16;
  defaults.html_cache_max_entry_kib = 1024;
  defaults.analytics_retention_days = 365;
  defaults.analytics_search_retention_days = 90;
  defaults.version = 3;

  const draft = toLimitsDraft(defaults);
  assert.deepEqual(validateLimitsDraft(draft, bounds), {});

  // Out of bounds
  const badRange = {...draft, max_upload_mib: "0"};
  assert.equal(validateLimitsDraft(badRange, bounds).max_upload_mib?.key, "Enter a whole number from {min} to {max}.");

  // Non-integer input
  const nonInt = {...draft, max_menu_items: "12.5"};
  assert.equal(validateLimitsDraft(nonInt, bounds).max_menu_items?.key, "Enter a whole number from {min} to {max}.");

  // Cross-field invariants
  const badInbox = {...draft, agent_inbox_per_connection: "200", agent_inbox_per_site: "100"};
  assert.equal(validateLimitsDraft(badInbox, bounds).agent_inbox_per_site?.key, "Must be at least the per-agent inbox limit ({other}).");

  const badSignIn = {...draft, sign_in_account_attempts: "30", sign_in_source_attempts: "20"};
  assert.equal(validateLimitsDraft(badSignIn, bounds).sign_in_source_attempts?.key, "Must be at least the per-account sign-in limit ({other}).");

  const badCache = {...draft, html_cache_max_mib: "2", html_cache_max_entry_kib: "4096"};
  assert.equal(validateLimitsDraft(badCache, bounds).html_cache_max_entry_kib?.key, "Cannot exceed the total HTML cache memory budget ({max} KiB).");

  const badAnalytics = {...draft, analytics_retention_days: "30", analytics_search_retention_days: "60"};
  assert.equal(validateLimitsDraft(badAnalytics, bounds).analytics_search_retention_days?.key, "Cannot exceed the main analytics retention period ({max} days).");

  // Fingerprint & payload
  const payload = draftToLimitsPayload(draft, 3);
  assert.equal(payload.expected_version, 3);
  assert.equal(payload.max_upload_mib, 50);
  assert.notEqual(fingerprintLimits(draft), fingerprintLimits({...draft, max_upload_mib: "51"}));
});
