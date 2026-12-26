import type { Connection } from "@luminyra/console/embed";
import { shareLook } from "@luminyra/console/lib/look";
import { serverURL } from "@luminyra/console/lib/server";
import { SessionOver, type WardProvider } from "@luminyra/console/lib/ward";

import { problem } from "./problem";
import { i18n } from "./text";
import { ward } from "./ward";

// ApiError is a refusal of lark; reason is its LARK_ code, when it has one,
// and detail lark's own words, in English, where message is the console's.
// A status of 0 is a request that got no answer.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly reason = "",
    readonly detail = "",
  ) {
    super(message);
  }
}

// ConsoleConfig is config.json, beside index.html: the ward to sign in at,
// the app that operators sign in to (lark's console.app), and where lark's
// HTTP API is. The server is resolved against the console's own address, so
// "/" is its own origin, as behind one reverse proxy.
export interface ConsoleConfig extends WardProvider {
  server: string;
}

let settings: ConsoleConfig = { issuer: "", client_id: "", server: "" };
let bearer = ward.bearer;

// settled is the configuration in force.
export const settled = () => settings;

// connect takes the place of config.json and of signing in at ward, in a page
// that this console is embedded in.
export function connect(to: Connection) {
  settings = { ...to.ward, server: to.server };
  bearer = to.bearer;
}

export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("config.json", document.baseURI), { cache: "no-store" });
  // A host that answers every path with index.html, as single-page hosts
  // and the dev server do, has no config.json either.
  const json = res.headers.get("content-type")?.includes("json") ?? false;
  if (!res.ok && res.status !== 404) throw new ApiError(res.status, res.statusText);
  const cfg: Partial<ConsoleConfig & { look_domain: string }> = res.ok && json ? await res.json() : {};
  shareLook(cfg.look_domain);
  if (!cfg.issuer || !cfg.client_id || !cfg.server) throw new Error(i18n.t("login.unconfigured"));
  settings = { issuer: cfg.issuer, client_id: cfg.client_id, server: serverURL(cfg.server, window.location.href).href };
  return settings;
}

export type Query = Record<string, string | number | undefined>;

// request calls lark's console API as the signed-in operator.
async function request<T>(method: string, path: string, { body, query }: { body?: unknown; query?: Query } = {}): Promise<T> {
  let token: string;
  try {
    token = await bearer();
  } catch (e) {
    throw e instanceof SessionOver ? new ApiError(401, e.message) : e;
  }
  const url = new URL(`v1/admin/${path}`, settings.server);
  for (const [k, v] of Object.entries(query ?? {})) if (v !== undefined && v !== "") url.searchParams.set(k, String(v));
  const headers: Record<string, string> = { Authorization: `Bearer ${token}` };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  let text: string;
  try {
    res = await fetch(url, { method, headers, credentials: "omit", cache: "no-store", body: body === undefined ? undefined : JSON.stringify(body) });
    text = await res.text();
  } catch (e) {
    throw new ApiError(0, i18n.t("errors.unreachable"), "", String(e));
  }
  if (!res.ok) {
    const { message, reason } = problem(text);
    const detail = message || res.statusText || String(res.status);
    throw new ApiError(res.status, explain(res.status, reason, detail), reason, detail);
  }
  return (text ? JSON.parse(text) : {}) as T;
}

// explain words a refusal in the console's language: by its reason, or by its
// status, which says less; in English, lark's own words then say more.
function explain(status: number, reason: string, detail: string): string {
  if (reason && i18n.exists(`errors.${reason}`)) return i18n.t(`errors.${reason}` as "errors.LARK_FORBIDDEN");
  if (status >= 500) return i18n.t("errors.server");
  if (!i18n.language?.startsWith("zh")) return detail;
  return i18n.t(status === 429 ? "errors.busy" : status === 401 ? "errors.expired" : "errors.request");
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, { query }),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, { body }),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, { body }),
  del: <T>(path: string) => request<T>("DELETE", path),
};

export const enc = encodeURIComponent;

// The paths of what an app has.
export const appPath = (app: string, rest = "") => `apps/${enc(app)}${rest}`;
export const reportPath = (app: string, report: string, rest = "") => appPath(app, `/reports/${enc(report)}${rest}`);
export const groupPath = (app: string, group: string, rest = "") => appPath(app, `/groups/${enc(group)}${rest}`);
export const memberPath = (app: string, group: string, user: string, rest = "") => groupPath(app, group, `/members/${enc(user)}${rest}`);
export const userPath = (app: string, user: string, rest = "") => appPath(app, `/users/${enc(user)}${rest}`);

// me is who signed in, what they may do and the apps that lark serves.
export async function me(): Promise<Me> {
  const [who, { apps }] = await Promise.all([api.get<Omit<Me, "apps">>("operator"), api.get<{ apps?: App[] }>("apps")]);
  return { ...who, apps: apps ?? [] };
}

// --- shapes of lark's console API, as api/proto/lark/admin/v1 defines them.
// protojson writes 64-bit numbers as strings, and the IDs of conversations and
// reports are too long for a number of JavaScript: they stay strings. What is
// not set is null, or left out by a lark that leaves out what is empty. ---

type Maybe<T> = T | null | undefined;

export interface Me {
  userId: string;
  name?: string;
  // admin may act on groups, members and reports, and open the messages of
  // reports.
  admin?: boolean;
  // settings may change the apps and their settings. Neither of the two
  // includes the other.
  settings?: boolean;
  // apps are those of when they signed in; useApps has them as they are now.
  apps: App[];
}

export interface App {
  appId: string;
  name: string;
  iconUrl?: string;
  // An app that is turned off refuses its users; what there is of it stays.
  enabled?: boolean;
  // problem is why its settings cannot be used as they are stored. lark goes on
  // with those from before, or, when it is stopped, does not serve the app.
  problem?: string;
  stopped?: boolean;
  reports?: boolean;
  reportKinds?: string[];
}

// AppSettings is how lark serves an app. Give the revision back with a change.
export interface AppSettings {
  app: App;
  revision?: string;
  rules?: Maybe<AppRules>;
  wardKeyHint?: string;
  wardKeyProblem?: string;
  createTime?: Maybe<string>;
  updateTime?: Maybe<string>;
}

export type GroupAdditions = "GROUP_ADDITIONS_MEMBERS" | "GROUP_ADDITIONS_ADMINS" | "GROUP_ADDITIONS_BACKEND";

// AppRules are all that operators decide for an app: a change sends every one,
// as what is left out is turned off.
export interface AppRules {
  restrictedDirectAccess?: boolean;
  directReadReceipts?: boolean;
  groupReadReceipts?: boolean;
  groupAdditions?: GroupAdditions;
  membersCanMentionAll?: boolean;
  maxGroupMembers?: number;
  strictMentions?: boolean;
  // Zero is always.
  recallWindowSeconds?: string;
  editWindowSeconds?: string;
  moderatorsRecall?: boolean;
  reactions?: Maybe<{ enabled?: boolean; maxPerUser?: number; maxEmojis?: number }>;
  reportsEnabled?: boolean;
  reportKinds?: string[];
  reportCopyRetentionSeconds?: string;
  hidePreviews?: boolean;
  // What one user does in ten minutes; zero is no limit.
  groupRates?: Maybe<{ created?: number; added?: number }>;
}

export interface AppKey {
  keyId: string;
  name: string;
  hint: string;
  createTime?: string;
  // The operator who made it, or import.
  createdBy?: string;
}

// PushSettings names a setting by its service and itself, such as apns.topic.
export interface PushSettings {
  enabled?: boolean;
  // Zero when push is not set up.
  revision?: string;
  settings?: Record<string, string>;
  secretHints?: Record<string, string>;
  problem?: string;
  updateTime?: Maybe<string>;
  // waiting says that the app's notifications wait for the problem to be
  // repaired, each for maxWaitSeconds after its message at most.
  waiting?: boolean;
  maxWaitSeconds?: string;
}

export type WordListMode = "WORD_LIST_MODE_OFF" | "WORD_LIST_MODE_MASK" | "WORD_LIST_MODE_REJECT";

export interface WordList {
  mode?: WordListMode | "WORD_LIST_MODE_UNSPECIFIED";
  words?: string;
  // Zero when none was ever saved.
  revision?: string;
  problem?: string;
  updateTime?: Maybe<string>;
}

export interface Person {
  userId: string;
  name?: string;
}

// Count is a number that is counted only so far: more says that there are
// more than value.
export interface Count {
  value: number;
  more?: boolean;
}

export interface Overview {
  groups: Count;
  openReports: Count;
  messages: DayCount[];
  messagesCountedUntil?: Maybe<string>;
}

export interface DayCount {
  day: string;
  count: string;
}

export type GroupState = "GROUP_STATE_OPEN" | "GROUP_STATE_SILENCED";

export interface Group {
  conversationId: string;
  appId: string;
  name: string;
  owner?: Maybe<Person>;
  memberCount: number;
  messageCount: string;
  state: GroupState;
  createTime: string;
  updateTime: string;
}

export interface GroupDetail {
  group: Group;
  avatarKey?: string;
  attributes?: Record<string, string>;
  silencedCount?: number;
  openReports?: Maybe<Count>;
}

export type Role = "ROLE_OWNER" | "ROLE_ADMIN" | "ROLE_MEMBER";

export interface GroupMember {
  user: Person;
  role: Role;
  joinTime: string;
  silenceUntil?: Maybe<string>;
}

export type ReportState = "REPORT_STATE_OPEN" | "REPORT_STATE_DISMISSED" | "REPORT_STATE_UPHELD";

export interface Report {
  reportId: string;
  appId: string;
  conversationId: string;
  conversationType: "CONVERSATION_TYPE_DIRECT" | "CONVERSATION_TYPE_GROUP";
  groupName?: string;
  reporter?: Maybe<Person>;
  reportedUsers?: { user: Person; silenceUntil?: Maybe<string> }[];
  kind: string;
  seqs?: string[];
  state: ReportState;
  createTime: string;
  settleTime?: Maybe<string>;
  settledBy?: string;
  settleReason?: string;
  recalledCount?: number;
  messagesAvailable?: boolean;
  messagesExpireTime?: Maybe<string>;
}

export interface OpenedReport {
  note?: string;
  messages?: ReportedMessage[];
}

export interface Attachment {
  key: string;
  contentType?: string;
  size?: string;
  name?: string;
  width?: number;
  height?: number;
  durationMs?: number;
  caption?: string;
}

export interface ReportedMessage {
  seq: string;
  messageId: string;
  sender?: Maybe<Person>;
  kind: string;
  text?: string;
  attachment?: Maybe<Attachment>;
  attachmentUrl?: string;
  thumbnailUrl?: string;
  urlExpireTime?: Maybe<string>;
  custom?: Maybe<{ type?: string; fallbackText?: string }>;
  mentions?: string[];
  mentionAll?: boolean;
  createTime: string;
  editTime?: Maybe<string>;
  recalled?: boolean;
}

export interface User {
  user: Person;
  groups: Count;
  directConversations: Count;
  silences?: { conversationId: string; groupName: string; until: string }[];
  reportsAgainst: Count;
  openReportsAgainst: Count;
  reportsMade: Count;
}

export interface UserGroup {
  group: Group;
  role: Role;
  joinTime: string;
  silenceUntil?: Maybe<string>;
}

export interface AuditEvent {
  id: string;
  appId: string;
  time: string;
  actorId: string;
  action: string;
  resourceType: string;
  resourceId: string;
  reason?: string;
  attributes?: Record<string, string>;
  clientIp?: string;
}
