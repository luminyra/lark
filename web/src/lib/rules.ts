import type { AppRules, AppSettings, GroupAdditions } from "./api.ts";
import { secondsOf, type Span, spanOf } from "./span.ts";

// The rules of an app come in groups, each a form of its own. A group reads
// what it is about from the rules into a draft, which holds numbers as they are
// typed, checks the draft as lark will, and writes it back. A save sends all
// rules all the same: those of the other groups, and those that this console
// does not know, as they came.

// fresh is the rules that lark gives an app that was just added.
export const fresh: AppRules = {
  restrictedDirectAccess: false, directReadReceipts: true, groupReadReceipts: false, groupAdditions: "GROUP_ADDITIONS_MEMBERS", membersCanMentionAll: false, maxGroupMembers: 1000, strictMentions: false,
  recallWindowSeconds: "120", editWindowSeconds: "86400", moderatorsRecall: true, reactions: { enabled: false, maxPerUser: 10, maxEmojis: 50 },
  reportsEnabled: false, reportKinds: ["spam", "harassment", "hate", "violence", "sexual", "illegal", "other"], reportCopyRetentionSeconds: String(90 * 86_400), hidePreviews: false, groupRates: { created: 10, added: 200 },
};

// rulesOf is what an operator goes on from. An app that lark stopped has no
// rules that could be shown: it begins anew.
export const rulesOf = (s: AppSettings): AppRules => (s.app.stopped || !s.rules ? fresh : s.rules);

// Limit is a number that may be left out, for no limit.
export interface Limit {
  n: string;
  none: boolean;
}

// Window is a time that may be left out, for always.
export interface Window extends Span {
  always: boolean;
}

// Mistake is what is wrong with a field: a key of the locales' mistakes, and
// what its text names.
export type Mistake = [key: "number" | "span" | "kinds" | "kind" | "kindsMany", values?: Record<string, number | string>];
export type Mistakes<D> = Partial<Record<keyof D, Mistake>>;

interface Group<D> {
  read: (r: AppRules) => D;
  write: (d: D, r: AppRules) => Partial<AppRules>;
  check: (d: D) => Mistakes<D>;
}

const whole = (text: string) => (/^\d{1,9}$/.test(text.trim()) ? Number(text) : Number.NaN);
const within = (text: string, min: number, max: number): Mistake | undefined => (whole(text) >= min && whole(text) <= max ? undefined : ["number", { min, max }]);
const limitOf = (n: number | undefined, usual: number): Limit => ({ n: String(n || usual), none: !n });
const windowOf = (seconds: string | undefined, usual: string): Window => ({ ...spanOf(Number(seconds) || Number(usual)), always: !Number(seconds) });
const timeOf = (w: Window) => String(w.always ? 0 : secondsOf(w));
const span = (s: Span): Mistake | undefined => (secondsOf(s) === null ? ["span"] : undefined);

// only leaves out the fields with nothing wrong.
const only = <D>(m: Mistakes<D>): Mistakes<D> => Object.fromEntries(Object.entries(m).filter(([, v]) => v)) as Mistakes<D>;
const fine = () => ({});

export const direct: Group<{ restricted: boolean; receipts: boolean }> = {
  read: (r) => ({ restricted: !!r.restrictedDirectAccess, receipts: !!r.directReadReceipts }),
  write: (d) => ({ restrictedDirectAccess: d.restricted, directReadReceipts: d.receipts }),
  check: fine,
};

export const groups: Group<{ additions: GroupAdditions; max: string; created: Limit; added: Limit; receipts: boolean }> = {
  read: (r) => {
    // Left out, the rates are the usual ones, not none.
    const rates = r.groupRates ?? fresh.groupRates!;
    return { additions: r.groupAdditions ?? "GROUP_ADDITIONS_MEMBERS", max: String(r.maxGroupMembers ?? ""), created: limitOf(rates.created, 10), added: limitOf(rates.added, 200), receipts: !!r.groupReadReceipts };
  },
  write: (d, r) => ({ groupAdditions: d.additions, maxGroupMembers: whole(d.max), groupRates: { ...r.groupRates, created: d.created.none ? 0 : whole(d.created.n), added: d.added.none ? 0 : whole(d.added.n) }, groupReadReceipts: d.receipts }),
  check: (d) => only({ max: within(d.max, 2, 100_000), created: d.created.none ? undefined : within(d.created.n, 1, 1_000_000), added: d.added.none ? undefined : within(d.added.n, 1, 1_000_000) }),
};

export const messages: Group<{ recall: Window; edit: Window; moderators: boolean; mentionAll: boolean; strict: boolean }> = {
  read: (r) => ({ recall: windowOf(r.recallWindowSeconds, fresh.recallWindowSeconds!), edit: windowOf(r.editWindowSeconds, fresh.editWindowSeconds!), moderators: !!r.moderatorsRecall, mentionAll: !!r.membersCanMentionAll, strict: !!r.strictMentions }),
  write: (d) => ({ recallWindowSeconds: timeOf(d.recall), editWindowSeconds: timeOf(d.edit), moderatorsRecall: d.moderators, membersCanMentionAll: d.mentionAll, strictMentions: d.strict }),
  check: (d) => only({ recall: d.recall.always ? undefined : span(d.recall), edit: d.edit.always ? undefined : span(d.edit) }),
};

export const reactions: Group<{ enabled: boolean; perUser: string; emojis: string }> = {
  read: ({ reactions: r }) => ({ enabled: !!r?.enabled, perUser: String(r?.maxPerUser || 10), emojis: String(r?.maxEmojis || 50) }),
  // The numbers are kept for when reactions are turned on again.
  write: (d, r) => ({ reactions: { ...r.reactions, enabled: d.enabled, ...(!reactions.check({ ...d, enabled: true }).perUser && { maxPerUser: whole(d.perUser) }), ...(!reactions.check({ ...d, enabled: true }).emojis && { maxEmojis: whole(d.emojis) }) } }),
  check: (d) => (d.enabled ? only({ perUser: within(d.perUser, 1, 1000), emojis: within(d.emojis, 1, 1000) }) : {}),
};

const kindName = /^[a-z0-9_-]{1,64}$/;

export const reports: Group<{ enabled: boolean; kinds: string[]; retention: Span }> = {
  read: (r) => ({ enabled: !!r.reportsEnabled, kinds: r.reportKinds ?? [], retention: spanOf(Number(r.reportCopyRetentionSeconds ?? 0)) }),
  write: (d) => ({ reportsEnabled: d.enabled, reportKinds: d.kinds, reportCopyRetentionSeconds: String(secondsOf(d.retention)) }),
  check: (d) => {
    const odd = d.kinds.find((k) => !kindName.test(k));
    return only({ kinds: odd ? ["kind", { name: odd }] : d.kinds.length > 30 ? ["kindsMany"] : d.enabled && !d.kinds.length ? ["kinds"] : undefined, retention: span(d.retention) });
  },
};

export const previews: Group<{ hidden: boolean }> = {
  read: (r) => ({ hidden: !!r.hidePreviews }),
  write: (d) => ({ hidePreviews: d.hidden }),
  check: fine,
};

// updateOf is a change of an app as lark takes it: everything, with what the
// change is about in the place of what was.
export function updateOf(s: AppSettings, change: Partial<AppRules> = {}, enabled = !!s.app.enabled) {
  return { revision: s.revision ?? "0", enabled, rules: { ...rulesOf(s), ...change } };
}

// losesCopies says whether a change of the rules deletes copies of messages
// that are kept now: those of the reports that were settled longer ago than the
// new time. What an app that lark stopped had before, nobody knows.
export const losesCopies = (s: AppSettings, change: Partial<AppRules> = {}) => !!s.app.stopped || Number(change.reportCopyRetentionSeconds ?? s.rules?.reportCopyRetentionSeconds ?? 0) < Number(s.rules?.reportCopyRetentionSeconds ?? 0);
