import type { PushSettings } from "./api.ts";

// How the push services of an app are filled in: what each needs, how what lark
// answers becomes a draft, and how a draft becomes what lark takes. lark checks
// a save itself; what is wrong here is only what can be said beside a field
// before asking.

export const services = ["apns", "fcm", "wns", "apns_sandbox"] as const;
export type Service = (typeof services)[number];

export interface Setting {
  name: string;
  secret?: boolean;
  required?: boolean;
  // more is a setting that few need, which is folded away.
  more?: boolean;
  // to says that the service's secrets are sent to the server that it names.
  to?: "https" | "url";
  kind?: "file" | "choice" | "switch" | "minutes";
  // files are the names that a file for it ends in.
  files?: string;
  choices?: string[];
  example?: string;
}

const apple: Setting[] = [
  { name: "team_id", required: true, example: "ABCDE12345" },
  { name: "key_id", required: true, example: "XYZ9876543" },
  { name: "topic", required: true, example: "com.example.chat" },
  { name: "key", secret: true, required: true, kind: "file", files: ".p8,.pem", example: "-----BEGIN PRIVATE KEY-----" },
  { name: "push_type", more: true, kind: "choice", choices: ["alert", "background", "voip"] },
  { name: "token_refresh", more: true, kind: "minutes", example: "50" },
  { name: "endpoint", more: true, to: "https", example: "https://api.push.apple.com" },
];

export const table: Record<Service, Setting[]> = {
  apns: apple,
  apns_sandbox: apple,
  fcm: [
    { name: "credentials", secret: true, required: true, kind: "file", files: ".json,application/json", example: '{ "type": "service_account", … }' },
    { name: "project_id", more: true, example: "example-app" },
    { name: "channel", more: true, example: "messages" },
    { name: "validate_only", more: true, kind: "switch" },
    { name: "endpoint", more: true, to: "url", example: "https://fcm.googleapis.com" },
  ],
  wns: [
    { name: "tenant_id", required: true },
    { name: "client_id", required: true },
    { name: "client_secret", secret: true, required: true },
    { name: "token_url", more: true, to: "url", example: "https://login.microsoftonline.com/…/oauth2/v2.0/token" },
    { name: "scope", more: true, example: "https://wns.windows.com/.default" },
  ],
};

export interface Draft {
  services: Service[];
  // values are the settings by their whole names, such as apns.topic; secrets
  // the new ones, and kept the names of those that stay.
  values: Record<string, string>;
  secrets: Record<string, string>;
  kept: string[];
}

export type Saved = Pick<PushSettings, "settings" | "secretHints" | "problem">;

const serviceOf = (name: string) => name.slice(0, name.indexOf(".")) as Service;
const settingOf = (name: string) => table[serviceOf(name)]?.find((s) => `${serviceOf(name)}.${s.name}` === name);

// lost says that lark cannot open the secrets that it has any more: none can
// stay. lark says so in English; of the app's key at ward it says the like.
export const lost = (saved: Saved) => /secrets cannot be opened/.test(saved.problem ?? "");

export function draftOf(saved: Saved): Draft {
  const values = { ...saved.settings };
  const kept = lost(saved) ? [] : Object.keys(saved.secretHints ?? {});
  const names = [...Object.keys(values), ...Object.keys(saved.secretHints ?? {})];
  return { services: services.filter((s) => names.some((n) => serviceOf(n) === s)), values, secrets: {}, kept };
}

// again says whether a kept secret has to be given anew, as it would now go to
// another server than the one that it was given for.
export const again = (draft: Draft, saved: Saved, secret: string) =>
  draft.kept.includes(secret) && table[serviceOf(secret)].some((s) => s.to && (saved.settings?.[`${serviceOf(secret)}.${s.name}`] ?? "") !== (draft.values[`${serviceOf(secret)}.${s.name}`] ?? "").trim());

export type Mistake = "pick" | "required" | "again" | "https" | "url" | "minutes" | "p8" | "account";

// minutesOf reads how lark writes a time, such as 50m0s, in minutes, and gives
// back what is typed that is no time.
export function minutesOf(text: string): string {
  if (!/^(\d+(\.\d+)?[hms])+$/.test(text)) return text.replace(/m$/, "");
  const by = { h: 60, m: 1, s: 1 / 60 };
  return String([...text.matchAll(/([\d.]+)([hms])/g)].reduce((sum, [, n, unit]) => sum + Number(n) * by[unit as "h"], 0));
}

function isAccount(text: string): boolean {
  try {
    const v = JSON.parse(text);
    return !!v?.client_email && !!v.private_key;
  } catch {
    return false;
  }
}

function wrong(s: Setting, text: string): Mistake | undefined {
  if (s.to) return new RegExp(`^${s.to === "https" ? "https" : "https?"}://[^\\s/]+`, "i").test(text) ? undefined : s.to;
  if (s.kind === "minutes") return Number(minutesOf(text)) >= 20 && Number(minutesOf(text)) < 60 ? undefined : "minutes";
  if (s.name === "key") return /-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(text) ? undefined : "p8";
  if (s.name === "credentials") return isAccount(text) ? undefined : "account";
  return undefined;
}

// mistakes says what is wrong with a draft, by the name of the setting, and
// under "services" when none is picked.
export function mistakes(draft: Draft, saved: Saved): Record<string, Mistake> {
  const out: Record<string, Mistake> = {};
  if (!draft.services.length) out.services = "pick";
  for (const service of draft.services) {
    for (const s of table[service]) {
      const name = `${service}.${s.name}`;
      const text = ((s.secret ? draft.secrets : draft.values)[name] ?? "").trim();
      // An address for tokens of one's own stands in for the tenant.
      const needed = s.required && !(name === "wns.tenant_id" && draft.values["wns.token_url"]?.trim());
      const bad = text ? wrong(s, text) : draft.kept.includes(name) ? (again(draft, saved, name) ? "again" : undefined) : needed ? "required" : undefined;
      if (bad) out[name] = bad;
    }
  }
  return out;
}

// saveOf is what lark takes: every setting of the picked services, the new
// secrets, and the names of those that stay. What this console does not know of
// them goes back as it came.
export function saveOf(draft: Draft): { settings: Record<string, string>; secrets: Record<string, string>; keepSecrets: string[] } {
  const stays = (name: string) => !services.includes(serviceOf(name)) || draft.services.includes(serviceOf(name));
  const filled = (from: Record<string, string>) => Object.fromEntries(Object.entries(from).filter(([name, v]) => stays(name) && v.trim()).map(([name, v]) => [name, v.trim()]));
  const secrets = filled(draft.secrets);
  return { settings: filled(draft.values), secrets, keepSecrets: draft.kept.filter((name) => stays(name) && !(name in secrets)) };
}

// asIs is the settings as they are saved, for a change of whether they are used.
export const asIs = (saved: Saved) => ({ settings: saved.settings ?? {}, secrets: {}, keepSecrets: Object.keys(saved.secretHints ?? {}) });

// changed says whether a save of the draft would change anything.
export function changed(draft: Draft, saved: Saved): boolean {
  const next = saveOf(draft);
  const before = saved.settings ?? {};
  const kept = lost(saved) ? [] : Object.keys(saved.secretHints ?? {});
  return Object.keys(next.secrets).length > 0 || next.keepSecrets.length !== kept.length || Object.keys(next.settings).length !== Object.keys(before).length || Object.entries(next.settings).some(([k, v]) => before[k] !== v);
}

// dropped are the services that were set up and that a save of the draft
// removes, with their secrets.
export const dropped = (draft: Draft, saved: Saved) => draftOf(saved).services.filter((s) => !draft.services.includes(s));

// labelOf is where the language files name a setting: both of Apple's servers
// ask for the same.
export const labelOf = (name: string): [group: string, setting: string] | null => (settingOf(name) ? [serviceOf(name).replace("_sandbox", ""), name.slice(name.indexOf(".") + 1)] : null);
