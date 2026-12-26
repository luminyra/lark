import assert from "node:assert/strict";
import { test } from "node:test";

import type { AppRules, AppSettings } from "./api.ts";
import { direct, fresh, groups, losesCopies, messages, previews, reactions, reports, rulesOf, updateOf } from "./rules.ts";

const settings = (rules: AppRules, app = {}): AppSettings => ({ app: { appId: "a", name: "A", enabled: true, ...app }, revision: "7", rules });

test("a group that nobody changed writes back what was there", () => {
  const rules: AppRules = { ...fresh, recallWindowSeconds: "0", editWindowSeconds: "90", groupRates: { created: 0, added: 50 }, reactions: { enabled: true, maxPerUser: 3, maxEmojis: 9 }, hidePreviews: true };
  for (const g of [direct, groups, messages, reactions, reports, previews]) {
    const group = g as typeof direct;
    assert.deepEqual({ ...rules, ...group.write(group.read(rules), rules) }, rules);
    assert.deepEqual(group.check(group.read(rules)), {});
  }
});

test("a save sends every rule, those that the console does not know too", () => {
  const known = { ...fresh, tomorrow: "rule" } as AppRules;
  const sent = updateOf(settings(known), { hidePreviews: true });
  assert.deepEqual(sent, { revision: "7", enabled: true, rules: { ...known, hidePreviews: true } });
  assert.equal(updateOf(settings(known), {}, false).enabled, false);
});

test("zero is always and no limit", () => {
  assert.equal(messages.read({ ...fresh, recallWindowSeconds: "0" }).recall.always, true);
  assert.equal(messages.write({ ...messages.read(fresh), edit: { always: true, n: "x", unit: "day" } }, fresh).editWindowSeconds, "0");
  const g = groups.read({ ...fresh, groupRates: {} });
  assert.deepEqual([g.created.none, g.added.none], [true, true]);
  // Left out as a whole, the rates are the usual ones.
  assert.equal(groups.read({ ...fresh, groupRates: null }).added.n, "200");
});

test("what lark would refuse is said beside its field", () => {
  const g = groups.read(fresh);
  assert.deepEqual(groups.check({ ...g, max: "1", created: { n: "0", none: false }, added: { n: "x", none: true } }), { max: ["number", { min: 2, max: 100_000 }], created: ["number", { min: 1, max: 1_000_000 }] });
  const r = reports.read(fresh);
  assert.deepEqual(reports.check({ ...r, enabled: true, kinds: [] }), { kinds: ["kinds"] });
  assert.deepEqual(reports.check({ ...r, kinds: ["Off topic"] }), { kinds: ["kind", { name: "Off topic" }] });
  assert.deepEqual(reports.check({ ...r, kinds: [], retention: { n: "0", unit: "day" } }), { retention: ["span"] });
  assert.deepEqual(reactions.check({ enabled: true, perUser: "1001", emojis: "5" }), { perUser: ["number", { min: 1, max: 1000 }] });
  // Of reactions that are off, a number that is none is not sent.
  assert.deepEqual(reactions.write({ enabled: false, perUser: "", emojis: "5" }, fresh).reactions, { enabled: false, maxPerUser: 10, maxEmojis: 5 });
});

test("only a shorter time deletes copies, and an app that was stopped may have kept them longer", () => {
  assert.equal(losesCopies(settings(fresh), { reportCopyRetentionSeconds: "86400" }), true);
  assert.equal(losesCopies(settings(fresh), { reportCopyRetentionSeconds: "8640000" }), false);
  assert.equal(losesCopies(settings(fresh), { hidePreviews: true }), false);
  const stopped = settings({}, { stopped: true });
  assert.equal(losesCopies(stopped), true);
  assert.equal(rulesOf(stopped), fresh);
});
