/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; what it says of them; and a walk
 * by the keyboard.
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

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const shop = "apps/01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const story = `${shop}/notifications/01KD5N000020QW8ZT3`;
const bare = "apps/01a2a202-8d51-76f5-a2d8-edf9261bb394/channels"; // without an email channel
const operators = "apps/77617264-0000-8000-8000-636f6e736f6c";
const pages = ["", "todos", shop, `${shop}/notifications`, `${shop}/notifications?state=failed`, story, `${shop}/templates`, `${shop}/templates/order.shipped`, `${shop}/channels`, `${shop}/channels/email`, `${shop}/channels/sms`, `${shop}/channels/push`, `${shop}/channels/webhook`, `${shop}/channels/feishu`, `${shop}/channels/wecom`, `${shop}/channels/inbox`, `${shop}/settings`, bare.replace("channels", "settings"), bare, `${shop}/preferences`, `${shop}/preferences?user=usr_1018`, "audit", "nowhere", `${operators}/channels/sms`, `${shop}/channels/pigeon`, `${shop}/notifications/none`, `${shop}/templates/none`, "apps/none/settings"];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];

let browser: Browser;
let server: PreviewServer;
let base: string;
let dist: string;
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "bell-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch(), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
});
after(async () => {
  await browser.close();
  await server.close();
  await rm(dist, { recursive: true });
});

// open is a new browser at a page of the console, signed in, with what went wrong.
async function open(address: string, look: BrowserContextOptions = {}, state = "") {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  await page.addInitScript(() => sessionStorage.setItem("ward.session", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id: "look" })));
  await page.goto(`${base}/#/${address}`);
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
  if (/#\/(?:apps\/[^/]+\/)?(notifications|templates|channels)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

for (const look of looks) {
  describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 3 }, () => {
    for (const address of pages) {
      test(`/${address}`, async () => {
        const opened = await open(address, look);
        await opened.page.waitForLoadState("networkidle");
        await sound(opened);
        await opened.close();
      });
    }
    for (const state of ["empty", "error", "slow", "denied", "fresh", "none", "viewer"]) {
      test(`when the API is ${state}`, async () => {
        for (const address of state === "denied" || state === "none" ? [""] : ["", `${shop}/notifications`, story, `${shop}/channels`, `${shop}/channels/email`, `${shop}/settings`]) {
          const opened = await open(address, look, state);
          if (state !== "slow") await opened.page.waitForLoadState("networkidle");
          await sound(opened);
          await opened.close();
        }
      });
    }
  });
}

describe("what the console says", { concurrency: 3 }, () => {
  test("a bell without email says so, and how to set it up", async () => {
    const { page, close } = await open("", {}, "fresh");
    await page.getByRole("region", { name: "To do" }).getByText(/email/i).first().waitFor();
    await page.goto(`${base}/#/${bare}`);
    await page.getByText(/not set up/i).first().waitFor();
    await close();
  });

  test("a provider's own words are kept beneath what they mean", async () => {
    const { page, close } = await open(story, { locale: "zh-CN" });
    const raw = page.locator("details").first();
    await raw.waitFor();
    assert.equal(await raw.locator("pre").isVisible(), false);
    await raw.locator("summary").press("Enter");
    await raw.locator("pre").waitFor();
    await close();
  });

  test("what did not load can be read again in place", async () => {
    const { page, close } = await open(`${shop}/channels`, {}, "error");
    const again = page.getByRole("button", { name: "Try again" }).first();
    const [request] = await Promise.all([page.waitForRequest(/channels|v1/), again.press("Enter")]);
    assert.ok(request);
    await close();
  });

  test("someone who may only read is offered no change", async () => {
    const { page, close } = await open(story, {}, "viewer");
    await page.locator("ol").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "Send again" }).count(), 0);
    await close();
  });
});

test("apps have the icons of ward, and letters without ward", async () => {
  const { page, problems, close } = await open("");
  const mark = (name: string) => page.locator("main li", { has: page.getByRole("link", { name, exact: true }) }).locator("span.relative.grid").first();
  await page.locator("main li [data-icon=shown]").first().waitFor();
  assert.equal(await mark("山隅书店").getAttribute("data-icon"), "shown");
  assert.deepEqual([await mark("Fieldnotes").getAttribute("data-icon"), await mark("Fieldnotes").innerText()], ["missing", "F"]);
  assert.deepEqual(problems, []);
  await page.route("**/oauth2/apps?**", (r) => r.abort());
  await page.reload();
  await mark("山隅书店").waitFor();
  await page.waitForTimeout(1500);
  assert.deepEqual([await mark("山隅书店").getAttribute("data-icon"), await mark("山隅书店").innerText()], [null, "山"]);
  assert.equal(await page.locator("[data-sonner-toast]").count(), 0);
  await close();
});

describe("what waits for an operator", { concurrency: 3 }, () => {
  test("leads to where it is settled, until it was", async () => {
    const { page, problems, close } = await open("todos");
    const row = (title: string) => page.getByRole("listitem").filter({ hasText: title });
    await row("山隅书店 有消息被举报").waitFor();
    assert.equal(await row("山隅书店 有消息被举报").getByRole("link", { name: "Open" }).getAttribute("href"), "https://console.example.com/#/reports/1");
    assert.equal(await row("举报已处理").getByRole("link").count(), 0);
    await row("举报已处理").getByText("Acted on").waitFor();
    const [sent] = await Promise.all([page.waitForRequest((r) => r.url().endsWith("inbox:markRead")), page.getByRole("button", { name: "Mark all as read" }).click()]);
    assert.deepEqual(sent.postDataJSON(), { ids: ["todo-1", "todo-2"] });
    assert.deepEqual(problems, []);
    await close();
  });

  test("is told by email and push only as they choose", async () => {
    const { page, problems, close } = await open("todos");
    const [email, push] = [page.getByRole("switch", { name: "Email" }), page.getByRole("switch", { name: "Push" })];
    await email.waitFor();
    assert.deepEqual([await email.isChecked(), await push.isChecked()], [true, true]);
    const [sent] = await Promise.all([page.waitForRequest((r) => r.method() === "PUT" && r.url().endsWith("/inbox/notices")), email.click()]);
    assert.deepEqual(sent.postDataJSON(), { email: false, push: true });
    await page.waitForFunction(() => document.querySelector("[role=switch]")?.getAttribute("aria-checked") === "false");
    assert.deepEqual(await audit(page), []);
    assert.deepEqual(problems, []);
    await close();
  });

  test("the overview says that ward refuses a key, and where to set another", async () => {
    const { page, close } = await open("");
    await page.getByText("ward refuses the key of Luminyra 控制台").waitFor();
    await page.getByText("Reports wait and nobody is told of them").waitFor();
    await close();
  });

  test("and the words they are told in cannot be changed", async () => {
    const { page, close } = await open("apps/77617264-0000-8000-8000-636f6e736f6c/templates");
    await page.getByText("bell words what it tells them").first().waitFor();
    assert.equal(await page.getByRole("button", { name: "New template" }).count(), 0);
    await close();
  });

  test("is there for someone without a role in bell, and nothing else is", async () => {
    const { page, problems, close } = await open("", {}, "guest");
    await page.getByRole("heading", { level: 1, name: "To-dos" }).waitFor();
    await page.getByText("山隅书店 有消息被举报").waitFor();
    assert.equal(await page.getByRole("navigation").count(), 0);
    assert.deepEqual(await audit(page), []);
    assert.deepEqual(problems, []);
    await close();
  });

  test("and the app they sign in to has no keys, and a ward key that reads", async () => {
    const { page, close } = await open("apps/77617264-0000-8000-8000-636f6e736f6c/settings");
    await page.getByText("So it has no keys").waitFor();
    await page.getByText("bell takes only a key that reads").waitFor();
    assert.equal(await page.getByRole("button", { name: "New key" }).count(), 0);
    await close();
  });
});

describe("an address of what is not there", { concurrency: 3 }, () => {
  for (const [address, title, why, link, to] of [
    [`${operators}/channels/sms`, "SMS is not available here", "by the inbox, email and push alone", "See the app's channels", `${operators}/channels`],
    [`${shop}/channels/pigeon`, "No such channel", "no channel named pigeon", "See the app's channels", `${shop}/channels`],
    [`${shop}/notifications/none`, "No such notification", "no notification none", "See the app's notifications", `${shop}/notifications`],
    [`${shop}/templates/none`, "No such template", "a template named none", "See the app's templates", `${shop}/templates`],
    ...["channels", "channels/sms", "notifications", "notifications/none", "templates", "templates/none", "settings", "preferences"].map((page) => [`apps/none/${page}`, "No such app", "bell does not serve none", "Go to the overview", ""]),
    // A to-do has no page of its own.
    ["todos/none", "Page not found", "", "", ""],
  ]) {
    test(`/${address} says so${link && ", and leads to the others"}`, async () => {
      const { page, problems, close } = await open(address);
      await page.getByRole("heading", { name: title }).waitFor();
      assert.equal(await page.locator("main [data-slot=skeleton], [data-slot=record] [data-slot=skeleton]").count(), 0);
      if (link) {
        await page.getByText(why).waitFor();
        await page.locator("main, [data-slot=record]").getByRole("link", { name: link }).click();
        await page.waitForURL(`${base}/#/${to}`);
      }
      assert.deepEqual(problems, []);
      await close();
    });
  }

  test("an app that somebody added meanwhile opens", async () => {
    const { page, close } = await open("");
    let asked = 0;
    await page.route("**/v1/admin/apps", async (route) => {
      const r = await route.fetch();
      const { apps } = await r.json();
      asked++;
      await route.fulfill({ response: r, json: { apps: asked === 1 ? apps.slice(1) : apps } });
    });
    await page.goto(`${base}/#/${shop}/channels/email`);
    await page.reload();
    await page.locator("[data-slot=record]").getByRole("heading", { name: "Email", exact: true }).waitFor();
    assert.ok(asked >= 2);
    await close();
  });

  test("a list of apps that cannot be read is no endless wait", async () => {
    const { page, close } = await open("");
    await page.route("**/v1/admin/apps", (route) => route.fulfill({ status: 500, json: { detail: "down" } }));
    for (const address of [`${shop}/channels/email`, `${shop}/templates/order.shipped`]) {
      await page.goto(`${base}/#/${address}`);
      await page.reload();
      await page.getByRole("alert").first().waitFor();
      assert.equal(await page.locator("main [data-slot=skeleton]").count(), 0);
    }
    await close();
  });
});

describe("setting up a channel", { concurrency: 3 }, () => {
  test("a password stays unless the mail server changes, and is never shown", async () => {
    const { page, close } = await open(`${shop}/channels/email`);
    const save = page.getByRole("button", { name: "Save and use" });
    assert.equal(await save.isDisabled(), true);
    await page.getByLabel("Sender").fill("Shop <shop@example.com>");
    const [kept] = await Promise.all([page.waitForRequest((r) => r.method() === "PUT"), save.click()]);
    assert.deepEqual(kept.postDataJSON().keepSecrets, ["password"]);
    assert.equal(kept.postDataJSON().revision, "4");
    assert.deepEqual(kept.postDataJSON().secrets, {});
    await page.getByLabel("Server and port").fill("smtp.elsewhere.example:587");
    await page.getByText("The server changed. Enter this again.").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByLabel("Password", { exact: false }).last().fill("typed-again");
    const [sent] = await Promise.all([page.waitForRequest((r) => r.method() === "PUT"), save.click()]);
    assert.deepEqual([sent.postDataJSON().keepSecrets, sent.postDataJSON().secrets], [[], { password: "typed-again" }]);
    await close();
  });

  test("what is missing is said, and nothing is sent", async () => {
    const { page, close } = await open(`${shop}/channels/wecom`);
    let puts = 0;
    page.on("request", (r) => r.method() === "PUT" && puts++);
    await page.getByLabel("Company ID").fill("ww1");
    await page.getByRole("button", { name: "Set up and turn on" }).click();
    await page.getByText("Fill this in.").first().waitFor();
    assert.equal(puts, 0);
    assert.deepEqual(await audit(page), []);
    await close();
  });

  test("a test says why it was not sent, and a new key is shown once", async () => {
    const { page, close } = await open(`${shop}/channels/email`);
    await page.getByRole("button", { name: "Send a test" }).click();
    await page.getByLabel("To", { exact: true }).fill("me@example.com");
    await page.getByRole("button", { name: "Send test" }).click();
    await page.getByText("The test was not sent.").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.goto(`${base}/#/${shop}/settings`);
    await page.getByRole("button", { name: "New key" }).click();
    await page.getByRole("dialog").getByLabel("Name").fill("shop-api");
    await page.getByRole("button", { name: "Create" }).click();
    await page.getByText("bk_look").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("button", { name: "I've saved it" }).click();
    await page.getByText("bk_look").waitFor({ state: "detached" });
    await close();
  });

  test("someone who may only read is offered no change", async () => {
    for (const address of [`${shop}/channels`, `${shop}/channels/email`, `${shop}/settings`]) {
      const { page, close } = await open(address, {}, "viewer");
      await page.waitForLoadState("networkidle");
      assert.equal(await page.getByRole("button", { name: /save|test|turn|roll|replace|revoke|new key|delete|version/i }).count(), 0, address);
      await close();
    }
  });
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("every control of the overview is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open("");
    await page.waitForLoadState("networkidle");
    let n = 0;
    for (; n < 150; n++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? "").trim() || e.tagName, seen };
      });
      if (!at) break;
      assert.ok(at.seen, `${at.name} shows the focus`);
    }
    assert.ok(n > 20 && n < 150, `the walk ends, after ${n}`);
    await close();
  });

  test("a failed delivery is sent again from where it failed, once that is confirmed", async () => {
    const { page, close } = await open(story);
    const resend = page.getByRole("button", { name: "Send again" }).first();
    await resend.focus();
    await page.keyboard.press("Enter");
    const dialog = page.locator("[data-nested]:is([role=alertdialog], [role=dialog])");
    await dialog.waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    await page.waitForFunction(() => /Send again/.test(document.activeElement?.textContent ?? ""));
    await close();
  });
});
