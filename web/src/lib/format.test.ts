import assert from "node:assert/strict";
import { test } from "node:test";

import { atLeast, length, span, toDay } from "./format.ts";

test("a number that lark stopped counting says so", () => {
  assert.equal(atLeast({ value: 3 }), "3");
  assert.match(atLeast({ value: 10000, more: true }), /^10.?000\+$/);
  assert.equal(atLeast(undefined), "0");
});

test("a range of days includes both, where the operator is", () => {
  const { since, until } = span("2026-12-01", "2026-12-31");
  assert.equal(new Date(since!).getTime(), new Date(2026, 11, 1).getTime());
  assert.equal(new Date(until!).getTime(), new Date(2027, 0, 1).getTime());
  assert.deepEqual(span(undefined, undefined), {});
  assert.equal(toDay(new Date(2026, 0, 5)), "2026-01-05");
});

test("a recording's length is in minutes and seconds", () => {
  assert.equal(length(65_400), "1:05");
  assert.equal(length(undefined), "0:00");
});
