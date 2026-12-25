/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; what is said and kept to itself about
 * messages; how reports are settled and groups changed; and a walk by the
 * keyboard.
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
const at = `apps/${shop}`;
// The pages of a report and a group are named by what they are of, as the mock
// gives them their IDs.
const pages = ["", at, `apps/${notes}`, `${at}/reports`, `${at}/reports?state=upheld`, `${at}/reports?state=all&reported=${reader}`, "report spam", "report harassment", "settled", `${at}/reports/1`, `${at}/groups`, `${at}/groups?state=silenced`, "group 闲置", "group 深夜", `${at}/users/${reader}`, `${at}/users/nobody`, "audit", "audit?action=report.open", "nowhere"];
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
    return violations.flatMap((v: { id: string; nodes: { target: string[]; failureSummary: string }[] }) => v.nodes.map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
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
    for (const state of ["empty", "error", "slow", "denied", "viewer", "calm", "counting"]) {
      test(`when the API is ${state}`, async () => {
        const some = state === "denied" ? [at] : ["empty", "calm", "counting"].includes(state) ? [at, `${at}/reports`] : [at, `${at}/reports`, "report spam", "group 闲置", `${at}/users/${reader}`, "audit"];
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
      assert.equal(await page.locator("main").getByRole("button", { name: /Open and record|Take action|Dismiss|Silence|Disband|Actions for/ }).count(), 0);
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
    const dialog = page.getByRole("dialog");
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
    const row = page.locator("tr", { hasText: "赵阿福" });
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
    for (const name of [/^App: 山隅书店/, /^Overview$/, /^Reports$/, /^Groups$/, /^Audit log$/, /^Look at the report/]) assert.ok(reached.some((r) => name.test(r)), `${name} is reached, of ${reached}`);
    await close();
  });

  test("a dialog closes and gives the focus back", async () => {
    const { page, close } = await open("report spam");
    const dismiss = page.getByRole("button", { name: "Dismiss" });
    await dismiss.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("dialog").getByLabel("Reason").waitFor();
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({ state: "hidden" });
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
