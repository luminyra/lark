import assert from "node:assert/strict";
import { test } from "node:test";

import { refusalOf } from "./refusal.ts";

const refused = (detail: string, reason = "LARK_INVALID_ARGUMENT") => refusalOf({ reason, detail });

test("a refusal names its field, and why where that is known", () => {
  assert.deepEqual(refused("app_id: is of no app that ward has"), { field: "app_id", key: "noApp" });
  assert.deepEqual(refused("key: is not one that ward takes as a secret key of the app"), { field: "key", key: "wardKeyOther" });
  assert.deepEqual(refused("apns_sandbox.key: must be the PEM content of an APNs .p8 key"), { field: "apns_sandbox.key", key: "p8" });
  assert.deepEqual(refused("fcm.endpoint: is an address in an internal network, which lark does not call", "LARK_INTERNAL_ADDRESS"), { field: "fcm.endpoint", key: "internal" });
  assert.deepEqual(refused("apns.push_type: is odd"), { field: "apns.push_type", key: "other" });
});

test("any other error is none", () => {
  assert.equal(refused("The settings were changed meanwhile.", "LARK_SETTINGS_CHANGED"), null);
  assert.equal(refused("Something is wrong"), null);
  assert.equal(refusalOf(null), null);
});
