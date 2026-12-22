import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { call, newPerson, signIn, sound, watchErrors } from "./helpers";

// Portal runs beside Admin in development (scripts/dev.sh), its pages on their own Vite server.
const portal = "http://localhost:5182/";
// Drive is not built yet: a product of the test's own is recorded the way the installer records one.
const id = "e2e-portal";
const admin = (args: string[], input = "") => {
  const password = /^ADMIN_DB_PASSWORD=(.*)$/m.exec(readFileSync(".dev/env", "utf8"))![1]!.trim();
  return execFileSync(".dev/admin.exe", ["app", ...args], { input, stdio: ["pipe", "pipe", "pipe"], env: { ...process.env, DATABASE_URL: `postgres://riwaq_admin_app:${password}@127.0.0.1:15432/riwaq_admin?sslmode=disable` } });
};
const run = Date.now().toString(36);
// Inserted names are isolated with invisible direction marks, as in every message.
const named = (before: string, after = "") => new RegExp(`^${before}\u2068?${id}\u2069?${after}$`);

test.beforeAll(() => {
  try { admin(["remove", id]); } catch { /* not there */ }
  admin(["register", id, "1.0.0"], JSON.stringify({ url: `/${id}/`, needs: [] }));
});
test.afterAll(() => { try { admin(["remove", id]); } catch { /* already gone */ } });

const tile = (page: Page) => page.getByRole("list", { name: "Your apps" }).getByRole("link", { name: new RegExp(id) });

/** Portal reads Admin's directory every few seconds: a change shows after a reload or two. */
async function until(page: Page, path: string, check: () => Promise<unknown>) {
  await expect(async () => {
    await page.goto(new URL(path, portal).href);
    await check();
  }).toPass({ timeout: 30_000, intervals: [1_000, 2_000] });
}

test("Portal lists exactly the apps a person may open, and obeys every change in Admin", async ({ page, browser }) => {
  test.setTimeout(240_000);
  await signIn(page, "apps");
  const someone = await newPerson(page, browser, `e2e.portal.${run}@wahat.example`, "Portal");
  const me = someone.page, errors = watchErrors(me);
  const person = (await call<{ items: { id: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(`e2e.portal.${run}`)}`)).items[0]!.id;

  // Accepting the invitation leaves no session behind: the first visit signs in.
  await me.goto(portal);
  await me.locator("#kc-page-title").waitFor();
  await me.locator("#username").fill(someone.email);
  await me.locator("#password").fill(someone.password);
  await me.locator("#kc-login").click();
  // Admin learns of the new account and its name from the sign-in service, and Portal from Admin, within seconds.
  // Until then Portal says it doesn't know the account yet, never that it is suspended.
  await expect(me.getByRole("heading", { name: "No apps yet" }).or(me.getByRole("heading", { name: "Riwaq doesn’t know this account yet" }))).toBeVisible();
  await until(me, "/", async () => {
    await expect(me.getByRole("heading", { level: 1, name: "No apps yet" })).toBeVisible({ timeout: 1_000 });
    await expect(me.getByRole("button", { name: "Account" })).toContainText("Salem Portal", { timeout: 1_000 });
  });
  await sound(me, "portal-no-apps-en");

  // Given the app: it appears on the page that is open, and opening it goes to its address.
  await call(page, "PUT", `/apps/${id}/people/${person}`, { allow: true, until: null });
  await expect(tile(me)).toBeVisible({ timeout: 30_000 });
  await until(me, "/", () => expect(tile(me)).toBeVisible());
  await expect(me.getByRole("heading", { level: 1 })).toHaveText(/^Good (morning|afternoon|evening), \u2068?Salem\u2069?$/);
  const org = await me.evaluate(async () => (await (await fetch("/api/v1/me", { headers: { "X-Riwaq-Request": "1" } })).json()).organization as { nameEn: string; nameAr: string });
  expect(org.nameEn).toBe("Wahat Authority");
  await expect(me.getByText(org.nameEn, { exact: true })).toBeVisible();
  await sound(me, "portal-launcher-en");
  await tile(me).click();
  await me.waitForURL(`${portal}${id}/`);

  // Maintenance: still listed as such, and opening it says why it can't be opened.
  await call(page, "PUT", `/apps/${id}/state`, { state: "maintenance" });
  await until(me, `/open/${id}`, () => expect(me.getByRole("heading", { level: 1, name: named("", " is being maintained") })).toBeVisible());
  await sound(me, "portal-maintenance-en");
  await me.goto(portal);
  await expect(tile(me)).toContainText("Being maintained");

  // Turned off: gone from the launcher, refused when opened directly.
  await call(page, "PUT", `/apps/${id}/state`, { state: "off" });
  await until(me, "/", () => expect(me.getByRole("heading", { level: 1, name: "No apps yet" })).toBeVisible());
  await me.goto(`${portal}open/${id}`);
  await expect(me.getByRole("heading", { level: 1, name: named("You can’t open ") })).toBeVisible();
  await expect(me.getByText(named("", " is turned off."))).toBeVisible();
  await call(page, "PUT", `/apps/${id}/state`, { state: "on" });
  await until(me, "/", () => expect(tile(me)).toBeVisible());

  // Blocked by an administrator: gone, and refused.
  await call(page, "PUT", `/apps/${id}/people/${person}`, { allow: false, until: null });
  await until(me, "/", () => expect(me.getByRole("heading", { level: 1, name: "No apps yet" })).toBeVisible());
  await me.goto(`${portal}open/${id}`);
  await expect(me.getByText(named("You haven’t been given ", ". Ask your administrator."))).toBeVisible();
  await sound(me, "portal-denied-en");
  await call(page, "PUT", `/apps/${id}/people/${person}`, { allow: true, until: null });
  await until(me, "/", () => expect(tile(me)).toBeVisible());

  // Arabic, and the same page at phone width.
  await me.getByRole("button", { name: "العربية" }).click();
  await expect(me.locator("html")).toHaveAttribute("dir", "rtl");
  await expect(me.getByRole("heading", { level: 1 })).toHaveText(/^(صباح|مساء) الخير، \u2068?Salem\u2069?$/);
  await expect(me.getByText(org.nameAr, { exact: true })).toBeVisible();
  await sound(me, "portal-launcher-ar");
  await me.setViewportSize({ width: 390, height: 844 });
  await sound(me, "portal-launcher-ar-mobile");
  await me.goto(`${portal}account`);
  await expect(me.getByRole("heading", { level: 2, name: "إعدادات الحساب" })).toBeVisible();
  await sound(me, "portal-account-ar-mobile");
  await me.getByRole("group", { name: "اللغة" }).getByRole("button", { name: "English" }).click();
  await expect(me.getByRole("heading", { level: 2, name: "Account settings" })).toBeVisible();
  await expect(me.getByRole("textbox", { name: "Email" })).toHaveValue(someone.email);
  await expect(me.getByRole("button", { name: "Change" })).toBeVisible(); // a Riwaq password, not a directory's
  await sound(me, "portal-account-en-mobile");
  await me.setViewportSize({ width: 1440, height: 900 });
  await sound(me, "portal-account-en");

  // The API refuses a person Admin suspends, whatever their session says.
  await call(page, "POST", `/people/${person}/suspend`, { reason: "Portal test" });
  await expect(async () => {
    const st = await me.evaluate(async () => (await fetch("/api/v1/apps", { headers: { "X-Riwaq-Request": "1" } })).status);
    expect([401, 403]).toContain(st);
  }).toPass({ timeout: 30_000, intervals: [1_000] });
  await me.goto(portal);
  await expect(me.getByRole("heading", { name: "Your account is suspended" }).or(me.locator("#kc-page-title"))).toBeVisible();
  await expect(tile(me)).toHaveCount(0);
  expect(errors.filter((e) => !/status of (401|403)/.test(e))).toEqual([]);
  await someone.context.close();
});

test("signing out of Portal ends the session, and signing in again returns to Portal", async ({ browser }) => {
  test.setTimeout(120_000);
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const page = await context.newPage();
  const errors = watchErrors(page);
  await page.goto(portal);
  await page.locator("#kc-page-title").waitFor();
  const other = page.locator('a[href="#another"]');
  if (await other.isVisible()) await other.click();
  const owner = { email: "noura@wahat.example", password: readFileSync(".dev/owner-password", "utf8").trim() };
  await page.locator("#username").fill(owner.email);
  await page.locator("#password").fill(owner.password);
  await page.locator("#kc-login").click();
  // Admin is not listed (it is a core service), so the owner has nothing to launch yet.
  await expect(page.getByRole("heading", { level: 1, name: "No apps yet" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Account" })).toContainText("Noura");
  expect(page.url()).toBe(portal);

  // Admin opens with the same sign-in.
  await page.goto("http://localhost:5181/admin/");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.locator("#kc-page-title")).toHaveCount(0);

  await page.goto(portal);
  await page.getByRole("button", { name: "Account" }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await page.locator("#kc-page-title").waitFor();
  expect((await context.request.get(`${portal}api/v1/me`, { headers: { "X-Riwaq-Request": "1" } })).status()).toBe(401);
  expect(errors.filter((e) => !/status of 401/.test(e))).toEqual([]);
  await context.close();
});

test("a sign-in that does not come from Portal's own page is refused", async ({ request }) => {
  // Changing requests need Portal's own origin and header; the API needs a session.
  expect((await request.post(`${portal}auth/logout`, { headers: { Origin: "https://evil.example" } })).status()).toBe(403);
  expect((await request.get(`${portal}api/v1/apps`, { headers: { "X-Riwaq-Request": "1" } })).status()).toBe(401);
});
