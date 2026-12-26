import type { ServerResponse } from "node:http";
import type { Connect, Plugin } from "vite";

import type { App, AppKey, AppRules, AppSettings, AuditEvent, Group, GroupMember, Me, OpenedReport, Overview, Person, PushSettings, Report, ReportedMessage, ReportState, Role, User, WordList } from "../src/lib/api.ts";

// mock answers as lark's console API does, with made-up data, for looking at
// the console without a lark or a ward. What is changed, such as settling a
// report or silencing a member, holds until the mock stops. The cookie "look"
// shows the console's other states: empty, error, slow, denied, viewer, who may
// only read, admin and settings, who have only that role, calm, with no report
// open, counting, a lark that has not counted the messages yet, taken, where
// somebody else settles each report first, raced, where somebody else changes
// settings between the first look and the first save, broken, where what is
// stored of the first app cannot be used, and fresh, a lark without apps.

const start = Date.now();
const ago = (days: number, hours = 0) => new Date(start - (days * 24 + hours) * 3_600_000).toISOString();
const now = () => new Date().toISOString();
const copies = 90 * 86_400_000;

// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const harbor = "01a2a202-8d60-7a76-a67e-cdc8c056fd12";
const lab = "01a2a202-8d65-7045-88f4-0e773daed076";
// spare is one that ward has and lark does not serve until somebody adds it.
const spare = "01a2a202-8d6a-7c18-9be1-52d07f6a3c90";
const wardApps = (url: URL) => ({ apps: [{ app_id: shop, name: "山隅书店" }, { app_id: notes, name: "Fieldnotes" }, { app_id: harbor, name: "Harbor Logistics Partner Portal" }, { app_id: lab, name: "内部实验台" }, { app_id: spare, name: "Reading Club" }].filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const kinds = ["spam", "harassment", "hate", "violence", "sexual", "illegal", "other"];
const apps: App[] = [
  { appId: shop, name: "山隅书店", reports: true, reportKinds: kinds, iconUrl: "", enabled: true, stopped: false },
  { appId: notes, name: "Fieldnotes", reports: false, reportKinds: ["spam", "off-topic"], iconUrl: "", enabled: true, stopped: false },
  { appId: harbor, name: "Harbor Logistics Partner Portal", reports: false, reportKinds: ["spam", "other"], iconUrl: "", enabled: false, stopped: false },
  { appId: lab, name: "内部实验台", reports: false, reportKinds: [], iconUrl: "", enabled: true, stopped: true, problem: "The stored settings are not valid for this version of lark. Save them again." },
];
const operator: Omit<Me, "apps"> = { userId: "01a2a202-8d9c-7b10-9f52-6a1c0e7d2b45", name: "林夏", admin: true, settings: true };
const colleague = "01a2a202-8d9e-7c33-8a07-4be19d50f6c8";

// The people of the made-up ward: the first is the one whom the mocks of the
// other consoles know too.
const uid = (n: number) => `01a2a202-8db2-72e1-b280-${(0x2527dc3780 + n * 7919).toString(16).padStart(12, "0")}`;
const names = ["周砚秋", "Marguerite Delacroix-Fontaine", "Oluwaseun Adebayo", "", "沈知遥", "陆一鸣", "顾南枝", "贺书白", "程小满", "许望舒", "江晚", "方以宁", "赵阿福", "正版低价书商", "宋青禾", "叶临渊", "唐果", "苏木", "韩山童", "秦桑"];
const everyone: Person[] = Array.from({ length: 74 }, (_, i) => ({ userId: uid(i), name: i < names.length ? names[i] : ["阿", "小", "老"][i % 3] + "赵钱孙李周吴郑王冯陈"[(i * 7) % 10] + (i % 4 ? "" : String(i)) }));
const p = (n: number) => everyone[n];

// IDs are longer than a number of JavaScript is exact, as lark's are.
let last = 7340032845123450000n;
const id = () => String((last += 1237n));

const groups: Group[] = [];
const members = new Map<string, GroupMember[]>();
const attributes = new Map<string, Record<string, string>>();
function group(appId: string, name: string, who: number[], days: number, messages: number, idle: number, over: Partial<Group> = {}): Group {
  const g: Group = { conversationId: id(), appId, name, owner: p(who[0]), memberCount: who.length, messageCount: String(messages), state: "GROUP_STATE_OPEN", createTime: ago(days), updateTime: ago(0, idle), ...over };
  groups.unshift(g);
  members.set(g.conversationId, who.map((n, i): GroupMember => ({ user: p(n), role: (i === 0 ? "ROLE_OWNER" : i < 3 && who.length > 5 ? "ROLE_ADMIN" : "ROLE_MEMBER") as Role, joinTime: ago(Math.max(0.2, days - i * 1.7)), silenceUntil: null })));
  return g;
}
const range = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => from + i);
const quiet = ["旧书交换角", "周末徒步与读书", "山隅店员内部群", "诗歌夜读", "儿童绘本妈妈群", "杭州线下签售", "推理迷", "翻译互助", "手账与文具", "历史小组", "二手教材", "咖啡与书", "科幻接龙", "北方书友", "南方书友", "古籍修复入门", "电影原著", "书评互改", "晨读打卡", "旅行文学", "摄影集分享", "哲学入门", "日语原版书", "漫画情报站"];
quiet.forEach((name, i) => group(shop, name, [(i * 3) % 20, ...range(20, 23 + ((i * 11) % 40)), 0].filter((n, k, all) => all.indexOf(n) === k), 230 - i * 6, 340 + ((i * 7919) % 21_000), 3 + i * 9));
const club = group(shop, "山隅读书会 · 二群", [4, 5, 6, 0, 13, 12, ...range(7, 12), ...range(14, 66)], 86, 18_432, 0.1);
const swap = group(shop, "闲置图书转让（请勿发广告，违者移出，长期有效）", [6, 9, 10, 13, 12, 0, 1, ...range(20, 48)], 61, 9_207, 0.4);
const night = group(shop, "深夜闲聊", [12, 7, 8, 0, 15, 16], 33, 5_120, 2, { state: "GROUP_STATE_SILENCED" });
const fresh = group(shop, "新书《山中来信》共读", [0, 14, 17], 4, 214, 5);
group(shop, "临时群", [3], 2, 1, 40);
const field = group(notes, "Field recordings", [1, 2, 0, 3], 120, 2_310, 6);
attributes.set(club.conversationId, { topic: "reading", city: "杭州" });
members.get(night.conversationId)!.find((m) => m.user === p(15))!.silenceUntil = ago(-4);
members.get(swap.conversationId)!.find((m) => m.user === p(0))!.silenceUntil = ago(-1.2);

type Message = Partial<ReportedMessage> & { by: number; ago: number };
interface Kept { report: Report; opened: OpenedReport }
const reports: Kept[] = [];
let seq = 4100;
const states: Record<string, ReportState> = { open: "REPORT_STATE_OPEN", upheld: "REPORT_STATE_UPHELD", dismissed: "REPORT_STATE_DISMISSED" };
function report(at: Group | "direct", appId: string, kind: string, by: number | null, days: number, note: string, messages: Message[], settled?: Partial<Report>): Kept {
  const who = [...new Set(messages.map((m) => m.by))];
  const seqs = messages.map(() => String((seq += 17)));
  const direct = at === "direct";
  const r: Report = {
    reportId: id(), appId, conversationId: direct ? id() : at.conversationId, conversationType: direct ? "CONVERSATION_TYPE_DIRECT" : "CONVERSATION_TYPE_GROUP", groupName: direct ? "" : at.name,
    reporter: by === null ? null : p(by), reportedUsers: who.map((n) => ({ user: p(n), silenceUntil: null })), kind, seqs, state: states.open, createTime: ago(days), settleTime: null, settledBy: "", settleReason: "", recalledCount: 0, messagesAvailable: true, messagesExpireTime: null, ...settled,
  };
  if (r.settleTime) {
    const until = Date.parse(r.settleTime) + copies;
    r.messagesAvailable = until > start;
    r.messagesExpireTime = r.messagesAvailable ? new Date(until).toISOString() : null;
  }
  const kept: Kept = { report: r, opened: { note, messages: messages.map(({ by: n, ago: h, ...m }, i): ReportedMessage => ({ seq: seqs[i], messageId: id(), sender: p(n), kind: "MESSAGE_KIND_TEXT", text: "", attachment: null, attachmentUrl: "", thumbnailUrl: "", urlExpireTime: null, custom: null, mentions: [], mentionAll: false, createTime: ago(days, h), editTime: null, recalled: false, ...m })) } };
  reports.unshift(kept);
  return kept;
}
const image = (name: string): Partial<ReportedMessage> => ({ kind: "MESSAGE_KIND_IMAGE", attachment: { key: `img/${name}`, contentType: "image/png", size: "482133", name, width: 800, height: 600, durationMs: 0, caption: "" }, attachmentUrl: "/look-files/poster.svg", thumbnailUrl: "" });

// Settled ones, some of them so long ago that their copy is gone.
const reasons = ["确认为广告，已多次提醒", "属于正常讨论，没有问题", "人身攻击，按群规处理", "误报，已和举报人核实", "发布违禁商品信息"];
for (let i = 0; i < 34; i++) {
  const days = 150 - i * 4.1;
  const upheld = i % 3 !== 1;
  const by = [13, 12, 8, 15][i % 4];
  const kept = report([club, swap, night][i % 3], shop, kinds[(i * 5) % 7], i % 9 === 4 ? null : [6, 9, 16, 0, 10][i % 5], days, "", [{ by, ago: 1, text: "加微信领优惠" }], {
    state: upheld ? states.upheld : states.dismissed, settleTime: ago(days - 0.6), settledBy: i % 2 ? colleague : operator.userId, settleReason: reasons[i % 5], recalledCount: upheld ? 1 : 0,
  });
  if (upheld && i % 2) kept.report.reportedUsers![0].silenceUntil = ago(days - 7.6);
}
report(fresh, shop, "other", 14, 5.1, "书名写错了，会误导别人。", [{ by: 17, ago: 2, text: "这本就是《山中来信》的下册，直接买就行。" }]);
report(club, shop, "harassment", 6, 3.2, "他从上周开始就一直针对我，已经私下说过一次，没有用。", [
  { by: 12, ago: 3, text: "又是你，读不懂就别来装。" },
  { by: 12, ago: 2.9, text: "建议群主把这种人踢了，看着就烦。", editTime: ago(3.2, 2.8) },
  { by: 15, ago: 2.8, text: "+1，每次发言都是水。", recalled: true },
]);
report("direct", shop, "sexual", 8, 1.9, "", [{ by: 13, ago: 1, text: "加个好友，给你看点好东西" }]);
report(swap, shop, "spam", 9, 1.3, "已经在三个群里看到同样的广告了，扫码后要先付定金，怀疑是诈骗。", [
  { by: 13, ago: 5, text: "【正版清仓】全场图书 1 折起，数量有限，先到先得！\n扫下面的码加客服，付定金即可锁单。" },
  { by: 13, ago: 4.98, ...image("清仓海报.png") },
  { by: 13, ago: 4.9, kind: "MESSAGE_KIND_FILE", attachment: { key: "file/price", contentType: "application/pdf", size: "1893120", name: "内部价目表（请勿外传）.pdf", width: 0, height: 0, durationMs: 0, caption: "" }, attachmentUrl: "/look-files/poster.svg" },
  { by: 13, ago: 4.8, kind: "MESSAGE_KIND_CUSTOM", custom: { type: "contact_card", fallbackText: "[名片] 清仓客服 3 号" } },
]);
report(night, shop, "hate", 16, 0.4, "", [{ by: 15, ago: 0.5, text: "你们那个地方的人都这样，没救了。" }]);
report(club, shop, "spam", 0, 0.08, "", [{ by: 13, ago: 0.2, kind: "MESSAGE_KIND_AUDIO", attachment: { key: "audio/1", contentType: "audio/mp4", size: "68210", name: "语音.m4a", width: 0, height: 0, durationMs: 23_400, caption: "" }, attachmentUrl: "/look-files/poster.svg" }]);
report(field, notes, "off-topic", 2, 24, "", [{ by: 3, ago: 1, text: "Selling my old recorder, DM me." }], { state: states.dismissed, settleTime: ago(23), settledBy: colleague, settleReason: "Allowed on weekends" });

const audit: AuditEvent[] = [];
function record(appId: string, action: string, type: string, of: string, reason: string, attrs: Record<string, unknown>, time = now(), actorId = operator.userId) {
  audit.unshift({ id: `01a2b${String(audit.length).padStart(31, "0")}`, appId, time, actorId, action, resourceType: type, resourceId: of, reason, attributes: Object.fromEntries(Object.entries(attrs).map(([k, v]) => [k, String(v)])), clientIp: actorId === colleague ? "203.0.113.24" : "198.51.100.7" });
}
record(notes, "app.create", "app", notes, "", {}, ago(130), colleague);
record(shop, "app.update", "app", shop, "", { fields: "reports_enabled, report_kinds", enabled: true }, ago(126), colleague);
for (const { report: r } of [...reports].reverse()) {
  if (!r.settleTime) continue;
  const t = Date.parse(r.settleTime);
  record(r.appId, "report.open", "report", r.reportId, "", { messages: r.seqs!.length }, new Date(t - 240_000).toISOString(), r.settledBy);
  const silenced = r.reportedUsers!.filter((u) => u.silenceUntil);
  record(r.appId, "report.settle", "report", r.reportId, r.settleReason!, { conversation: r.conversationId, kind: r.kind, ...(r.recalledCount && { recalled: r.recalledCount }), ...(silenced.length && { silenced: silenced.map((u) => u.user.userId).join(" "), until: silenced[0].silenceUntil }), outcome: r.state === states.upheld ? "upheld" : "dismissed" }, r.settleTime, r.settledBy);
}
record(shop, "group.disband", "group", "7340032845123400113", "反复发布违禁商品，屡次警告无效", { name: "特价渠道 5 群", owner: uid(13), members: 212 }, ago(9), colleague);
record(shop, "filter.save", "filter", shop, "", { fields: "words", mode: "mask" }, ago(6), colleague);
record(shop, "member.silence", "group", swap.conversationId, "连续刷屏，先冷静几天", { user: uid(0), until: ago(-1.2) }, ago(1.8), colleague);
record(shop, "member.silence", "group", night.conversationId, "辱骂他人", { user: uid(15), until: ago(-4) }, ago(1.1));
record(shop, "group.silence", "group", night.conversationId, "争吵升级，先让大家停一停", { name: night.name }, ago(1));
audit.sort((a, b) => b.time.localeCompare(a.time));

// How lark serves each app: its rules, keys, push services and words.
interface Kit { settings: AppSettings; keys: AppKey[]; push: PushSettings; words: WordList }
let revision = 40;
const usual: AppRules = {
  restrictedDirectAccess: false, directReadReceipts: true, groupReadReceipts: false, groupAdditions: "GROUP_ADDITIONS_MEMBERS", membersCanMentionAll: false, maxGroupMembers: 1000, strictMentions: false, recallWindowSeconds: "120", editWindowSeconds: "86400", moderatorsRecall: true,
  reactions: { enabled: false, maxPerUser: 10, maxEmojis: 50 }, reportsEnabled: false, reportKinds: kinds, reportCopyRetentionSeconds: "7776000", hidePreviews: false, groupRates: { created: 10, added: 200 },
};
// What a lark says that could not read the rules, with none from before.
const none: AppRules = { groupAdditions: "GROUP_ADDITIONS_ADMINS", groupRates: { created: 0, added: 0 }, reactions: {}, recallWindowSeconds: "0", editWindowSeconds: "0", reportCopyRetentionSeconds: "0" };
const kit = (app: App, rules: Partial<AppRules>, more: Partial<Kit> = {}, hint = ""): Kit => ({
  settings: { app, revision: String(++revision), rules: { ...usual, ...rules }, wardKeyHint: hint, wardKeyProblem: "", createTime: ago(130), updateTime: ago(6) },
  keys: [], push: { enabled: false, revision: "0", settings: {}, secretHints: {}, problem: "", waiting: false, maxWaitSeconds: "0" }, words: { mode: "WORD_LIST_MODE_OFF", words: "", revision: "0", problem: "" }, ...more,
});
const key = (name: string, days: number, createdBy: string, hint: string): AppKey => ({ keyId: `01a2c${String(days).padStart(31, "0")}`, name, hint, createTime: ago(days), createdBy });
const wordText = "# 广告\n[ads]\n加微信\n优惠券\n一折起\n扫码领取\n刷单\tfraud\n先付定金\tfraud\n\n[abuse]\nidiot\nget lost\n滚出去\n\n[allow]\n优惠券使用说明\n";
const kits = new Map<string, Kit>([
  [shop, kit(apps[0], { reportsEnabled: true, groupReadReceipts: true, reactions: { enabled: true, maxPerUser: 10, maxEmojis: 50 }, editWindowSeconds: "900" }, {
    keys: [key("shop-api", 126, "import", "••••9fQ2"), key("support-desk", 31, colleague, "••••t7Lw")],
    push: { enabled: true, revision: String(++revision), settings: { "apns.team_id": "ABCDE12345", "apns.key_id": "XYZ9876543", "apns.topic": "com.example.shop", "fcm.channel": "messages", "apns.development": "false" }, secretHints: { "apns.key": "••••", "fcm.credentials": "••••" }, problem: "", updateTime: ago(20), waiting: false, maxWaitSeconds: "0" },
    words: { mode: "WORD_LIST_MODE_MASK", words: wordText, revision: String(++revision), problem: "", updateTime: ago(6) },
  }, "••••8d1c")],
  [notes, kit(apps[1], { restrictedDirectAccess: true, groupAdditions: "GROUP_ADDITIONS_BACKEND", recallWindowSeconds: "0", reportKinds: ["spam", "off-topic"], groupRates: { created: 0, added: 50 }, hidePreviews: true }, { keys: [key("notes-server", 120, operator.userId, "••••Ab3x")] })],
  [harbor, kit(apps[2], { reportKinds: ["spam", "other"] })],
  [lab, { ...kit(apps[3], {}), settings: { app: apps[3], revision: String(++revision), rules: none, wardKeyHint: "••••k2Pz", wardKeyProblem: "", createTime: ago(41), updateTime: ago(2) } }],
]);
const added = new Set<string>();
const raced = new Set<string>();
const sealed = "The secrets cannot be opened with the keys of [secrets] in lark's configuration. Enter them again.";
const wrongField = (field: string, message: string) => new Refused(400, "LARK_INVALID_ARGUMENT", `${field}: ${message}`);

// broken is the first app where what is stored cannot be used: the rules from
// before go on, and notifications wait.
const brokenKit = (k: Kit): Kit => ({
  ...k,
  settings: { ...k.settings, app: { ...k.settings.app, problem: "The stored settings cannot be read. Save them again.", stopped: false } },
  push: { ...k.push, problem: sealed, waiting: true, maxWaitSeconds: "3600" },
  words: { ...k.words, words: `${k.words.words}[fraud\n`, problem: "The stored settings cannot be read. Save them again." },
});

// race is somebody else who was faster, once for each thing of an app.
function race(state: string, app: string, what: string, change: () => void) {
  if (state !== "raced" || raced.has(app + what)) return;
  raced.add(app + what);
  change();
}

const checkRevision = (now: string | undefined, given: unknown) => {
  if (String(given ?? 0) !== now) throw new Refused(409, "LARK_SETTINGS_CHANGED", "The settings were changed meanwhile. Read them again.");
};

function onSettings(method: string, app: string, rest: string, body: Record<string, unknown>, state: string): object | undefined {
  const real = kits.get(app)!;
  const k = state === "broken" && app === shop ? brokenKit(real) : real;
  const bump = () => String(++revision);
  if (rest === "") {
    if (method === "GET") return k.settings;
    if (method === "DELETE") {
      if (groups.some((g) => g.appId === app)) throw new Refused(400, "LARK_APP_IN_USE", "The app has conversations, reports or records of its users here. Turn it off instead.");
      apps.splice(apps.findIndex((a) => a.appId === app), 1);
      kits.delete(app);
      record(app, "app.delete", "app", app, "", {});
      return {};
    }
    race(state, app, "rules", () => Object.assign(real.settings, { revision: bump(), rules: { ...real.settings.rules, strictMentions: true } }));
    checkRevision(real.settings.revision, body.revision);
    const rules = body.rules as AppRules;
    if (!(Number(rules.maxGroupMembers) >= 2)) throw wrongField("max_group_members", "must be 2 to 100000");
    if (!(Number(rules.reportCopyRetentionSeconds) >= 1)) throw wrongField("report_copy_retention_seconds", "must be whole seconds, 1 or more, up to 10 years");
    Object.assign(real.settings.app, { enabled: !!body.enabled, reports: !!body.enabled && !!rules.reportsEnabled, reportKinds: rules.reportKinds, problem: "", stopped: false });
    Object.assign(real.settings, { rules, revision: bump(), updateTime: now() });
    record(app, "app.update", "app", app, "", { enabled: !!body.enabled });
    return real.settings;
  }
  if (rest === ":setWardKey") {
    const given = String(body.key ?? "").trim();
    if (given && !/^[sr]k_/.test(given)) throw wrongField("key", "must be one of the app's secret keys at ward, which start with rk_ or sk_");
    if (given.endsWith("_other")) throw wrongField("key", "is not one that ward takes as a secret key of the app");
    Object.assign(real.settings, { wardKeyHint: given && `••••${given.length < 16 ? "" : given.slice(-4)}`, wardKeyProblem: "", revision: bump(), updateTime: now() });
    record(app, "app.ward_key", "app", app, "", { set: !!given });
    return real.settings;
  }
  if (rest === "/keys") {
    if (method === "GET") return { keys: k.keys };
    const made: AppKey = { keyId: `01a2d${String(++revision).padStart(31, "0")}`, name: String(body.name).trim(), hint: "••••L00k", createTime: now(), createdBy: operator.userId };
    real.keys.push(made);
    record(app, "key.create", "key", made.keyId, "", { name: made.name });
    return { key: made, secret: "lark_look_5hVq2mXw8RtY3nKc7bJd9sGf4pZa6L00k" };
  }
  if (rest.startsWith("/keys/")) {
    const at = real.keys.findIndex((x) => x.keyId === rest.slice(6));
    if (at < 0) throw new Refused(404, "LARK_KEY_NOT_FOUND", "The app has no such key.");
    const [gone] = real.keys.splice(at, 1);
    record(app, "key.revoke", "key", gone.keyId, "", { name: gone.name });
    return {};
  }
  if (rest === "/push") {
    if (method === "GET") return k.push;
    if (method === "DELETE") {
      real.push = { enabled: false, revision: "0", settings: {}, secretHints: {}, problem: "", waiting: false, maxWaitSeconds: "0" };
      record(app, "push.delete", "push", app, "", {});
      return {};
    }
    race(state, app, "push", () => { real.push.revision = bump(); });
    checkRevision(real.push.revision, body.revision);
    const plain = (body.settings ?? {}) as Record<string, string>;
    const secrets = (body.secrets ?? {}) as Record<string, string>;
    const keep = (body.keepSecrets ?? []) as string[];
    if (k.push.problem && keep.length) throw wrongField(keep[0], "The stored secrets cannot be opened any more. Enter them again.");
    for (const [name, v] of Object.entries(plain)) if (/\.(endpoint|token_url)$/.test(name) && /\/\/(10\.|localhost)/.test(v)) throw new Refused(400, "LARK_INTERNAL_ADDRESS", `${name}: is an address in an internal network, which lark does not call unless push.allow_networks in its configuration lists it`);
    if (secrets["fcm.credentials"] && !plain["fcm.project_id"] && !JSON.parse(secrets["fcm.credentials"]).project_id) throw wrongField("fcm.project_id", "is required");
    real.push = { ...real.push, enabled: !!body.enabled, revision: bump(), settings: plain, secretHints: { ...Object.fromEntries(keep.map((name) => [name, real.push.secretHints?.[name] ?? "••••"])), ...Object.fromEntries(Object.keys(secrets).map((name) => [name, "••••"])) }, updateTime: now() };
    record(app, "push.save", "push", app, "", { fields: [...Object.keys(plain), ...Object.keys(secrets)].join(", "), enabled: !!body.enabled });
    return real.push;
  }
  if (rest === "/wordList") {
    if (method === "GET") return k.words;
    race(state, app, "words", () => Object.assign(real.words, { revision: bump(), words: `${real.words.words}代写\n` }));
    checkRevision(real.words.revision, body.revision);
    const words = String(body.words ?? "");
    const lines = words.split("\n");
    const open = lines.findIndex((l) => l.trim().startsWith("[") && !l.trim().endsWith("]"));
    if (open >= 0) throw wrongField("words", `syntax error: line ${open + 1}: section header without ]`);
    const signs = lines.map((l) => l.split("\t")[0].trim()).find((l) => l && !/^[#[]/.test(l) && !/[\p{L}\p{N}]/u.test(l));
    if (signs) throw wrongField("words", `word is empty after normalization: ${JSON.stringify(signs)}`);
    Object.assign(real.words, { mode: body.mode, words, revision: bump(), problem: "", updateTime: now() });
    record(app, "filter.save", "filter", app, "", { fields: "words", mode: String(body.mode).slice(15).toLowerCase() });
    return real.words;
  }
  return undefined;
}

function addApp(id: string): object {
  if (/[\s/]/.test(id)) throw wrongField("app_id", "must be the app's ID at ward, without slashes or spaces");
  if (kits.has(id)) throw new Refused(409, "LARK_APP_EXISTS", "lark serves the app already.");
  if (id !== spare) throw wrongField("app_id", "is of no app that ward has");
  const app: App = { appId: id, name: "Reading Club", reports: false, reportKinds: kinds, iconUrl: "", enabled: true, stopped: false, problem: "" };
  apps.push(app);
  added.add(id);
  kits.set(id, kit(app, {}));
  record(id, "app.create", "app", id, "", {});
  return kits.get(id)!.settings;
}

const days = (app: string) => Array.from({ length: 30 }, (_, i) => {
  const d = new Date(start - (29 - i) * 86_400_000);
  const weekend = [0, 6].includes(d.getUTCDay()) ? 1.5 : 1;
  return { day: d.toISOString().slice(0, 10), count: String(Math.round((app === shop ? 2600 : app === notes ? 90 : 0) * weekend * (0.8 + ((i * 37) % 23) / 50) * (i === 29 ? 0.42 : 1))) };
});
const n = (value: number) => ({ value, more: false });

class Refused {
  constructor(readonly status: number, readonly reason: string, readonly detail: string) {}
}
const refusal = (reason: string, detail: string) => ({ title: "Refused", detail, details: [{ "@type": "type.googleapis.com/google.rpc.ErrorInfo", reason, domain: "lark.luminyra.dev" }] });

const silencedNow = (m: { silenceUntil?: string | null }) => !!m.silenceUntil && Date.parse(m.silenceUntil) > Date.now();
const shown = (m: GroupMember): GroupMember => ({ ...m, silenceUntil: silencedNow(m) ? m.silenceUntil : null });

function page<T>(q: URLSearchParams, name: string, list: T[]) {
  const size = Number(q.get("pageSize") || 50), skip = Number(q.get("pageToken") || 0);
  return { [name]: list.slice(skip, skip + size), nextPageToken: list.length > skip + size ? String(skip + size) : "" };
}

function answer(method: string, path: string, q: URLSearchParams, body: Record<string, unknown>, state: string, base: string): object {
  if (path === "audit") {
    const [since, until] = ["since", "until"].map((k) => Date.parse(q.get(k) ?? ""));
    const is = (k: string, v: string) => !q.get(k) || q.get(k) === v;
    return page(q, "events", audit.filter((e) => is("appId", e.appId) && is("actorId", e.actorId) && is("action", e.action) && is("resourceType", e.resourceType) && is("resourceId", e.resourceId) && !(Date.parse(e.time) < since) && !(Date.parse(e.time) >= until)));
  }
  if (path === "apps" && method === "POST") return addApp(String(body.appId));
  const [, app, tail = ""] = /^apps\/([^/:]+)(.*)$/.exec(path) ?? [];
  if (!app || !apps.some((a) => a.appId === app)) throw new Refused(404, "LARK_APP_NOT_FOUND", "lark serves no such app.");
  const settings = onSettings(method, app, tail, body, state);
  if (settings) return settings;
  const rest = tail.slice(1);
  const mine = reports.filter((k) => k.report.appId === app && (state !== "calm" || k.report.state !== states.open));
  const against = (user: string) => mine.filter((k) => k.report.reportedUsers!.some((u) => u.user.userId === user));
  if (rest === "overview") {
    const o: Overview = { groups: n(groups.filter((g) => g.appId === app).length), openReports: n(mine.filter((k) => k.report.state === states.open).length), messages: days(app), messagesCountedUntil: new Date(Date.now() - 80_000).toISOString() };
    return state === "counting" ? { ...o, messages: o.messages.map((d) => ({ ...d, count: "0" })), messagesCountedUntil: null } : o;
  }
  if (rest === "reports") {
    const found = mine.map((k) => k.report).filter((r) => (!q.get("state") || r.state === q.get("state")) && (!q.get("kind") || r.kind === q.get("kind")) && (!q.get("reporterId") || r.reporter?.userId === q.get("reporterId")) && (!q.get("reportedUserId") || r.reportedUsers!.some((u) => u.user.userId === q.get("reportedUserId"))) && (!q.get("conversationId") || r.conversationId === q.get("conversationId")));
    found.sort((a, b) => b.createTime.localeCompare(a.createTime));
    return page(q, "reports", q.get("order") === "REPORT_ORDER_OLDEST_FIRST" ? found.reverse() : found);
  }
  const [, of, seqOf, act] = /^reports\/(\d+)(?:\/messages\/(\d+))?(?::(\w+))?$/.exec(rest) ?? [];
  if (of) {
    const kept = reports.find((k) => k.report.appId === app && k.report.reportId === of);
    if (!kept) throw new Refused(404, "LARK_REPORT_NOT_FOUND", "No such report.");
    return onReport(app, kept, act, seqOf, body, state, base);
  }
  if (rest === "groups") {
    const name = (q.get("namePrefix") ?? "").toLowerCase();
    return page(q, "groups", groups.filter((g) => g.appId === app && g.name.toLowerCase().startsWith(name) && (!q.get("ownerId") || g.owner?.userId === q.get("ownerId")) && (!q.get("state") || g.state === q.get("state")) && (!q.get("memberId") || members.get(g.conversationId)!.some((m) => m.user.userId === q.get("memberId")))));
  }
  const [, at, under] = /^groups\/(\d+)(.*)$/.exec(rest) ?? [];
  if (at) {
    const g = groups.find((x) => x.appId === app && x.conversationId === at);
    if (!g) throw new Refused(404, "LARK_CONVERSATION_NOT_FOUND", "No such conversation.");
    return method === "GET" && under === "/members" ? page(q, "members", members.get(at)!.map(shown)) : onGroup(app, g, under, body, mine);
  }
  const [, user, more] = /^users\/([^/]+)(\/groups)?$/.exec(rest) ?? [];
  if (user) {
    const standing = groups.filter((g) => g.appId === app).flatMap((g) => members.get(g.conversationId)!.filter((m) => m.user.userId === user).map((m) => ({ group: g, role: m.role, joinTime: m.joinTime, silenceUntil: shown(m).silenceUntil })));
    if (more) return page(q, "groups", standing);
    const u: User = {
      user: everyone.find((x) => x.userId === user) ?? { userId: user, name: "" }, groups: n(standing.length), directConversations: n(standing.length ? 7 : 0),
      silences: standing.filter(silencedNow).map((s) => ({ conversationId: s.group.conversationId, groupName: s.group.name, until: s.silenceUntil! })),
      reportsAgainst: n(against(user).length), openReportsAgainst: n(against(user).filter((k) => k.report.state === states.open).length), reportsMade: n(mine.filter((k) => k.report.reporter?.userId === user).length),
    };
    return u;
  }
  throw new Refused(404, "", "not found");
}

const needsReason = (body: Record<string, unknown>) => {
  const reason = String(body.reason ?? "").trim();
  if (!reason) throw new Refused(400, "LARK_INVALID_ARGUMENT", "reason must say why");
  return reason;
};

function onReport(app: string, { report: r, opened }: Kept, act: string | undefined, seqOf: string | undefined, body: Record<string, unknown>, state: string, base: string): object {
  if (!act) return r;
  if (act === "openMessages") {
    if (!r.messagesAvailable) throw new Refused(400, "LARK_REPORT_EXPIRED", "The messages of the report were deleted.");
    record(app, "report.open", "report", r.reportId, "", { messages: r.seqs!.length });
    const there = (u: string | undefined) => (u ? `${base}${u}` : "");
    return { ...opened, messages: opened.messages!.map((m) => ({ ...m, attachmentUrl: there(m.attachmentUrl), thumbnailUrl: there(m.thumbnailUrl), urlExpireTime: m.attachment ? new Date(Date.now() + 900_000).toISOString() : null })) };
  }
  const reason = needsReason(body);
  if (act === "recall") {
    const m = opened.messages!.find((x) => x.seq === seqOf);
    if (!m) throw new Refused(404, "LARK_MESSAGE_NOT_FOUND", "No such message.");
    if (m.recalled) throw new Refused(400, "LARK_NOT_RECALLABLE", "This message cannot be recalled.");
    m.recalled = true;
    r.recalledCount!++;
    record(app, "message.recall", "report", r.reportId, reason, { conversation: r.conversationId, seq: seqOf });
    return r;
  }
  const close = (what: ReportState, why: string, by: string) => Object.assign(r, { state: what, settleTime: now(), settledBy: by, settleReason: why, messagesExpireTime: new Date(Date.now() + copies).toISOString() });
  if (state === "taken" && r.state === states.open) close(states.dismissed, "已经和双方沟通过，不需要处理", colleague);
  if (r.state !== states.open) throw new Refused(400, "LARK_REPORT_SETTLED", "The report is settled already.");
  const ids = (body.silenceUserIds ?? []) as string[];
  const targets = ids.map((u) => members.get(r.conversationId)?.find((m) => m.user.userId === u));
  if (targets.some((m) => !m)) throw new Refused(404, "LARK_MEMBER_NOT_FOUND", "No such member in the group.");
  const attrs: Record<string, unknown> = { conversation: r.conversationId, kind: r.kind };
  if (body.recall) {
    const left = opened.messages!.filter((m) => !m.recalled);
    for (const m of left) m.recalled = true;
    r.recalledCount! += left.length;
    attrs.recalled = left.length;
  }
  if (ids.length) {
    for (const m of targets) m!.silenceUntil = String(body.silenceUntil);
    for (const u of r.reportedUsers!) if (ids.includes(u.user.userId)) u.silenceUntil = String(body.silenceUntil);
    Object.assign(attrs, { silenced: ids.join(" "), until: body.silenceUntil });
  }
  close(body.dismiss ? states.dismissed : states.upheld, reason, operator.userId);
  record(app, "report.settle", "report", r.reportId, reason, { ...attrs, outcome: body.dismiss ? "dismissed" : "upheld" });
  return r;
}

function onGroup(app: string, g: Group, under: string, body: Record<string, unknown>, mine: Kept[]): object {
  const all = members.get(g.conversationId)!;
  const detail = () => ({ group: g, avatarKey: g === club ? "avatars/7f3a/club.webp" : "", attributes: attributes.get(g.conversationId) ?? {}, silencedCount: all.filter(silencedNow).length, openReports: n(mine.filter((k) => k.report.conversationId === g.conversationId && k.report.state === states.open).length) });
  if (!under) return detail();
  const reason = needsReason(body);
  if (under === ":setSilence") {
    g.state = body.silenceAll ? "GROUP_STATE_SILENCED" : "GROUP_STATE_OPEN";
    record(app, body.silenceAll ? "group.silence" : "group.unsilence", "group", g.conversationId, reason, { name: g.name });
    return detail();
  }
  if (under === ":disband") {
    groups.splice(groups.indexOf(g), 1);
    record(app, "group.disband", "group", g.conversationId, reason, { name: g.name, owner: g.owner?.userId ?? "", members: g.memberCount });
    return {};
  }
  const [, user, act] = /^\/members\/([^/:]+):(\w+)$/.exec(under) ?? [];
  const m = all.find((x) => x.user.userId === user);
  if (!m) throw new Refused(404, "LARK_MEMBER_NOT_FOUND", "No such member in the group.");
  if (act === "silence") {
    m.silenceUntil = body.clear ? null : String(body.until);
    record(app, body.clear ? "member.unsilence" : "member.silence", "group", g.conversationId, reason, { user, ...(body.until ? { until: body.until } : {}) });
    return shown(m);
  }
  if (all.length < 2) throw new Refused(400, "LARK_LAST_MEMBER", "The last member cannot be removed.");
  all.splice(all.indexOf(m), 1);
  g.memberCount--;
  if (m.role === "ROLE_OWNER") {
    const heir = all.find((x) => x.role === "ROLE_ADMIN") ?? all[0];
    heir.role = "ROLE_OWNER";
    g.owner = heir.user;
  }
  record(app, "member.remove", "group", g.conversationId, reason, { user });
  return {};
}

// empty is what a lark that has just started answers.
function empty(v: object): object {
  if ("openReports" in v && "messages" in v) return { ...v, groups: n(0), openReports: n(0), messages: (v as Overview).messages.map((d) => ({ ...d, count: "0" })) };
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) && k !== "reportedUsers" && k !== "seqs" ? [] : k === "nextPageToken" ? "" : x]));
}

const b64 = (v: object) => Buffer.from(JSON.stringify(v)).toString("base64url");

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};

const poster = `<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600" viewBox="0 0 800 600"><rect width="800" height="600" fill="#b91c1c"/><rect x="40" y="40" width="720" height="520" fill="none" stroke="#fde68a" stroke-width="6"/><g fill="#fde68a" text-anchor="middle" font-family="sans-serif"><text x="400" y="190" font-size="92" font-weight="700">清仓 1 折起</text><text x="400" y="260" font-size="34">仅此一天 · 付定金锁单</text></g><rect x="300" y="310" width="200" height="200" fill="#fff"/><path d="M320 330h50v50h-50zM430 330h50v50h-50zM320 440h50v50h-50zM390 340h20v20h-20zM390 390h30v20h-30zM430 410h20v30h-20zM400 440h20v50h-20zM450 460h30v30h-30z" fill="#111"/></svg>`;

// api is lark's console API alone, and the files of its storage. A state other
// than the usual is in the address, as /look-error/v1/admin/audit. bridge's
// preview has it too.
export const api: Connect.NextHandleFunction = async (req, res, next) => {
  const url = new URL(req.url ?? "/", "http://look");
  if (url.pathname === "/look-files/poster.svg") return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(poster);
  const [, state = "", rest] = /^(?:\/look-(\w+))?\/v1\/admin\/(.*)$/.exec(url.pathname) ?? [];
  if (!rest) return next();
  let sent = "";
  if (req.method !== "GET") for await (const chunk of req) sent += chunk;
  if (state === "denied") return json(res, refusal("LARK_FORBIDDEN", "You need one of the console's roles, which ward gives."), 403);
  const may = { admin: !["viewer", "settings"].includes(state), settings: !["viewer", "admin"].includes(state) };
  if (rest === "operator") return json(res, { ...operator, ...may });
  if (rest === "apps" && req.method === "GET") return json(res, { apps: state === "fresh" ? apps.filter((a) => added.has(a.appId)) : apps });
  if (state === "slow") return;
  if (state === "error") return json(res, { title: "Internal Server Error", detail: "internal error" }, 500);
  const aboutSettings = /^apps(\/[^/]+(:setWardKey|\/(keys.*|push|wordList))?)?$/.test(rest);
  if (req.method !== "GET" && !(aboutSettings ? may.settings : may.admin)) return json(res, refusal("LARK_FORBIDDEN", "You may only look."), 403);
  // Where this is asked from: bridge's preview has it under /api/lark.
  const base = (req.originalUrl ?? "").replace(/(\/look-\w+)?\/v1\/admin\/.*$/, "");
  try {
    const found = answer(req.method ?? "GET", decodeURIComponent(rest), url.searchParams, sent ? JSON.parse(sent) : {}, state, base);
    json(res, state === "empty" ? empty(found) : found);
  } catch (e) {
    if (!(e instanceof Refused)) throw e;
    json(res, refusal(e.reason, e.detail), e.status);
  }
};

export function mock(): Plugin {
  const handle: Connect.NextHandleFunction = async (req, res, next) => {
    const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/oauth2/apps") return json(res, wardApps(url));
    if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(wardIcon);
    if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
    if (url.pathname === "/config.json") return json(res, { issuer: url.origin, client_id: "look", server: picked ? `/look-${picked}/` : "/" });
    // A ward that lets everyone in at once: the nonce comes back in the code.
    const there = (to: string) => `${url.origin}/oauth2/${to}`;
    if (url.pathname === "/.well-known/openid-configuration") return json(res, { issuer: url.origin, authorization_endpoint: there("authorize"), token_endpoint: there("token"), end_session_endpoint: there("logout") });
    if (url.pathname === "/oauth2/token") {
      let form = "";
      for await (const chunk of req) form += chunk;
      const nonce = Buffer.from(new URLSearchParams(form).get("code") ?? "", "base64url").toString();
      return json(res, { access_token: "look", token_type: "Bearer", expires_in: 86_400, id_token: `${b64({ alg: "none" })}.${b64({ iss: url.origin, aud: "look", nonce, sub: "look", exp: Math.floor(Date.now() / 1000) + 86_400 })}.` });
    }
    if (url.pathname.startsWith("/oauth2/")) {
      const to = new URL(url.searchParams.get("redirect_uri") ?? "/", url.origin);
      if (url.searchParams.has("nonce")) to.searchParams.set("code", Buffer.from(url.searchParams.get("nonce")!).toString("base64url"));
      to.searchParams.set("state", url.searchParams.get("state") ?? "");
      return void res.writeHead(302, { Location: to.href }).end();
    }
    return api(req, res, next);
  };
  return {
    name: "lark-mock",
    configureServer: (server) => void server.middlewares.use(handle),
    configurePreviewServer: (server) => void server.middlewares.use(handle),
  };
}
