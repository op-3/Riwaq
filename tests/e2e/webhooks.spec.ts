import { expect, test } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
type Hooks = { items: { id: string; name: string; enabled: boolean }[] };

test("an administrator adds a webhook, tests it, replaces its secret and removes it", async ({ page }) => {
  test.setTimeout(120_000);
  const errors = watchErrors(page);
  await signIn(page, "");
  for (const w of (await call<Hooks>(page, "GET", "/settings/webhooks")).items) if (w.name.startsWith("E2E ")) await call(page, "DELETE", `/settings/webhooks/${w.id}`);

  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Settings" }).click();
  await page.getByRole("link", { name: "Integrations" }).click();
  await expect(page.getByRole("link", { name: /Email server/ })).toBeVisible();

  // Only HTTPS is accepted, and at least one event.
  const name = `E2E desk ${run}`;
  await page.getByRole("button", { name: "Add webhook" }).click();
  const form = page.getByRole("dialog", { name: "Add webhook" });
  await form.getByLabel("Name").fill(name);
  await form.getByLabel("Address").fill("http://desk.wahat.example/riwaq");
  await form.getByRole("button", { name: "Add webhook" }).click();
  await expect(form.getByText("The address must start with https://")).toBeVisible();
  await expect(form.getByText("This field is required")).toBeVisible();
  // This machine is never posted to, which the test uses to see a failure without sending anything anywhere.
  await form.getByLabel("Address").fill("https://127.0.0.1:9/riwaq");
  await form.getByRole("checkbox", { name: "An account is locked" }).check();
  await form.getByRole("button", { name: "Add webhook" }).click();
  const shown = page.getByRole("dialog", { name: "Signing secret" });
  const secret = (await shown.getByLabel("Signing secret").innerText()).trim();
  expect(secret).toMatch(/^whsec_[A-Za-z0-9_-]{43}$/);
  await sound(page, "webhook-secret-en");
  await shown.getByRole("button", { name: "Done" }).click();
  const row = page.getByRole("row").filter({ hasText: name });
  await expect(row).toContainText("Account locked");
  await expect(row).toContainText("Nothing sent yet");
  expect(JSON.stringify(await call(page, "GET", "/settings/webhooks"))).not.toContain("whsec_");

  // A test post, and what became of it.
  await row.getByRole("link").click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText(name);
  await page.getByRole("button", { name: "Send test" }).click();
  const recent = page.getByRole("region", { name: "Recent deliveries" });
  await expect(recent.getByRole("listitem")).toHaveCount(1);
  await expect(recent.getByRole("listitem")).toContainText("test");
  await expect(recent.getByRole("listitem")).toContainText("Address not allowed", { timeout: 30_000 });
  await expect(recent.getByRole("listitem")).toContainText("next try");
  await expect(page.getByText("Retrying", { exact: true })).toBeVisible();
  await sound(page, "webhook-en");

  // The secret can be shown again, and replaced.
  await page.getByRole("button", { name: "Show" }).click();
  await expect(shown.getByLabel("Signing secret")).toHaveText(secret);
  await shown.getByRole("button", { name: "Done" }).click();
  await page.getByRole("button", { name: "Replace" }).click();
  await page.getByRole("dialog", { name: "Replace the signing secret?" }).getByRole("button", { name: "Replace" }).click();
  const replaced = (await shown.getByLabel("Signing secret").innerText()).trim();
  expect(replaced).toMatch(/^whsec_/);
  expect(replaced).not.toBe(secret);
  await shown.getByRole("button", { name: "Done" }).click();

  // Changing what it asks for.
  await page.getByRole("checkbox", { name: "Sign-ins to an account fail repeatedly" }).check();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "Integrations" }).first().click();
  await expect(row).toContainText("Account locked, Repeated failed sign-ins");
  await expect(row).toContainText("Address not allowed");
  await sound(page, "integrations-en");
  await row.getByRole("switch").click();
  await expect(page.getByText(/is off/)).toBeVisible();
  expect((await call<Hooks>(page, "GET", "/settings/webhooks")).items.find((w) => w.name === name)!.enabled).toBe(false);

  const audit = JSON.stringify(await call(page, "GET", `/audit?search=${encodeURIComponent(name)}`));
  for (const action of ["webhook.create", "webhook.secret_view", "webhook.secret_new", "webhook.update"]) expect(audit).toContain(action);
  expect(audit).not.toContain(secret.slice(6));
  expect(audit).not.toContain(replaced.slice(6));

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("button", { name: "إضافة webhook" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "integrations-ar-phone");
  await row.getByRole("link").click();
  await expect(page.getByRole("region", { name: "آخر الإرسالات" })).toBeVisible();
  await sound(page, "webhook-ar-phone");

  await page.getByRole("button", { name: "إزالة الـ webhook" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "إزالة الـ webhook" }).click();
  await expect(page.getByRole("button", { name: "إضافة webhook" })).toBeVisible();
  expect((await call<Hooks>(page, "GET", "/settings/webhooks")).items.find((w) => w.name === name)).toBeUndefined();
  expect(errors).toEqual([]);
});
