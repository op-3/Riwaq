import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);

test("an administrator edits the organization and builds its departments", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "organization");
  await expect(page.getByRole("heading", { name: "Information" })).toBeVisible();
  const form = page.getByRole("dialog");
  await page.getByRole("button", { name: "Edit details" }).click();
  await form.getByLabel("Name in English").fill("");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByText("This field is required")).toBeVisible();
  await form.getByLabel("Name in English").fill("Wahat Authority");
  await form.getByLabel("Legal name").fill("Wahat Authority for Urban Services");
  await form.getByLabel("Storage quota").fill("12288");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  await expect(page.getByText("12 TB")).toBeVisible();
  await sound(page, "organization-en");

  await page.getByRole("link", { name: "Departments" }).click();
  const add = async (en: string, ar: string, parent?: string, manager?: string) => {
    await page.getByRole("button", { name: "Add department" }).click();
    await form.getByLabel("Name in English").fill(en);
    await form.getByLabel("Name in Arabic").fill(ar);
    if (parent) await form.getByLabel("Parent department").selectOption({ label: parent });
    if (manager) {
      await form.getByRole("searchbox").fill(manager);
      await form.getByRole("button", { name: new RegExp(manager) }).click();
    }
    await form.getByRole("button", { name: "Add department" }).click();
    await expect(form).toBeHidden();
  };
  await add(`Planning ${run}`, `التخطيط ${run}`, undefined, "noura@wahat");
  await add(`Surveys ${run}`, `المساحة ${run}`, `Planning ${run}`);
  await add(`Finance ${run}`, `المالية ${run}`);
  const row = (name: string) => page.getByRole("row", { name: new RegExp(`${name} ${run}`) });
  await expect(row("Planning")).toContainText("1 sub-department");
  await expect(row("Planning")).toContainText("Noura");

  // Search ignores Arabic letter forms.
  await page.getByRole("searchbox").fill(`الماليه ${run}`);
  await expect(row("Planning")).toBeHidden();
  await expect(row("Finance")).toBeVisible();
  await page.getByRole("searchbox").fill("");
  await expect(row("Surveys")).toBeVisible();
  await sound(page, "departments-en");

  // A department in use stays, and cannot move below itself.
  await row("Planning").getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  await expect(form.getByLabel("Parent department").getByRole("option", { name: `Finance ${run}` })).toBeAttached();
  await expect(form.getByLabel("Parent department").getByRole("option", { name: `Surveys ${run}` })).not.toBeAttached();
  await form.getByRole("button", { name: "Cancel" }).click();
  await row("Planning").getByRole("button", { name: /Actions/ }).click();
  await page.getByRole("menuitem", { name: "Delete department" }).click();
  await form.getByRole("button", { name: "Delete department" }).click();
  await expect(form.getByText("Sub-departments, groups or roles still use this department.")).toBeVisible();
  await form.getByRole("button", { name: "Cancel" }).click();

  await page.getByRole("link", { name: "Structure" }).click();
  await expect(page.getByRole("button", { name: new RegExp(`Surveys ${run}`) })).toBeVisible();
  await sound(page, "structure-en");
  await page.getByRole("button", { name: "Zoom out" }).click();
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("button", { name: new RegExp(`المساحة ${run}`) })).toBeVisible();
  await sound(page, "structure-ar");
  await page.getByRole("link", { name: "نظرة عامة" }).last().click(); // the tab; the rail has an Overview of its own, earlier in the page
  await expect(page.getByRole("heading", { name: "المعلومات" })).toBeVisible();
  await sound(page, "organization-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "organization-ar-phone");
  await page.getByRole("link", { name: "الإدارات" }).click();
  await expect(row("المالية")).toBeVisible();
  await sound(page, "departments-ar-phone");
  await page.setViewportSize({ width: 1440, height: 900 });

  for (const name of ["المساحة", "التخطيط", "المالية"]) {
    await row(name).getByRole("button", { name: /إجراءات/ }).click();
    await page.getByRole("menuitem", { name: "حذف الإدارة" }).click();
    await form.getByRole("button", { name: "حذف الإدارة" }).click();
    await expect(form).toBeHidden();
    await expect(row(name)).toBeHidden();
  }
  expect(errors).toEqual([]);
});
