import assert from "node:assert/strict";
import { test } from "node:test";

import { reason, settle, untilOf } from "./schemas.ts";

const now = Date.UTC(2026, 11, 26, 9);
const form = { act: true, recall: true, silence: [] as string[], length: "7" as "7" | "other", at: "", reason: " 广告 " };

test("a reason has 1 to 500 characters", () => {
  assert.equal(reason.parse("  why "), "why");
  assert.equal(reason.safeParse("   ").success, false);
  assert.equal(reason.safeParse("x".repeat(501)).success, false);
});

test("a silence ends in days, or at a time to come", () => {
  assert.equal(untilOf({ length: "7", at: "" }, now), "2027-01-02T09:00:00.000Z");
  assert.equal(untilOf({ length: "other", at: "" }, now), null);
  assert.equal(untilOf({ length: "other", at: "2020-01-01T00:00" }, now), null);
  assert.equal(untilOf({ length: "other", at: "2030-01-01T08:30" }, now), new Date(2030, 0, 1, 8, 30).toISOString());
});

test("dismissing sends nothing else that the form held", () => {
  assert.deepEqual(settle.parse({ ...form, act: false, silence: ["u"] }), { dismiss: true, reason: "广告" });
});

test("acting recalls, silences, or both, and never nothing", () => {
  assert.deepEqual(settle.parse(form), { recall: true, reason: "广告" });
  const both = settle.parse({ ...form, silence: ["u"] });
  assert.deepEqual(both.silenceUserIds, ["u"]);
  assert.ok(Date.parse(both.silenceUntil!) > Date.now());
  assert.equal(settle.parse({ ...form, recall: false, silence: ["u"] }).recall, undefined);
  assert.equal(settle.safeParse({ ...form, recall: false }).success, false);
  assert.equal(settle.safeParse({ ...form, silence: ["u"], length: "other", at: "2020-01-01T00:00" }).success, false);
  // Without anyone to silence, a time that is over does not matter.
  assert.equal(settle.safeParse({ ...form, length: "other", at: "" }).success, true);
});
