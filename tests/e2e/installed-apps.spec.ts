import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { call, newPerson, signIn, sound, watchErrors } from "./helpers";

// A product of the test's own, recorded with the backend's `app` command, so that the test does not depend on which
// products this installation has. It is removed again afterwards.
const id = "e2e-notes";
const admin = (args: string[], input = "") => {
  const password = /^ADMIN_DB_PASSWORD=(.*)$/m.exec(readFileSync(".dev/env", "utf8"))![1]!.trim();
  return execFileSync(".dev/admin.exe", ["app", ...args], { input, stdio: ["pipe", "pipe", "pipe"], env: { ...process.env, DATABASE_URL: `postgres://riwaq_admin_app:${password}@127.0.0.1:15432/riwaq_admin?sslmode=disable` } });
};
const run = Date.now().toString(36);
// Names and numbers that the interface puts into a sentence are wrapped in invisible direction marks.
const safe = (v: string) => v.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const x = (text: string, ...put: (string | number)[]) => new RegExp(text.split("{}").map(safe).reduce((all, part, i) => `${all}\u2068?${safe(String(put[i - 1]))}\u2069?${part}`));

test.beforeAll(() => {
  try { admin(["remove", id]); } catch { /* not there */ }
  admin(["register", id, "0.3.0"], JSON.stringify({ url: "/notes/", needs: [{ id: "admin", version: "0.0" }, { id: "postgresql", version: "" }, { id: "e2e-missing", version: "1.0" }] }));
});
test.afterAll(() => { try { admin(["remove", id]); } catch { /* already gone */ } });

test("the installer's command refuses what is not an app", () => {
  expect(() => admin(["register", "../etc", "1.0"], "{}")).toThrow();
  expect(() => admin(["register", "e2e-bad", "1.0"], JSON.stringify({ url: "https://elsewhere.example/" }))).toThrow();
  expect(() => admin(["register", "e2e-bad", "1.0"], JSON.stringify({ url: "/x/", run: "anything" }))).toThrow(); // unknown fields
  expect(() => admin(["remove", "admin"])).toThrow(); // a core service
});

test("an administrator decides who can open an installed app", async ({ page, browser }) => {
  test.setTimeout(120_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  const someone = await newPerson(page, browser, `e2e.notes.${run}@wahat.example`, "Reader");
  await someone.context.close();
  const who = new RegExp(`e2e\\.notes\\.${run}`);
  await page.reload();

  // The list: the installed app, and the core services that can't be closed.
  await expect(page.getByRole("heading", { level: 1, name: "Apps" })).toBeVisible();
  await expect(page.getByRole("row", { name: /Riwaq Admin/ })).toContainText("On");
  // The version the sign-in service reports itself (Admin asks it once it answers).
  await expect(page.getByRole("row", { name: /Riwaq SSO/ })).toContainText(/\d+\.\d+\.\d+/);
  await expect(page.getByText("The state of each service, and processor and memory use, are in Monitoring.")).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: id })).toBeVisible();
  await sound(page, "installed-apps-en");

  // A core service: no access list, no switch.
  await page.getByRole("row", { name: /Riwaq Admin/ }).getByRole("link").click();
  await expect(page.getByRole("heading", { level: 1, name: "Riwaq Admin" })).toBeVisible();
  await expect(page.getByText(x("{} is a core service. It can’t be turned off, and it has no access list.", "Riwaq Admin"))).toBeVisible();
  await expect(page.getByRole("link", { name: "Access", exact: true })).toHaveCount(0);
  await expect(call(page, "PUT", "/apps/admin/state", { state: "off" })).rejects.toThrow(/409.*core_app/);
  await expect(call(page, "PUT", `/apps/sso/people/00000000-0000-7000-8000-000000000000`, { allow: false, until: null })).rejects.toThrow(/409.*core_app/);
  await page.goto("apps");

  // The installed app.
  await page.getByRole("link", { name: new RegExp(`^Manage\\s*${id}$`) }).click();
  await expect(page.getByRole("heading", { level: 1, name: id })).toBeVisible();
  const needs = page.locator("section, div").filter({ has: page.getByRole("heading", { level: 2, name: "Needs" }) }).last();
  await expect(needs.getByRole("listitem").filter({ hasText: "Riwaq Admin" }).getByRole("img", { name: "Met" })).toBeVisible();
  await expect(needs.getByRole("listitem").filter({ hasText: "PostgreSQL" })).toContainText("Not checked");
  await expect(needs.getByRole("listitem").filter({ hasText: "e2e-missing" })).toContainText("Not checked"); // not installed
  await sound(page, "installed-app-overview-en");

  // Nobody can open it until someone is given access.
  await page.getByRole("link", { name: "Access", exact: true }).click();
  await expect(page.getByText(x("No group gives access to {}.", id))).toBeVisible();
  await expect(page.getByText(x("{} people can open {} right now.", 0, id))).toBeVisible();
  await page.getByRole("button", { name: "Add group" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: "Add group" })).toBeDisabled();
  await dialog.getByLabel("Group").selectOption({ label: "All staff" });
  await dialog.getByRole("button", { name: "Add group" }).click();
  await expect(page.getByRole("row", { name: /All staff/ })).toContainText("Full use");
  const everyone = (await call<{ people: number }>(page, "GET", `/apps/${id}`)).people;
  expect(everyone).toBeGreaterThan(1);
  await expect(page.getByText(x("{} people can open {} right now.", everyone.toLocaleString("en"), id))).toBeVisible();

  // One person is kept out. Their own setting wins over the group.
  await page.getByRole("button", { name: "Add person" }).click();
  await dialog.getByRole("searchbox").fill(someone.email);
  await dialog.getByRole("button", { name: who }).click();
  await dialog.getByRole("group", { name: "Access" }).getByRole("button", { name: "Blocked" }).click();
  await expect(dialog.getByLabel("Until (optional)")).toHaveCount(0); // a block has no end date
  await dialog.getByRole("button", { name: "Add person" }).click();
  await expect(page.getByRole("row", { name: who })).toContainText("Blocked");
  await expect(page.getByText(x("{} people can open {} right now.", (everyone - 1).toLocaleString("en"), id))).toBeVisible();
  await sound(page, "installed-app-access-en");

  // Access that ended yesterday can't be given.
  await page.getByRole("row", { name: who }).getByRole("button", { name: /^Remove the setting for / }).click();
  await expect(page.getByText("Setting removed")).toBeVisible();
  await page.getByRole("button", { name: "Add person" }).click();
  await dialog.getByRole("searchbox").fill(someone.email);
  await dialog.getByRole("button", { name: who }).click();
  await dialog.getByLabel("Until (optional)").fill(new Date(Date.now() - 2 * 86_400_000).toISOString().slice(0, 10));
  await dialog.getByRole("button", { name: "Add person" }).click();
  await expect(dialog.getByText("Choose a date in the future")).toBeVisible();
  const day = new Date(Date.now() + 5 * 86_400_000);
  await dialog.getByLabel("Until (optional)").fill(`${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`);
  await dialog.getByRole("button", { name: "Add person" }).click();
  await expect(page.getByRole("row", { name: who })).toContainText("Full use");
  await expect(page.getByRole("row", { name: who })).toContainText("Until ");

  // The group switched off: only the person with their own access is left.
  await page.getByRole("switch", { name: x("Access for {}", "All staff") }).click();
  await expect(page.getByRole("row", { name: /All staff/ })).toContainText("No access");
  await expect(page.getByText(x("{} person can open {} right now.", 1, id))).toBeVisible();

  // Arabic, and at phone width.
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await expect(page.getByText(x("يستطيع مستخدم واحد فتح {} الآن.", id))).toBeVisible();
  await sound(page, "installed-app-access-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole("row", { name: who }).getByRole("switch")).toBeInViewport(); // a long address must not push it out
  await sound(page, "installed-app-access-ar-phone");
  await page.goto("apps");
  await expect(page.getByRole("heading", { level: 1, name: "التطبيقات" })).toBeVisible();
  await sound(page, "installed-apps-ar-phone");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "حسابك" }).click();
  await page.getByRole("menuitem", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "ltr");

  // Maintenance, then off. The dialog says how many people it concerns.
  await page.goto(`apps/${id}`);
  await page.getByRole("switch", { name: "Maintenance mode" }).click();
  await expect(page.getByText("Maintenance mode is on")).toBeVisible();
  await expect(page.getByRole("heading", { level: 1 }).locator("..")).toContainText("Maintenance");
  await page.getByRole("switch", { name: "Maintenance mode" }).click();
  await expect(page.getByText("Maintenance mode is off")).toBeVisible();
  await page.getByRole("button", { name: "Turn off", exact: true }).click();
  await expect(dialog).toContainText(x("{} person loses access until you turn it back on. Nothing is deleted.", 1));
  await sound(page, "installed-app-turn-off-en");
  await dialog.getByRole("button", { name: x("Turn off {}", id) }).click();
  await expect(page.getByText(x("{} is turned off", id))).toBeVisible();
  await expect(page.getByRole("switch", { name: "Maintenance mode" })).toBeDisabled();
  await page.goto("apps");
  await expect(page.getByRole("link", { name: x("Open {}", id) })).toHaveCount(0); // no way in is offered while it is off
  await page.getByRole("link", { name: new RegExp(`^Manage\\s*${id}$`) }).click();
  await page.getByRole("button", { name: "Turn on", exact: true }).click();
  await expect(page.getByText(x("{} is on", id))).toBeVisible();

  // Every change is in the audit log.
  await page.goto("audit");
  for (const action of ["Turned an app on or off", "Changed who can open an app"]) await expect(page.getByRole("row").filter({ hasText: action }).first()).toBeVisible();
  expect(errors).toEqual([]);
});
