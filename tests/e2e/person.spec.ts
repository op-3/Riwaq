import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);

test("a person's page explains their access and changes the account", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.getByRole("searchbox").fill("noura@wahat");
  await page.getByRole("link", { name: /Noura/ }).click();
  await expect(page.getByRole("heading", { name: "Noura Al-Harbi", level: 1 })).toBeVisible();
  await expect(page.getByRole("link", { name: "Super administrator" })).toBeVisible();
  await expect(page.getByRole("link", { name: "All staff" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Suspend account" })).toBeHidden(); // Their own account.
  await sound(page, "person-en");
  await page.getByRole("link", { name: "Access" }).click();
  await expect(page.getByRole("row", { name: /Backup/ })).toContainText("Super administrator");
  await sound(page, "person-access-en");
  await page.getByRole("link", { name: "Activity", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Activity" })).toBeVisible();

  await page.getByRole("link", { name: "People" }).first().click();
  await page.getByRole("button", { name: "Add person" }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel("First name").fill("Huda");
  await form.getByLabel("Last name").fill(`Saif ${run}`);
  await form.getByLabel("Email").fill(`huda.${run}@wahat.example`);
  await form.getByRole("button", { name: "Add person" }).click();
  await expect(form).toBeHidden();
  await page.getByRole("searchbox").fill(`huda.${run}`);
  await page.getByRole("link", { name: /Huda/ }).click();
  await page.getByRole("button", { name: "Suspend account" }).click();
  await form.getByLabel(/Reason/).fill("Extended leave");
  await form.getByRole("button", { name: "Suspend account" }).click();
  await expect(page.getByText("Reason: ")).toContainText("Extended leave");
  await page.getByRole("button", { name: "Reactivate account" }).click();
  await expect(page.getByRole("button", { name: "Suspend account" })).toBeVisible();
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("link", { name: "الملخص" })).toBeVisible();
  await sound(page, "person-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "person-ar-phone");
  expect(errors).toEqual([]);
});
