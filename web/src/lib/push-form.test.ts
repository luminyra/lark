import assert from "node:assert/strict";
import { test } from "node:test";

import { again, asIs, changed, type Draft, draftOf, dropped, lost, minutesOf, mistakes, saveOf } from "./push-form.ts";

const saved = {
  settings: { "apns.topic": "com.example", "apns.team_id": "T", "apns.key_id": "K", "apns.development": "true", "huawei.app": "1" },
  secretHints: { "apns.key": "••••", "huawei.secret": "••••", "fcm.credentials": "••••" },
};
const p8 = "-----BEGIN PRIVATE KEY-----\nMIG\n-----END PRIVATE KEY-----\n";
const with_ = (d: Draft, change: Partial<Draft>): Draft => ({ ...d, ...change });

test("what was saved goes back whole, what the console does not know too", () => {
  const d = draftOf(saved);
  assert.deepEqual(d.services, ["apns", "fcm"]);
  assert.equal(changed(d, saved), false);
  assert.deepEqual(saveOf(d), { settings: saved.settings, secrets: {}, keepSecrets: ["apns.key", "huawei.secret", "fcm.credentials"] });
  assert.deepEqual(asIs(saved), saveOf(d));
  assert.deepEqual(mistakes(d, saved), {});
});

test("a service that is removed goes with its secrets, and no other", () => {
  const d = with_(draftOf(saved), { services: ["fcm"] });
  assert.deepEqual(saveOf(d), { settings: { "huawei.app": "1" }, secrets: {}, keepSecrets: ["huawei.secret", "fcm.credentials"] });
  assert.deepEqual(dropped(d, saved), ["apns"]);
  assert.deepEqual(mistakes(with_(d, { services: [] }), saved), { services: "pick" });
});

test("a new secret takes the place of the one before, and an empty one leaves it", () => {
  const d = with_(draftOf(saved), { secrets: { "apns.key": p8, "fcm.credentials": " " } });
  assert.deepEqual(saveOf(d).secrets, { "apns.key": p8.trim() });
  assert.deepEqual(saveOf(d).keepSecrets, ["huawei.secret", "fcm.credentials"]);
});

test("a secret does not follow to another server", () => {
  const d = with_(draftOf(saved), { values: { ...saved.settings, "apns.endpoint": "https://push.example.com" } });
  assert.equal(again(d, saved, "apns.key"), true);
  assert.equal(again(d, saved, "fcm.credentials"), false);
  assert.deepEqual(mistakes(d, saved), { "apns.key": "again" });
});

test("secrets that lark cannot open are all entered again", () => {
  const broken = { ...saved, problem: "The secrets cannot be opened with the keys of [secrets] in lark's configuration. Enter them again." };
  assert.equal(lost(broken), true);
  assert.deepEqual(mistakes(draftOf(broken), broken), { "apns.key": "required", "fcm.credentials": "required" });
  assert.equal(lost({ problem: "The app's key at ward cannot be opened with the keys of [secrets] in lark's configuration, so push tokens cannot be read. Set it again." }), false);
});

test("what cannot be right is said before asking", () => {
  const d: Draft = { services: ["apns", "fcm", "wns"], kept: [], values: { "apns.topic": "t", "apns.team_id": "t", "apns.key_id": "k", "apns.token_refresh": "60m", "apns.endpoint": "http://a.example", "wns.token_url": "http://a.example", "wns.client_id": "c" }, secrets: { "apns.key": "AAAA", "fcm.credentials": '{"project_info":{}}', "wns.client_secret": "s" } };
  assert.deepEqual(mistakes(d, {}), { "apns.key": "p8", "apns.token_refresh": "minutes", "apns.endpoint": "https", "fcm.credentials": "account" });
});

test("minutes are read as lark writes them", () => {
  assert.deepEqual(["50m0s", "1h", "50m", "", "x"].map(minutesOf), ["50", "60", "50", "", "x"]);
});
