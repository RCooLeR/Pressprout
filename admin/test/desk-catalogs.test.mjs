import assert from "node:assert/strict";
import test from "node:test";
import {verify} from "../scripts/convert-catalogs.mjs";

// Desk texts stay English in code; translations live in src/locales and must name real messages.
// After merging a branch that adds strings the old way, run node scripts/convert-catalogs.mjs.
test("desk catalogs are converted and every translation names a catalog message", () => {
  assert.deepEqual(verify(), []);
});
