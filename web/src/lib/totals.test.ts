import assert from "node:assert/strict";
import { test } from "node:test";

import type { Overview } from "./api";
import { add, today } from "./totals.ts";

const overview = (count: string, until?: string) => ({ messages: [{ day: "2026-12-25", count: "9" }, { day: "2026-12-26", count }], messagesCountedUntil: until }) as Overview;

test("a sum of numbers cut short is cut short", () => {
  assert.deepEqual(add([{ value: 10000, more: true }, { value: 3 }]), { value: 10003, more: true });
  assert.deepEqual(add([{ value: 1 }, { value: 2, more: false }]), { value: 3, more: false });
});

test("today's messages are told once all are counted", () => {
  assert.equal(today([overview("5", "x"), overview("7", "x")]), 12);
  assert.equal(today([overview("5", "x"), overview("7")]), undefined);
  assert.equal(today([]), undefined);
});
