import assert from "node:assert/strict";
import {test} from "node:test";
import {parseAmount, parseCount, scaleAmount, createAmountFormatter} from "../src/quantities.ts";

test("bounded canonical published decimals reject ambiguous/expensive input", () => {
  assert.equal(parseAmount("12.5"), 12_500_000n);
  assert.equal(parseAmount("0.000001"), 1n);
  assert.equal(parseAmount("999999.999999"), 999_999_999_999n);
  for (const value of ["", "0", "0.000000", "-1", "+1", "01", ".5", "1.", "1,5", " 1", "1 ", "NaN", "Infinity", "1e3", "1e999999999", "1000000", "1.0000001", "9".repeat(100_000)]) {
    assert.equal(parseAmount(value), null, value.slice(0, 20));
  }
});

test("piece counts are canonical whole numbers from one to one thousand", () => {
  assert.equal(parseCount("1"), 1);
  assert.equal(parseCount("1000"), 1000);
  for (const value of ["", "0", "-1", "+1", "01", "1.0", "1e3", "1001", " 12", "Infinity", "9".repeat(100_000)]) {
    assert.equal(parseCount(value), null, value.slice(0, 20));
  }
});

test("rational scaling is exact until a documented six-place rounded result", () => {
  assert.deepEqual(scaleAmount(parseAmount("0.1"), 3, 1), {millionths: 300_000n, belowResolution: false});
  assert.deepEqual(scaleAmount(parseAmount("1"), 1, 3), {millionths: 333_333n, belowResolution: false});
  assert.deepEqual(scaleAmount(parseAmount("1"), 2, 3), {millionths: 666_667n, belowResolution: false});
  assert.deepEqual(scaleAmount(parseAmount("0.000001"), 1, 2), {millionths: 1n, belowResolution: false});
  assert.deepEqual(scaleAmount(parseAmount("999999.999999"), 1000, 1), {millionths: 999_999_999_999_000n, belowResolution: false});
  const tiny = scaleAmount(parseAmount("0.000001"), 1, 1000);
  assert.deepEqual(tiny, {millionths: 0n, belowResolution: true});
  assert.equal(createAmountFormatter("en")(tiny), "< 0.000001");
  assert.equal(createAmountFormatter("en")(scaleAmount(parseAmount("12.5"), 24, 12)), "25");
  assert.equal(createAmountFormatter("uk")(scaleAmount(parseAmount("12.5"), 1, 1)), "12,5");
  assert.equal(createAmountFormatter("ar")(scaleAmount(parseAmount("12.5"), 1, 1)), new Intl.NumberFormat("ar").format(12.5));
  assert.equal(createAmountFormatter("ar-u-nu-arab")(scaleAmount(parseAmount("12.5"), 1, 1)), "١٢٫٥");
});
