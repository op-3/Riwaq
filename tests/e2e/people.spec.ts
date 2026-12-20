import { expect, test } from "@playwright/test";
import { owner, signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36); // Accounts stay in the development database, so each run uses new addresses.

test("an administrator adds, changes, suspends, deletes and restores a person", async ({ page }) => {
  const errors = watchErrors(page);
  const email = `dana.${run}@wahat.example`;
  await signIn(page);
  await sound(page, "people-en");

  await page.getByRole("button", { name: "Add person" }).click();
  const form = page.getByRole("dialog");
  await form.getByRole("button", { name: "Add person" }).click();
  await expect(form.getByText("Enter a complete email address")).toBeVisible();
  await sound(page, "people-add-errors-en");
  await form.getByLabel("First name").fill("Dana");
  await form.getByLabel("Last name").fill(`Khoury ${run}`);
  await form.getByLabel("Email").fill(email);
  await form.getByLabel("Job title").fill("Planner");
  await form.getByRole("button", { name: "Add person" }).click();
  await expect(form).toBeHidden();

  await page.getByRole("searchbox").fill(email);
  const row = page.getByRole("row", { name: new RegExp(email) });
  await expect(row).toContainText("Invited");
  await expect(page.getByRole("row")).toHaveCount(2);

  await row.getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  await form.getByLabel("Job title").fill("Lead planner");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();

  await row.getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Suspend account" }).click();
  await form.getByRole("button", { name: "Suspend account" }).click();
  await expect(form.getByText("This field is required")).toBeVisible();
  await form.getByLabel(/Reason/).fill("Extended leave");
  await expect(form.getByText("This field is required")).toBeHidden();
  // A refusal has to be readable and usable while the dialog is open.
  await page.route("**/suspend", (r) => r.fulfill({ status: 403, contentType: "application/problem+json", body: JSON.stringify({ title: "Forbidden", status: 403, code: "fresh_signin_required" }) }), { times: 1 });
  await form.getByRole("button", { name: "Suspend account" }).click();
  await form.getByRole("button", { name: "Sign in again" }).click({ trial: true });
  await sound(page, "people-suspend-en");
  await form.getByRole("button", { name: "Suspend account" }).click();
  await expect(row).toContainText("Suspended");

  await row.getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Delete account" }).click();
  await expect(form.getByRole("button", { name: "Delete account" })).toBeDisabled();
  await form.getByLabel(/to confirm/).fill(email);
  await form.getByRole("button", { name: "Delete account" }).click();
  await expect(page.getByText("No results match your filters")).toBeVisible();
  await sound(page, "people-none-en");
  await page.getByLabel("Status", { exact: true }).selectOption("deleted");
  await row.getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Restore account" }).click();
  await page.getByRole("button", { name: "Clear filters" }).click();
  await expect(page.getByRole("searchbox")).toHaveValue("");
  await page.getByRole("searchbox").fill(email);
  await expect(row).toContainText("Suspended");
  expect(errors).toEqual([]);
});

test("a visit without a session starts exactly one sign-in", async ({ page }) => {
  const logins: string[] = [];
  page.on("request", (r) => { if (new URL(r.url()).pathname === "/admin/auth/login") logins.push(r.url()); });
  await page.goto("people?status=active");
  await expect(page.locator("#username")).toBeVisible();
  expect(logins).toHaveLength(1);
  await page.locator("#username").fill(owner.email);
  await page.locator("#password").fill(owner.password);
  await page.locator("#kc-login").click();
  await expect(page).toHaveURL(/\/admin\/people\?status=active$/); // Back to where they were going.
});

test("Arabic and phone layouts", async ({ page }) => {
  await signIn(page);
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { name: "المستخدمون", level: 1 })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await sound(page, "people-ar");
  await page.getByRole("button", { name: "إضافة مستخدم" }).click();
  await sound(page, "people-add-ar");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "people-ar-phone");
  for (const menu of await page.getByRole("button", { name: /إجراءات/ }).all()) {
    const box = (await menu.boundingBox())!; // Reachable without scrolling sideways. The list itself may be long.
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(390);
  }
  await page.reload(); // The language is remembered.
  await expect(page.getByRole("heading", { name: "المستخدمون", level: 1 })).toBeVisible();

  await page.getByRole("button", { name: "حسابك" }).click();
  await page.getByRole("menuitem", { name: "تسجيل الخروج" }).click();
  await expect(page.locator("#password")).toBeVisible();
  await page.goto("people");
  await expect(page.locator("#password")).toBeVisible(); // The shared session has ended too.
});
