/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; what is said and kept to itself about
 * messages; how reports are settled and groups changed; how the settings of
 * apps are, and what is sent; and a walk by the keyboard.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Page } from "playwright";
import { build, preview, type PreviewServer } from "vite";

import type { Group, Report } from "../src/lib/api.ts";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const reader = "01a2a202-8db2-72e1-b280-002527dc3780";
const lab = "01a2a202-8d65-7045-88f4-0e773daed076";
const harbor = "01a2a202-8d60-7a76-a67e-cdc8c056fd12";
const spare = "01a2a202-8d6a-7c18-9be1-52d07f6a3c90";
const at = `apps/${shop}`;
// The pages of a report and a group are named by what they are of, as the mock
// gives them their IDs.
const pages = ["", at, `apps/${notes}`, `${at}/reports`, `${at}/reports?state=upheld`, `${at}/reports?state=all&reported=${reader}`, "report spam", "report harassment", "settled", `${at}/reports/1`, `${at}/groups`, `${at}/groups?state=silenced`, "group 闲置", "group 深夜", `${at}/users/${reader}`, `${at}/users/nobody`, `${at}/settings`, `${at}/settings/words`, `${at}/settings/push`, `apps/${notes}/settings`, `apps/${notes}/settings/push`, `apps/${harbor}`, `apps/${lab}/settings`, "apps/none/settings", "audit", "audit?action=report.open", "nowhere"];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];
// Words that members wrote, which show only where a report was opened.
const written = ["正版清仓", "怀疑是诈骗", "读不懂就别来装", "加微信领优惠"];

let browser: Browser;
let server: PreviewServer;
let base: string;
let dist: string;
let reports: Report[];
let groups: Group[];
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "lark-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch(), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
  const ask = async (what: string) => (await fetch(`${base}/v1/admin/${at}/${what}?pageSize=100`)).json();
  reports = (await ask("reports")).reports;
  groups = (await ask("groups")).groups;
});
after(async () => {
  await browser.close();
  await server.close();
  await rm(dist, { recursive: true });
});

const find = (kind: string) => `${at}/reports/${reports.find((r) => r.kind === kind && r.state === "REPORT_STATE_OPEN" && r.seqs!.length > 1)!.reportId}`;
const inGroup = (name: string) => `${at}/groups/${groups.find((g) => g.name.startsWith(name))!.conversationId}`;
function address(page: string): string {
  if (page.startsWith("report ")) return find(page.slice(7));
  if (page.startsWith("group ")) return inGroup(page.slice(6));
  if (page === "settled") return `${at}/reports/${reports.find((r) => r.state === "REPORT_STATE_UPHELD")!.reportId}`;
  return page;
}

// open is a new browser at a page of the console, signed in, with what went wrong.
async function open(where: string, look: BrowserContextOptions = {}, state = "") {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  await page.addInitScript(() => sessionStorage.setItem("lark.session", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id: "look" })));
  await page.goto(`${base}/#/${address(where)}`);
  // The heading of the page itself: what stands in for it while it loads is a status.
  await page.locator(state === "slow" ? "[data-slot=sidebar-wrapper] h1" : "h1:not([role=status] *)").first().waitFor({ state: "attached" });
  return { page, problems, close: () => context.close() };
}

async function audit(page: Page): Promise<string[]> {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  // Through the debugger, as the page's policy lets no other script in.
  await page.evaluate(axe);
  return page.evaluate(async () => {
    // @ts-expect-error axe is a global of the script above.
    const { violations } = await axe.run(document, {
      runOnly: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa", "best-practice"],
      rules: { "target-size": { enabled: false }, region: { enabled: !document.querySelector("[role=menu],[role=listbox],[data-sonner-toast]") } },
    });
    // Scrolled out of sight in a dialog, a link to a page, whose address begins
    // with a hash, is taken for a skip link.
    const route = (v: { id: string }, n: { html: string }) => v.id === "skip-link" && /href="[^"]*#\//.test(n.html);
    return violations.flatMap((v: { id: string; nodes: { target: string[]; html: string; failureSummary: string }[] }) => v.nodes.filter((n) => !route(v, n)).map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
  // An address of a record opens it over its list.
  if (/#\/(?:apps\/[^/]+\/)?(users|reports|groups|settings)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  const said = await page.locator("body").innerText();
  for (const words of written) assert.ok(!said.includes(words), `the page tells what was written: ${words}`);
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

for (const look of looks) {
  describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 3 }, () => {
    for (const where of pages) {
      test(`/${where}`, async () => {
        const opened = await open(where, look);
        await opened.page.waitForLoadState("networkidle");
        await sound(opened);
        await opened.close();
      });
    }
    for (const state of ["empty", "error", "slow", "denied", "viewer", "calm", "counting", "broken", "fresh"]) {
      test(`when the API is ${state}`, async () => {
        const settings = [`${at}/settings`, `${at}/settings/words`, `${at}/settings/push`];
        const some = state === "denied" ? [at] : state === "fresh" ? [""] : state === "broken" ? settings : ["empty", "calm", "counting"].includes(state) ? [at, `${at}/reports`] : [at, `${at}/reports`, "report spam", "group 闲置", `${at}/users/${reader}`, "audit", ...settings];
        for (const where of some) {
          const opened = await open(where, look, state);
          if (state !== "slow") await opened.page.waitForLoadState("networkidle");
          await sound(opened);
          await opened.close();
        }
      });
    }
  });
}

describe("what the pages say", { concurrency: 3 }, () => {
  test("the reports that wait longest come first", async () => {
    const { page, close } = await open(at);
    const todo = page.getByRole("region", { name: "Reports that wait" });
    await todo.getByRole("listitem").first().waitFor();
    assert.match(await todo.getByRole("listitem").first().innerText(), /reported 5 days ago/);
    await todo.getByRole("link", { name: /^All/ }).click();
    await page.getByRole("table").waitFor();
    assert.match(await page.locator("tbody tr").first().innerText(), /5 days ago/);
    assert.match(await page.locator("tbody tr").last().innerText(), /2 hours ago/);
    await close();
  });

  test("messages that are not counted yet are not told as none", async () => {
    const { page, close } = await open(at, {}, "counting");
    await page.getByText("lark is still counting the last 30 days.").waitFor();
    const main = await page.locator("main").innerText();
    assert.match(main, /Messages today\s+—/);
    await close();
  });

  test("a link keeps an ID as it is, whatever it looks like", async () => {
    const id = groups[0].conversationId;
    const { page, close } = await open(`${at}/reports?state=all&group=${id}`);
    const asked = page.waitForRequest((r) => r.url().includes("conversationId="));
    await page.reload();
    assert.equal(new URL((await asked).url()).searchParams.get("conversationId"), id);
    await close();
  });

  test("a viewer is offered no change and no message", async () => {
    for (const where of ["report spam", "group 闲置"]) {
      const { page, close } = await open(where, {}, "viewer");
      await page.getByText("What operators did").waitFor();
      await page.waitForLoadState("networkidle");
      assert.equal(await page.locator("[data-slot=record]").getByRole("button", { name: /Open and record|Take action|Dismiss|Silence|Disband|Actions for/ }).count(), 0);
      if (where.startsWith("report")) await page.getByText("Only administrators can open reported messages").waitFor();
      await close();
    }
  });

  test("apps have the names of ward, and lark's without ward", async () => {
    const { page, close } = await open("audit");
    await page.locator("td [data-icon=shown]").first().waitFor();
    await page.route("**/oauth2/apps?**", (r) => r.abort());
    await page.reload();
    await page.locator("td", { hasText: "山隅书店" }).first().waitFor();
    assert.equal(await page.locator("[data-sonner-toast]").count(), 0);
    await close();
  });
});

// These change what the mock answers, one after the other.
describe("what an admin does", () => {
  test("messages are asked for only by the button, and the opening is recorded", async () => {
    const { page, problems, close } = await open("report spam");
    const asked: string[] = [];
    page.on("request", (r) => r.url().includes(":openMessages") && asked.push(r.method()));
    await page.getByText("The audit log records that you opened them.").waitFor();
    await page.waitForLoadState("networkidle");
    assert.deepEqual(asked, []);
    await page.getByRole("button", { name: "Open and record" }).click();
    await page.getByText("怀疑是诈骗").waitFor();
    await page.waitForFunction(() => [...document.images].filter((i) => i.src.includes("look-files")).every((i) => i.complete && i.naturalWidth > 0));
    await page.getByRole("region", { name: "What operators did" }).getByText("Opened reported messages").waitFor();
    assert.deepEqual(asked, ["POST"]);
    assert.deepEqual(await audit(page), []);
    assert.deepEqual(problems, []);
    // Coming back, it is closed again.
    await page.reload();
    await page.getByRole("button", { name: "Open and record" }).waitFor();
    await close();
  });

  test("one message is recalled, and the report stays open", async () => {
    const { page, close } = await open("report spam");
    await page.getByRole("button", { name: "Open and record" }).click();
    await page.getByRole("button", { name: "Recall", exact: true }).first().click();
    const dialog = page.locator("[role=dialog][data-nested]");
    await dialog.getByText("This cannot be undone.").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "Recall" }).click();
    await dialog.getByText("Say why.").waitFor();
    await dialog.getByLabel("Reason").fill("An advert");
    await dialog.getByRole("button", { name: "Recall" }).click();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText("No longer visible to members").waitFor();
    await page.getByRole("button", { name: "Take action" }).waitFor();
    await close();
  });

  test("a report is settled with both, after what will happen was said", async () => {
    const { page, close } = await open("report harassment");
    await page.getByRole("button", { name: "Take action" }).click();
    const dialog = page.getByRole("dialog");
    // Nothing picked is nothing to do.
    await dialog.getByText("Recall all 3 reported messages").click();
    await dialog.getByLabel("Reason").fill("Insults, warned before");
    await dialog.getByRole("button", { name: "Continue" }).click();
    await dialog.getByText("Pick at least one").waitFor();
    await dialog.getByText("Recall all 3 reported messages").click();
    await dialog.getByText("Silence 赵阿福").click();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "Continue" }).click();
    await dialog.getByText("赵阿福 cannot write in 山隅读书会 · 二群 until").waitFor();
    await dialog.getByText("kept for the configured time").waitFor();
    assert.deepEqual(await audit(page), []);
    const sent = page.waitForRequest((r) => r.url().endsWith(":settle"));
    await dialog.getByRole("button", { name: "Recall, silence and settle" }).click();
    const body = (await sent).postDataJSON();
    assert.equal(body.recall, true);
    assert.equal(body.silenceUserIds.length, 1);
    assert.ok(Math.abs(Date.parse(body.silenceUntil) - Date.now() - 7 * 86_400_000) < 60_000);
    const decision = page.getByRole("region", { name: "Decision" });
    await decision.getByText("Insults, warned before").waitFor();
    // One of the three was recalled by its sender before.
    await decision.getByText("2 messages recalled, 1 person silenced").waitFor();
    await decision.getByText("Kept until").waitFor();
    assert.equal(await page.getByRole("button", { name: "Take action" }).count(), 0);
    assert.deepEqual(await audit(page), []);
    // The silence holds in the group.
    await page.getByRole("link", { name: "山隅读书会 · 二群" }).click();
    await page.locator("tr", { hasText: "赵阿福" }).getByText(/^Until/).waitFor();
    await close();
  });

  test("in a direct conversation nobody can be silenced", async () => {
    const id = reports.find((r) => r.conversationType === "CONVERSATION_TYPE_DIRECT")!.reportId;
    const { page, close } = await open(`${at}/reports/${id}`);
    await page.getByText("nobody can be silenced").waitFor();
    await page.getByRole("button", { name: "Take action" }).click();
    await page.getByRole("dialog").getByText("Recall the reported message").waitFor();
    assert.equal(await page.getByRole("dialog").getByRole("checkbox").count(), 1);
    await close();
  });

  test("whoever comes second is told, and sees what was decided", async () => {
    const id = reports.find((r) => r.kind === "other" && r.state === "REPORT_STATE_OPEN")!.reportId;
    const { page, close } = await open(`${at}/reports/${id}`, {}, "taken");
    await page.getByRole("button", { name: "Dismiss" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Reason").fill("Nothing wrong");
    await dialog.getByRole("button", { name: "Continue" }).click();
    await dialog.getByRole("button", { name: "Dismiss" }).click();
    await dialog.getByText("Somebody settled this report before you").waitFor();
    await dialog.getByRole("button", { name: "Close" }).click();
    await page.getByRole("region", { name: "Decision" }).getByText("Dismissed").waitFor();
    await close();
  });

  test("a member is silenced until a time of one's own, let speak and removed", async () => {
    const { page, close } = await open("group 闲置");
    const row = page.locator("[data-slot=record] tr", { hasText: "赵阿福" });
    const act = async (item: string | RegExp) => {
      await row.getByRole("button", { name: "Actions for 赵阿福" }).click();
      await page.getByRole("menuitem", { name: item }).click();
    };
    const dialog = page.getByRole("dialog").filter({ has: page.getByLabel("Reason") });
    await act("Silence…");
    await dialog.getByLabel("Reason").fill("Flooding");
    await dialog.getByRole("button", { name: "Until…" }).click();
    await dialog.getByRole("button", { name: "Silence", exact: true }).click();
    await dialog.getByText("Pick a time that is still to come.").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "30 days" }).click();
    await dialog.getByRole("button", { name: "Silence", exact: true }).click();
    await row.getByText(/^Until/).waitFor();
    await act("Lift the silence…");
    await dialog.getByLabel("Reason").fill("They said sorry");
    await dialog.getByRole("button", { name: "Lift the silence" }).click();
    await row.getByText("No", { exact: true }).waitFor();
    await act("Remove from the group…");
    await dialog.getByLabel("Reason").fill("Adverts again");
    await dialog.getByRole("button", { name: "Remove" }).click();
    await row.waitFor({ state: "detached" });
    await page.getByRole("region", { name: "What operators did" }).getByText("Removed a member").waitFor();
    await close();
  });

  test("a group is silenced and disbanded, and only the audit log still has it", async () => {
    const { page, close } = await open("group 旧书");
    await page.getByRole("button", { name: "Silence all" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Reason").fill("A quarrel");
    await dialog.getByRole("button", { name: "Silence all" }).click();
    await page.getByRole("button", { name: "Let everyone write" }).waitFor();
    await page.getByRole("button", { name: "Disband" }).click();
    await dialog.getByText("are deleted for all").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByLabel("Reason").fill("Illegal goods");
    await dialog.getByRole("button", { name: "Disband for good" }).click();
    await page.waitForURL(/\/groups$/);
    await page.getByRole("table").waitFor();
    await page.goto(`${base}/#/audit?action=group.disband`);
    await page.getByRole("cell", { name: "Illegal goods" }).waitFor();
    await close();
  });
});

// What the settings of an app send, one test after the other: they change what
// the mock answers.
describe("the settings of an app", () => {
  const settings = `${at}/settings`;
  const row = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
  // sent is the body of the save that act brings about.
  async function sent(page: Page, act: () => Promise<unknown>, method = "PUT") {
    const [request] = await Promise.all([page.waitForRequest((r) => r.method() === method), act()]);
    return request.postDataJSON();
  }
  const saves = (page: Page) => {
    const out: string[] = [];
    page.on("request", (r) => r.method() !== "GET" && r.url().includes("/v1/admin/") && out.push(`${r.method()} ${r.url()}`));
    return out;
  };
  const kept = async (path = "") => (await fetch(`${base}/v1/admin/${at}${path}`)).json();
  const pick = async (page: Page, label: string | RegExp, option: string) => {
    await page.getByRole("combobox", { name: label }).click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };

  test("are read without the role, and nothing is offered", async () => {
    for (const state of ["viewer", "admin"]) {
      for (const where of [settings, `${settings}/words`, `${settings}/push`]) {
        const { page, close } = await open(where, {}, state);
        // A record covers the page under it.
        const main = page.locator(where === settings ? "main" : "[data-slot=record]");
        await main.getByText("To change them you need another role").waitFor();
        await page.waitForLoadState("networkidle");
        assert.equal(await main.getByRole("button", { name: /save|turn|set|replace|remove|revoke|new key|delete|load|choose/i }).count(), 0, where);
        assert.equal(await main.getByRole("switch").or(main.getByRole("combobox")).or(main.getByRole("checkbox")).count(), 0, where);
        if (where === settings) await row(page, "Messages").getByText("15 minutes").waitFor();
        await close();
      }
    }
  });

  test("are open to someone with that role alone", async () => {
    const { page, close } = await open(settings, {}, "settings");
    await row(page, "Status").getByRole("button", { name: "Turn off" }).waitFor();
    await page.goto(`${base}/#/${address("report spam")}`);
    await page.getByText("Only administrators can open reported messages").waitFor();
    await close();
  });

  test("a group is saved by itself, with all that lark has besides", async () => {
    const before = await kept();
    const { page, close } = await open(settings);
    // What is typed elsewhere stays, and is not sent.
    await page.getByLabel("Members of a group at most").fill("500");
    const messages = row(page, "Messages");
    await messages.getByLabel("Senders can recall a message for", { exact: true }).fill("0");
    await messages.getByRole("button", { name: "Save" }).click();
    await messages.getByText("Give a whole number from 1 on").waitFor();
    assert.deepEqual(await audit(page), []);
    await pick(page, "Senders can recall a message for: unit", "Always");
    await messages.getByRole("switch", { name: "Mention only people" }).click();
    const body = await sent(page, () => messages.getByRole("button", { name: "Save" }).click());
    assert.deepEqual(body, { revision: before.revision, enabled: true, rules: { ...before.rules, recallWindowSeconds: "0", strictMentions: true } });
    await messages.getByRole("button", { name: "Save" }).waitFor({ state: "detached" });
    assert.equal(await page.getByLabel("Members of a group at most").inputValue(), "500");
    await pick(page, "New groups per person in 10 minutes: limit", "No limit");
    const next = await sent(page, () => row(page, "Groups").getByRole("button", { name: "Save" }).click());
    assert.deepEqual([next.rules.maxGroupMembers, next.rules.groupRates, next.rules.strictMentions], [500, { created: 0, added: 200 }, true]);
    await close();
  });

  test("a rule that shuts people out or deletes something is confirmed", async () => {
    const { page, close } = await open(settings);
    const calls = saves(page);
    const dialog = page.getByRole("alertdialog");
    const direct = row(page, "Direct messages");
    await direct.getByRole("switch", { name: "Only pairs" }).click();
    await direct.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("cannot write to each other, also where they already talk").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await direct.getByRole("button", { name: "Discard" }).click();
    const reports = row(page, "Reports");
    await reports.getByLabel("Keep copies of reported messages for", { exact: true }).fill("30");
    await reports.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("settled longer than 30 days ago are deleted now").waitFor();
    assert.deepEqual(calls, []);
    const body = await sent(page, () => dialog.getByRole("button", { name: "Shorten and delete" }).click());
    assert.equal(body.rules.reportCopyRetentionSeconds, "2592000");
    // Longer, and other kinds, delete nothing.
    await dialog.waitFor({ state: "hidden" });
    await reports.getByLabel("Keep copies of reported messages for", { exact: true }).fill("90");
    await reports.getByRole("button", { name: "× hate" }).click();
    await reports.getByLabel("Kinds of report").fill("Off topic,");
    await reports.getByRole("button", { name: "Save" }).click();
    await reports.getByText('"Off topic" does not work').waitFor();
    await reports.getByRole("button", { name: "× Off topic" }).click();
    const longer = await sent(page, () => reports.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([longer.rules.reportCopyRetentionSeconds, longer.rules.reportKinds.includes("hate")], ["7776000", false]);
    await close();
  });

  test("reactions and previews are changed", async () => {
    const { page, close } = await open(settings);
    await page.getByLabel("Emoji per person on a message at most").fill("5");
    const one = await sent(page, () => row(page, "Reactions").getByRole("button", { name: "Save" }).click());
    assert.deepEqual(one.rules.reactions, { enabled: true, maxPerUser: 5, maxEmojis: 50 });
    await page.getByRole("switch", { name: "Hide names and texts" }).click();
    const two = await sent(page, () => row(page, "Notification previews").getByRole("button", { name: "Save" }).click());
    assert.deepEqual([two.rules.hidePreviews, two.rules.reactions.maxPerUser], [true, 5]);
    await close();
  });

  test("somebody who was faster is not written over, and what was typed stays until the newest is loaded", async () => {
    const { page, close } = await open(settings, {}, "raced");
    const groups = row(page, "Groups");
    await page.getByLabel("Members of a group at most").fill("77");
    await groups.getByRole("button", { name: "Save" }).click();
    await groups.getByText("Somebody changed these settings").waitFor();
    assert.equal(await page.getByLabel("Members of a group at most").inputValue(), "77");
    assert.deepEqual(await audit(page), []);
    await groups.getByRole("button", { name: "Load the newest" }).click();
    await page.waitForFunction(() => ![...document.querySelectorAll("input")].some((i) => i.value === "77"));
    await page.getByLabel("Members of a group at most").fill("78");
    const now = await kept();
    const body = await sent(page, () => groups.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([body.revision, body.rules.maxGroupMembers], [now.revision, 78]);
    await groups.getByRole("button", { name: "Save" }).waitFor({ state: "detached" });
    await close();
  });

  test("nobody leaves what they typed without being asked", async () => {
    const { page, close } = await open(settings);
    await page.getByLabel("Members of a group at most").fill("9");
    // The word list opens over the page, which keeps what was typed.
    await page.getByRole("link", { name: "Edit the word list" }).click();
    const record = page.locator("[data-slot=record]");
    await record.getByRole("heading", { name: "Word list" }).waitFor();
    await page.keyboard.press("Escape");
    await record.waitFor({ state: "detached" });
    assert.equal(await page.getByLabel("Members of a group at most").inputValue(), "9");
    await page.getByRole("navigation").getByRole("link", { name: "Groups" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("Leave without saving?").waitFor();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    assert.equal(await page.getByLabel("Members of a group at most").inputValue(), "9");
    await page.getByRole("navigation").getByRole("link", { name: "Groups" }).click();
    await dialog.getByRole("button", { name: "Leave" }).click();
    await page.getByRole("heading", { level: 1, name: "Groups" }).waitFor();
    await close();
  });

  test("an app is turned off once that is confirmed, and on again", async () => {
    const { page, close } = await open(settings);
    await row(page, "Status").getByRole("button", { name: "Turn off" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("can no longer read or write messages").waitFor();
    assert.deepEqual(await audit(page), []);
    const off = await sent(page, () => dialog.getByRole("button", { name: "Turn off" }).click());
    assert.equal(off.enabled, false);
    assert.equal(off.rules.reportsEnabled, true);
    await row(page, "Status").getByRole("button", { name: "Turn on" }).waitFor();
    await page.getByRole("link", { name: "Overview" }).click();
    await page.getByText("This app is turned off.").waitFor();
    await page.getByRole("link", { name: "Go to its settings" }).click();
    assert.equal((await sent(page, () => row(page, "Status").getByRole("button", { name: "Turn on" }).click())).enabled, true);
    await row(page, "Status").getByRole("button", { name: "Turn off" }).waitFor();
    await close();
  });

  test("rules that cannot be read are saved again, from those of a new app and with a warning", async () => {
    const { page, close } = await open(`apps/${lab}/settings`);
    await page.getByText("Nobody can use the app until they are saved again").waitFor();
    assert.equal(await row(page, "Key at ward").getByRole("button").count(), 0);
    // The first thing to set is the time that copies are kept.
    await page.getByLabel("Keep copies of reported messages for", { exact: true }).fill("400");
    await row(page, "Reports").getByRole("button", { name: "Save" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("settled longer than 400 days ago are deleted for good").waitFor();
    const body = await sent(page, () => dialog.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([body.enabled, body.rules.maxGroupMembers, body.rules.groupAdditions, body.rules.reportCopyRetentionSeconds], [true, 1000, "GROUP_ADDITIONS_MEMBERS", "34560000"]);
    await page.getByText("Nobody can use the app until they are saved again").waitFor({ state: "detached" });
    await close();
  });

  test("a key is shown once, kept nowhere, and revoked once that is confirmed", async () => {
    const { page, close } = await open(settings);
    const keys = row(page, "Keys for backends");
    await keys.getByRole("button", { name: "New key" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: "Create" }).click();
    await dialog.getByText("Fill this in.").waitFor();
    await dialog.getByLabel("Name").fill("night-shift");
    assert.deepEqual(await sent(page, () => dialog.getByRole("button", { name: "Create" }).click(), "POST"), { name: "night-shift" });
    await page.getByText("lark_look_").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("button", { name: "I've saved it" }).click();
    await page.getByText("lark_look_").waitFor({ state: "detached" });
    const stored = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]));
    assert.ok(!stored.includes("lark_look_"));
    await keys.getByRole("button", { name: "Revoke night-shift" }).click();
    await page.getByRole("alertdialog").getByText("can no longer call lark").waitFor();
    await page.getByRole("alertdialog").getByRole("button", { name: "Revoke" }).click();
    await keys.getByText("night-shift").waitFor({ state: "detached" });
    await close();
  });

  test("the key at ward says what one that only reads cannot do, and is not taken from another app", async () => {
    const { page, close } = await open(settings);
    const ward = row(page, "Key at ward");
    await ward.getByRole("button", { name: "Replace" }).click();
    const dialog = page.getByRole("dialog");
    const field = dialog.getByLabel("Secret key");
    assert.deepEqual([await field.getAttribute("type"), await field.getAttribute("autocomplete")], ["password", "new-password"]);
    await field.fill("rk_of_another_other");
    await dialog.getByText("lark cannot tell ward which devices are gone, and goes on trying").waitFor();
    await dialog.getByRole("button", { name: "Save" }).click();
    await dialog.getByText("ward says that this is not a secret key of this app.").waitFor();
    assert.deepEqual(await audit(page), []);
    await field.fill("sk_abcdefghijklmnop7777");
    assert.deepEqual(await sent(page, () => dialog.getByRole("button", { name: "Save" }).click(), "POST"), { key: "sk_abcdefghijklmnop7777" });
    await ward.getByText("••••7777").waitFor();
    await ward.getByRole("button", { name: "Remove" }).click();
    await page.getByRole("alertdialog").getByText("Nobody in the app gets push notifications any more").waitFor();
    assert.deepEqual(await sent(page, () => page.getByRole("alertdialog").getByRole("button", { name: "Remove" }).click(), "POST"), { key: "" });
    await ward.getByText("Not set").waitFor();
    await page.goto(`${base}/#/${settings}/push`);
    await page.getByText("Nobody gets notifications yet.").waitFor();
    await close();
  });

  test("the word list leads to the line that is wrong, lark's word for it too", async () => {
    const before = await kept("/wordList");
    const { page, close } = await open(`${settings}/words`);
    const box = page.getByLabel("Words", { exact: true });
    await page.getByText("9 words, 1 exception").waitFor();
    await box.fill(`${before.words}[open\nlast`);
    await page.getByText("starts with [ and has no ]").waitFor();
    await page.getByRole("button", { name: /^Go to line/ }).click();
    assert.equal(await box.evaluate((e: HTMLTextAreaElement) => e.value.slice(e.selectionStart, e.selectionEnd)), "[open");
    // Of a word of signs alone lark says which, and not where.
    await box.fill("one\n...\ntwo");
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByText("Line 2 has only signs").waitFor();
    assert.deepEqual(await audit(page), []);
    await box.fill("");
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByText("Without a word there is nothing to check").waitFor();
    await box.fill("one\ntwo");
    await pick(page, "When a text has one of the words", "Refuse the text");
    const body = await sent(page, () => page.getByRole("button", { name: "Save" }).click());
    assert.deepEqual(body, { revision: before.revision, mode: "WORD_LIST_MODE_REJECT", words: "one\ntwo" });
    await page.getByRole("button", { name: "Save" }).waitFor({ state: "detached" });
    await page.locator("[data-slot=record]").getByText("2 words").waitFor();
    await close();
  });

  test("the word list stays usable at 1 MiB, from a file, and takes no more", async () => {
    const { page, close } = await open(`${settings}/words`);
    const box = page.getByLabel("Words", { exact: true });
    let words = "";
    for (let i = 0; words.length < 1_048_000; i++) words += `word${i.toString(36)}\n`;
    const n = words.split("\n").length - 1;
    const file = (text: string) => page.locator("input[type=file]").setInputFiles({ name: "words.txt", mimeType: "text/plain", buffer: Buffer.from(text) });
    await file(words);
    await page.getByText(`${n.toLocaleString("en-US")} words`).waitFor();
    await box.evaluate((e: HTMLTextAreaElement) => { e.focus(); e.setSelectionRange(5, 5); });
    const start = Date.now();
    for (const key of "typing") await page.keyboard.press(key);
    assert.ok(Date.now() - start < 6000, `six keys took ${Date.now() - start} ms`);
    const body = await sent(page, () => page.getByRole("button", { name: "Save" }).click());
    assert.equal(body.words, `word0typing${words.slice(5)}`);
    await page.getByRole("button", { name: "Save" }).waitFor({ state: "detached" });
    await file("x".repeat(1_048_577));
    await page.getByText("This file is too large").waitFor();
    await box.fill(`${"一".repeat(99)}\n`.repeat(3600));
    await page.getByText("and 1 MB is the most").waitFor();
    await close();
  });

  test("the word list of somebody who was faster is loaded on demand, and emptying it is confirmed", async () => {
    const { page, close } = await open(`${settings}/words`, {}, "raced");
    const box = page.getByLabel("Words", { exact: true });
    await box.fill("mine");
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByText("Somebody changed these settings").waitFor();
    assert.equal(await box.inputValue(), "mine");
    await page.getByRole("button", { name: "Load the newest" }).click();
    await page.waitForFunction(() => document.querySelector("textarea")!.value.endsWith("代写\n"));
    await box.fill("");
    await pick(page, "When a text has one of the words", "Do not check");
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByRole("alertdialog").getByText("nothing is checked any more").waitFor();
    const body = await sent(page, () => page.getByRole("alertdialog").getByRole("button", { name: "Remove all" }).click());
    assert.deepEqual([body.mode, body.words], ["WORD_LIST_MODE_OFF", ""]);
    await close();
  });

  const p8 = "-----BEGIN PRIVATE KEY-----\nMIGTlook\n-----END PRIVATE KEY-----\n";
  const account = JSON.stringify({ type: "service_account", project_id: "look", client_email: "push@look.test", private_key: "look" });

  test("push keeps its keys, unless they would go to another server or their service is removed", async () => {
    const before = await kept("/push");
    const { page, close } = await open(`${settings}/push`);
    const apple = row(page, "Apple");
    await apple.getByLabel("Bundle ID").fill("com.example.new");
    const body = await sent(page, () => page.getByRole("button", { name: "Save" }).click());
    assert.deepEqual(body, { revision: before.revision, enabled: true, settings: { ...before.settings, "apns.topic": "com.example.new" }, secrets: {}, keepSecrets: ["apns.key", "fcm.credentials"] });
    await page.getByRole("button", { name: "Save" }).waitFor({ state: "detached" });
    await apple.getByText("More settings").click();
    await apple.getByLabel("Another server").fill("https://10.0.0.1");
    await apple.getByText("The server changed. Enter this again.").waitFor();
    assert.deepEqual(await audit(page), []);
    await apple.locator("input[type=file]").setInputFiles({ name: "AuthKey.p8", mimeType: "", buffer: Buffer.from(p8) });
    const again = await sent(page, () => page.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([again.secrets, again.keepSecrets], [{ "apns.key": p8.trim() }, ["fcm.credentials"]]);
    // lark's refusal stands beside the address, and what was typed stays.
    await apple.getByText("in an internal network, which lark does not call").waitFor();
    await apple.getByLabel("Another server").fill("");
    await apple.getByRole("button", { name: "Keep the saved one" }).click();
    await page.getByRole("checkbox", { name: "Android" }).click();
    await page.getByRole("button", { name: "Save" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("Remove Android?").waitFor();
    const gone = await sent(page, () => dialog.getByRole("button", { name: "Remove and save" }).click());
    assert.deepEqual([gone.keepSecrets, Object.keys(gone.settings).some((k) => k.startsWith("fcm."))], [["apns.key"], false]);
    await close();
  });

  test("push that cannot open its keys says that people wait, and is repaired by entering them", async () => {
    const { page, close } = await open(`${settings}/push`, {}, "broken");
    await page.getByText("at most 1 hour after its message").waitFor();
    await page.getByText("Enter them again below").waitFor();
    assert.equal(await page.getByRole("button", { name: "Turn off" }).count(), 0);
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByText("Fill this in.").first().waitFor();
    await row(page, "Apple").getByLabel("Key", { exact: true }).fill(p8);
    const body = await sent(page, () => page.getByRole("button", { name: "Save" }).click());
    assert.deepEqual([body.secrets, body.keepSecrets], [{ "apns.key": p8.trim() }, []]);
    await close();
  });

  test("push is turned off, deleted and set up anew, each hurt confirmed", async () => {
    const { page, close } = await open(`${settings}/push`);
    const dialog = page.getByRole("alertdialog");
    await page.getByRole("button", { name: "Turn off" }).click();
    await dialog.getByText("do not come later").waitFor();
    const off = await sent(page, () => dialog.getByRole("button", { name: "Turn off" }).click());
    assert.deepEqual([off.enabled, off.keepSecrets], [false, ["apns.key"]]);
    await dialog.waitFor({ state: "hidden" });
    await page.getByRole("button", { name: "Delete push" }).click();
    await dialog.getByText("lark deletes the keys").waitFor();
    await dialog.getByRole("button", { name: "Delete" }).click();
    const first = page.getByRole("button", { name: "Set up and turn on" });
    await first.click();
    await page.getByText("Pick at least one.").waitFor();
    await page.getByRole("checkbox", { name: "Android" }).click();
    const key = page.getByLabel("Service account key");
    await key.fill('{"project_info":{}}');
    await first.click();
    await page.getByText("google-services.json is another file").waitFor();
    assert.deepEqual(await audit(page), []);
    await key.fill(account);
    const body = await sent(page, () => first.click());
    assert.deepEqual(body, { revision: "0", enabled: true, settings: {}, secrets: { "fcm.credentials": account }, keepSecrets: [] });
    await page.getByText("Saved, ••••").waitFor();
    assert.ok(!(await page.content()).includes("push@look.test"));
    await close();
  });

  test("an app is added by its ID, opens its settings, and is deleted once the ID is typed", async () => {
    const { page, close } = await open("", {}, "fresh");
    await page.getByText("lark serves no app yet.").waitFor();
    await page.getByRole("button", { name: "Set up app" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("App ID").fill("nobody");
    await dialog.getByRole("button", { name: "Set up app" }).click();
    await dialog.getByText("ward has no app with this ID.").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByLabel("App ID").fill(spare);
    assert.deepEqual(await sent(page, () => dialog.getByRole("button", { name: "Set up app" }).click(), "POST"), { appId: spare });
    await page.waitForURL(new RegExp(`apps/${spare}/settings$`));
    await page.getByRole("button", { name: "Delete app" }).click();
    await dialog.getByLabel("Type the app ID").fill("not this");
    await dialog.getByRole("button", { name: "Delete app" }).click();
    await dialog.getByText("This is not the ID of this app.").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByLabel("Type the app ID").fill(spare);
    await dialog.getByRole("button", { name: "Delete app" }).click();
    await page.getByText("lark serves no app yet.").waitFor();
    await close();
  });

  test("an app that was used is not deleted, and says what to do instead", async () => {
    const { page, close } = await open(settings);
    await page.getByRole("button", { name: "Delete app" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Type the app ID").fill(shop);
    await dialog.getByRole("button", { name: "Delete app" }).click();
    await dialog.getByText("so it cannot be deleted").waitFor();
    await close();
  });

  test("on a phone, a form with what is wrong and its dialog fit", async () => {
    const { page, close } = await open(settings, { viewport: { width: 390, height: 844 }, colorScheme: "dark", locale: "zh-CN" });
    await page.getByLabel("被举报消息的副本保留多久", { exact: true }).fill("0");
    await row(page, "举报").getByRole("button", { name: "保存" }).click();
    await page.getByText("请填写不小于 1 的整数").waitFor();
    await page.getByLabel("被举报消息的副本保留多久", { exact: true }).fill("1");
    await row(page, "举报").getByRole("button", { name: "保存" }).click();
    await page.getByRole("alertdialog").getByText("处理完成超过1天的举报").waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.deepEqual(await audit(page), []);
    await close();
  });
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("every control of the overview is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open(at);
    await page.getByRole("link", { name: /^Look at the report/ }).first().waitFor();
    const reached: string[] = [];
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press("Tab");
      const here = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? "").trim() || e.tagName, seen };
      });
      if (!here) break;
      assert.ok(here.seen, `${here.name} shows the focus`);
      reached.push(here.name);
    }
    for (const name of [/^App: 山隅书店/, /^Overview$/, /^Reports$/, /^Groups$/, /^App settings$/, /^Audit log$/, /^Look at the report/]) assert.ok(reached.some((r) => name.test(r)), `${name} is reached, of ${reached}`);
    await close();
  });

  test("a dialog closes and gives the focus back", async () => {
    const { page, close } = await open("report spam");
    const dismiss = page.getByRole("button", { name: "Dismiss" });
    await dismiss.focus();
    await page.keyboard.press("Enter");
    await page.locator("[role=dialog][data-nested]").getByLabel("Reason").waitFor();
    await page.keyboard.press("Escape");
    await page.locator("[role=dialog][data-nested]").waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.textContent === "Dismiss");
    await close();
  });

  test("the search finds pages, groups and people, and no messages", async () => {
    const { page, close } = await open(at);
    await page.keyboard.press("ControlOrMeta+k");
    const box = page.getByRole("dialog").getByRole("combobox");
    await box.fill("山隅读书会");
    await page.getByRole("option", { name: /Groups whose name begins/ }).waitFor();
    assert.equal(await page.getByRole("option", { name: /message/i }).count(), 0);
    await box.fill(reader);
    await page.getByRole("option", { name: /Open the user/ }).click();
    await page.getByRole("heading", { name: "周砚秋" }).waitFor();
    await close();
  });

  test("the app is switched, and the page stays the same", async () => {
    const { page, close } = await open(`${at}/groups`);
    await page.getByRole("button", { name: /^App: 山隅书店/ }).focus();
    await page.keyboard.press("Enter");
    await page.getByRole("menuitem", { name: "Fieldnotes" }).click();
    await page.waitForURL(new RegExp(`apps/${notes}/groups$`));
    await page.getByRole("link", { name: "Field recordings" }).waitFor();
    await close();
  });
});
