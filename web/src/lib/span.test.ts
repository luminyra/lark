import assert from "node:assert/strict";
import { test } from "node:test";

import { longest, secondsOf, spanOf } from "./span.ts";

test("a time is written in the largest unit that is whole, and read back", () => {
  for (const [seconds, n, unit] of [[120, "2", "minute"], [90, "90", "second"], [86_400, "1", "day"], [90_000, "25", "hour"], [7_776_000, "90", "day"], [0, "0", "second"]] as const) {
    assert.deepEqual(spanOf(seconds), { n, unit });
    if (seconds) assert.equal(secondsOf(spanOf(seconds)), seconds);
  }
});

test("what is no time from a second to ten years is not one", () => {
  for (const n of ["", "0", "-1", "1.5", "two", "3651"]) assert.equal(secondsOf({ n, unit: "day" }), null, n);
  assert.equal(secondsOf({ n: " 3650 ", unit: "day" }), longest);
});
