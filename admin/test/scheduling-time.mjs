import assert from "node:assert/strict";
import test from "node:test";
import {localScheduleInstants, scheduleOffset} from "../src/scheduling-time.ts";

test("local scheduling distinguishes ordinary times, skipped times, and both repeated instants", () => {
  process.env.TZ = "America/New_York";
  assert.deepEqual(localScheduleInstants("2030-11-04T01:30").map(date => date.toISOString()), ["2030-11-04T06:30:00.000Z"]);
  assert.deepEqual(localScheduleInstants("2030-03-10T02:30"), []);
  const repeated = localScheduleInstants("2030-11-03T01:30");
  assert.deepEqual(repeated.map(date => date.toISOString()), ["2030-11-03T05:30:00.000Z", "2030-11-03T06:30:00.000Z"]);
  assert.deepEqual(repeated.map(date => scheduleOffset(date, process.env.TZ)), ["UTC-04:00", "UTC-05:00"]);
});

test("local scheduling handles a half-hour transition", () => {
  process.env.TZ = "Australia/Lord_Howe";
  assert.deepEqual(localScheduleInstants("2030-10-06T02:15"), []);
  const repeated = localScheduleInstants("2030-04-07T01:45");
  assert.deepEqual(repeated.map(date => date.toISOString()), ["2030-04-06T14:45:00.000Z", "2030-04-06T15:15:00.000Z"]);
  assert.deepEqual(repeated.map(date => scheduleOffset(date, process.env.TZ)), ["UTC+11:00", "UTC+10:30"]);
});

test("local scheduling rejects missing and invalid civil minutes", () => {
  assert.deepEqual(localScheduleInstants(""), []);
  assert.deepEqual(localScheduleInstants("2030-02-30T02:00"), []);
});
