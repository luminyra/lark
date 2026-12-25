import assert from "node:assert/strict";
import { test } from "node:test";

import { problem } from "./problem.ts";

test("problem reads lark's reason and words", () => {
  const info = { title: "Conflict", detail: "The template changed.", details: [{ "@type": "type.googleapis.com/google.rpc.ErrorInfo", reason: "LARK_TEMPLATE_CHANGED", domain: "lark.luminyra.dev" }] };
  assert.deepEqual(problem(JSON.stringify(info)), { message: "The template changed.", reason: "LARK_TEMPLATE_CHANGED" });
  assert.deepEqual(problem(JSON.stringify({ type: "https://lark.luminyra.dev/errors/LARK_NOT_FOUND", title: "Not Found" })), { message: "Not Found", reason: "LARK_NOT_FOUND" });
});

test("problem takes any other answer as it is", () => {
  assert.deepEqual(problem(" bad gateway\n"), { message: "bad gateway", reason: "" });
  assert.deepEqual(problem("null"), { message: "null", reason: "" });
  assert.deepEqual(problem(JSON.stringify({ details: [{ reason: "OTHER" }], message: "x" })), { message: "x", reason: "" });
});
