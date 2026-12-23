import { execFileSync } from "node:child_process";
import { expect, test, type Browser, type Page } from "@playwright/test";
import { admin, setUpTwoStep } from "./administrator";
import { api, env, guest, openAdmin, seesOther, setMedia, site, startMeeting, watch } from "./meetings";

// Meet as its administrators run it, on the installed server: supervised viewing with a second person's approval, the
// live pages, and the app's life: turned off, turned on, removed and installed again with its data kept.
test.use({ storageState: env("RIWAQ_SESSION") });
test.describe.configure({ mode: "serial" });
const A = "/admin/api/v1", password = "a quiet harbour at noon 5";
const shot = (page: Page, name: string) => page.screenshot({ path: `${env("RIWAQ_SESSION")}-${name}.png` });

async function call(page: Page, method: string, path: string, body?: unknown) {
  const r = await api(page, method, A + path, body);
  expect(r.status, `${method} ${path}: ${JSON.stringify(r.body)}`).toBeLessThan(300);
  return r.body;
}

/** The Agent's work, followed to its end. Admin itself may be started again on the way. */
async function done(page: Page, id: string) {
  let last = "";
  await expect(async () => {
    const op = await api(page, "GET", `${A}/agent/operations/${id}`);
    last = op.body?.state ?? "";
    expect(["done", "failed"]).toContain(last);
  }).toPass({ timeout: 8 * 60_000, intervals: [3_000] });
  expect(last, JSON.stringify((await api(page, "GET", `${A}/agent/operations/${id}`)).body)).toBe("done");
}

/** The link in the newest message to an address, from the mail server that install-test.sh runs beside Riwaq. */
async function invitation(to: string) {
  const mail = (path: string) => JSON.parse(execFileSync("docker", ["exec", env("RIWAQ_TEST_SERVER"), "docker", "exec", "riwaq-test-mail", "wget", "-qO-", `http://127.0.0.1:8025/api/v1/${path}`], { encoding: "utf8" }));
  let link = "";
  await expect(async () => {
    const m = mail("messages").messages.find((x: { To: { Address: string }[] }) => x.To.some((t) => t.Address === to));
    link = /https:\/\/[^\s)>\]]+/.exec(mail(`message/${m.ID}`).Text)![0];
  }).toPass({ timeout: 60_000 });
  return link;
}

/** Somebody new, who takes the account from the invitation, names themselves and chooses a password. */
async function person(boss: Page, browser: Browser, first: string, last: string) {
  const email = `${first.toLowerCase()}.${Date.now().toString(36)}@wahat.example`;
  await call(boss, "POST", "/invitations", { emails: [email], departmentId: null, groupId: null, days: 7 });
  const page = await (await browser.newContext({ storageState: { cookies: [], origins: [] } })).newPage();
  await page.goto(await invitation(email));
  await page.getByRole("link", { name: "Continue" }).click();
  for (let step = 0; step < 2; step++) {
    await expect(page.locator("form")).toBeVisible();
    if (await page.locator("#password-new").count()) {
      await page.locator("#password-new").fill(password);
      await page.locator("#password-confirm").fill(password);
    } else {
      await page.locator("#firstName").fill(first);
      await page.locator("#lastName").fill(last);
    }
    await page.locator('form [type="submit"]').first().click();
    await page.waitForLoadState();
  }
  await expect(page.getByRole("heading", { name: "Your account is ready" })).toBeVisible();
  const { items } = await call(boss, "GET", "/people") as { items: { id: string; email: string }[] };
  return { page, email, id: items.find((x) => x.email === email)!.id };
}

async function signIn(p: Page, email: string) {
  await p.goto(`${site}/admin/meet/live`);
  await p.locator("#username").fill(email);
  await p.locator("#password").fill(password);
  await p.locator("#kc-login").click();
  await setUpTwoStep(p); // the sign-in rules ask it of everybody with a role
  await p.waitForURL(`${site}/admin/**`);
}

test("supervisors watch only with a second person's approval, and everybody in the meeting is told", async ({ page, browser }) => {
  await openAdmin(page);
  await call(page, "PUT", "/settings/mail", { host: "riwaq-test-mail", port: 1025, security: "none", username: "", password: null, fromAddress: "riwaq@wahat.example", fromName: "Wahat" });
  const khalid = await person(page, browser, "Khalid", "Nasser"), mariam = await person(page, browser, "Mariam", "Saleh");
  const { roleId } = await call(page, "GET", "/meet/supervision");
  for (const p of [khalid, mariam]) await call(page, "POST", "/role-assignments", { roleId, userId: p.id, groupId: null, departmentId: null, endsAt: null, reason: "Internal audit" });
  await call(page, "PUT", "/meet/supervision", { enabled: true, minutes: 15, departments: [] });
  await setMedia(page, { allowed: ["direct", "sfu"], default: "auto" });

  const host = await page.context().newPage();
  const code = await startMeeting(host), omar = await guest(browser, host, code, "Omar");
  await Promise.all([seesOther(host), seesOther(omar)]);

  await signIn(khalid.page, khalid.email);
  await signIn(mariam.page, mariam.email);
  await khalid.page.getByRole("link", { name: /Noura\W*s meeting/ }).first().click();
  await expect(khalid.page.getByRole("table", { name: "People and connections" }).getByText("Omar")).toBeVisible();
  await khalid.page.getByRole("button", { name: "Watch with supervisor access" }).click();
  await khalid.page.getByLabel("Reason").fill("Yearly review");
  await khalid.page.getByRole("button", { name: "Ask for approval" }).click();
  await expect(khalid.page.getByRole("button", { name: "Cancel request" })).toBeVisible();
  // One's own request can't be approved by oneself: only the other supervisor is asked.
  await mariam.page.goto(khalid.page.url());
  await expect(mariam.page.getByRole("dialog")).toContainText("Yearly review");
  await shot(mariam.page, "supervision-decide");
  await mariam.page.getByRole("button", { name: "Approve" }).click();

  const tab = khalid.page.context().waitForEvent("page");
  await khalid.page.getByRole("button", { name: /^Start/ }).click({ timeout: 20_000 });
  const viewer = await tab;
  await seesOther(viewer);
  for (const p of [host, omar]) await expect(p.getByText(/Supervisor \W*Khalid Nasser\W* is watching/).first()).toBeVisible();
  await shot(viewer, "supervision-watching");
  await shot(host, "supervision-told");
  // The administrator's page of the meeting, as it is now, in both languages.
  await page.goto(khalid.page.url());
  await expect(page.getByRole("table", { name: "People and connections" }).getByText("Omar")).toBeVisible();
  await shot(page, "admin-live-meeting");
  await viewer.getByRole("button", { name: "Stop watching" }).click();
  for (const p of [host, omar]) await expect(p.getByText(/Supervisor \W*Khalid Nasser\W* is watching/)).toHaveCount(0);

  // Turned off while it runs: people are told, and the door says so afterwards.
  await openAdmin(page);
  await call(page, "PUT", "/apps/meet/state", { state: "off" });
  await expect(omar.getByText(/Meet is being turned off/)).toBeVisible({ timeout: 30_000 });
  await shot(omar, "closing-notice");
  await page.goto(`${site}/`);
  await expect(page.getByRole("link", { name: /^Drive\b/ })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByRole("link", { name: /^Meet\b/ })).toHaveCount(0, { timeout: 60_000 });
  await openAdmin(page);
  await call(page, "PUT", "/apps/meet/state", { state: "on" });
});

test("a failed Meet is shown in Portal, and repaired from Admin", async ({ page }) => {
  await openAdmin(page);
  await page.goto(`${site}/`);
  await expect(page.getByRole("link", { name: /^Meet\b/ })).toBeVisible({ timeout: 60_000 });
  const docker = (...a: string[]) => execFileSync("docker", ["exec", env("RIWAQ_TEST_SERVER"), "docker", ...a]);
  docker("rm", "-f", "riwaq-meet-1"); // worse than stopped: nothing is left to start
  await expect(page.getByText(/^\W*Meet\W* isn.t responding$/)).toBeVisible({ timeout: 120_000 });
  await expect(page.getByText("Your files are safe", { exact: false })).toHaveCount(0);
  await shot(page, "meet-unavailable");
  await page.goto(`${site}/open/meet`);
  await expect(page.getByRole("heading", { name: /Meet\W* isn.t responding/ })).toBeVisible({ timeout: 60_000 });

  await openAdmin(page);
  await page.goto(`${site}/admin/apps/meet`);
  await page.getByRole("button", { name: "More actions" }).or(page.getByRole("button", { name: "More", exact: true })).first().click();
  await page.getByRole("menuitem", { name: "Repair" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Repair" }).click();
  await page.waitForURL(/\/monitoring\/agent\/operations\//);
  await done(page, page.url().split("/").at(-1)!);
  await shot(page, "meet-repaired");
  await page.goto(`${site}/`);
  await expect(page.getByRole("link", { name: /^Meet\b/ })).toBeVisible({ timeout: 120_000 });
  await openAdmin(page);
  for (const a of (await call(page, "GET", "/app-center")).apps) if (["meet", "meet-media", "meet-recording"].includes(a.id)) expect(a.installed, a.id).toBe(true);
});

test("Meet is removed and installed again, and its meetings are still there", async ({ page }) => {
  const history = async () => {
    await page.goto(`${site}/meet/history`);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    return ((await api(page, "GET", "/meet/api/v1/history")).body.items as { sessionId: string }[]).map((x) => x.sessionId);
  };
  // Who may use an app is forgotten with it, so access is given again.
  const access = async () => {
    await openAdmin(page);
    const { items } = await call(page, "GET", "/people") as { items: { id: string; email: string }[] };
    await call(page, "PUT", `/apps/meet/people/${items.find((x) => x.email === admin.email)!.id}`, { allow: true, until: null });
  };
  await access();
  let before: string[] = [];
  await expect(async () => { before = await history(); }).toPass({ timeout: 60_000 });
  expect(before.length).toBeGreaterThan(0);
  await openAdmin(page);
  const remove = await call(page, "POST", "/app-center/meet/remove", { deleteData: false, backup: false, key: crypto.randomUUID() });
  await done(page, remove.id);
  const center = await call(page, "GET", "/app-center");
  for (const a of center.apps) expect(a.installed, a.id).toBe(a.id === "drive");
  await page.goto(`${site}/admin/meet/live`);
  await shot(page, "meet-absent");
  await openAdmin(page);
  const install = await call(page, "POST", "/app-center/meet/install", { key: crypto.randomUUID(), host: "", with: ["meet-media", "meet-recording"], mediaAddress: env("RIWAQ_MEDIA_IP"), backup: false });
  await done(page, install.id);
  await access();
  await expect(async () => expect(await history()).toEqual(before)).toPass({ timeout: 120_000 });
});
