import { expect, test, type Page } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);

/** Calls the API with the session of the page, for records that a test needs but does not test. */
const post = (page: Page, path: string, body: unknown) =>
  page.evaluate(async ([p, b]) => {
    const r = await fetch(`/admin/api/v1${p}`, { method: "POST", headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: JSON.stringify(b) });
    if (!r.ok) throw new Error(`${p}: ${r.status} ${await r.text()}`);
  }, [path, body] as const);

test("an administrator creates a group, changes its members and deletes it", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await post(page, "/people", { firstName: "Sami", lastName: `Odeh ${run}`, email: `sami.${run}@wahat.example`, jobTitle: "Surveyor", departmentId: null });

  await page.getByRole("link", { name: "Groups" }).click();
  await expect(page.getByRole("link", { name: /All staff/ })).toBeVisible();
  await page.getByRole("button", { name: "New group" }).click();
  const form = page.getByRole("dialog");
  await form.getByRole("button", { name: "Create group" }).click();
  await expect(form.getByText("This field is required")).toBeVisible();
  await form.getByLabel("Name", { exact: true }).fill(`Tender ${run}`);
  await form.getByLabel("Description").fill("Reviews supplier offers");
  await form.getByRole("searchbox").first().fill("noura");
  await form.getByRole("button", { name: /noura@wahat/ }).click();
  await sound(page, "group-create-en");
  await form.getByRole("button", { name: "Create group" }).click();
  await expect(form).toBeHidden();
  await sound(page, "groups-en");

  await page.getByRole("link", { name: new RegExp(`Tender ${run}`) }).click();
  await expect(page.getByRole("row", { name: /noura@wahat/ })).toContainText("Manager");
  await page.getByRole("button", { name: "Add members" }).click();
  await form.getByRole("searchbox").fill(`sami.${run}`);
  await form.getByRole("button", { name: new RegExp(`sami.${run}`) }).click();
  await form.getByRole("button", { name: "Add members" }).click();
  await expect(form).toBeHidden();
  const sami = page.getByRole("row", { name: new RegExp(`sami.${run}`) });
  await expect(sami).toContainText("Member");
  await page.getByRole("switch", { name: "Can request more" }).click();
  await expect(page.getByRole("switch", { name: "Can request more" })).toBeChecked();
  await sound(page, "group-en");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "group-en-phone");
  await page.setViewportSize({ width: 1440, height: 900 });
  await sami.getByRole("button", { name: /Remove/ }).click();
  await expect(sami).toBeHidden();

  await page.getByRole("button", { name: "Delete group" }).click();
  await form.getByRole("button", { name: "Delete group" }).click();
  await expect(page).toHaveURL(/\/groups$/);
  await expect(page.getByRole("link", { name: new RegExp(`Tender ${run}`) })).toBeHidden();
  expect(errors).toEqual([]);
});

test("an administrator creates a role, assigns it, takes it back and deletes it", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await post(page, "/people", { firstName: "Lina", lastName: `Haddad ${run}`, email: `lina.${run}@wahat.example`, jobTitle: "", departmentId: null });

  await page.getByRole("link", { name: "Roles" }).click();
  await expect(page.getByRole("row", { name: /Super administrator/ })).toContainText("Everything except opening private files");
  await sound(page, "roles-en");
  await page.getByRole("link", { name: "New role" }).click();
  await page.getByLabel("Role name").fill(`Helper ${run}`);
  // Change brings view along, a second press narrows it to the own department.
  await page.getByRole("button", { name: "People, Change: Not allowed" }).click();
  await expect(page.getByRole("button", { name: "People, View: Allowed" })).toBeVisible();
  await page.getByRole("button", { name: "People, Change: Allowed" }).click();
  await expect(page.getByRole("button", { name: "People, Change: Own department" })).toBeVisible();
  await page.getByRole("button", { name: "Save role" }).click();
  await expect(page).toHaveURL(/\/roles\/[0-9a-f-]{36}$/);
  await expect(page.getByRole("heading", { level: 1 })).toContainText(`Helper ${run}`);
  await page.reload();
  await expect(page.getByRole("button", { name: "People, Change: Own department" })).toBeVisible();

  const form = page.getByRole("dialog");
  await page.getByRole("button", { name: "Assign role" }).click();
  await form.getByRole("searchbox").fill(`lina.${run}`);
  await form.getByRole("button", { name: new RegExp(`lina.${run}`) }).click();
  await form.getByLabel("Ends on").fill("2020-01-01");
  await form.getByRole("button", { name: "Assign role" }).click();
  await expect(form.getByText("Choose a date in the future")).toBeVisible();
  await form.getByLabel("Ends on").fill("");
  await sound(page, "role-assign-en");
  await form.getByRole("button", { name: "Assign role" }).click();
  await expect(form).toBeHidden();
  await sound(page, "role-en");

  // A role in use stays.
  await page.getByRole("button", { name: "Delete role" }).click();
  await form.getByRole("button", { name: "Delete role" }).click();
  await expect(form.getByText("Remove this role from everyone first.")).toBeVisible();
  await form.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: /Remove .*Lina/ }).click();
  await expect(page.getByText("Nobody has this role.")).toBeVisible();
  await page.getByRole("button", { name: "Delete role" }).click();
  await form.getByRole("button", { name: "Delete role" }).click();
  await expect(page).toHaveURL(/\/roles$/);

  // System roles can be read but not changed.
  await page.getByRole("link", { name: /View.*Auditor/ }).click();
  await expect(page.getByRole("heading", { name: "Auditor", level: 1 })).toBeVisible();
  await expect(page.getByRole("button", { name: "Save role" })).toBeHidden();
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: /العربية/ }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await sound(page, "role-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "role-ar-phone");
  expect(errors).toEqual([]);
});
