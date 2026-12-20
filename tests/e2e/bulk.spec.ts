import { expect, test } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers";

const run = Date.now().toString(36);
const x = (s: string) => new RegExp(s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/ /g, "[\\s\\u2068\\u2069]*"));

test("an administrator acts on several people at once", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  const family = `Bulk ${run}`, ids: string[] = [];
  for (const first of ["Amal", "Basil", "Chadi"]) {
    const p = await call<{ id: string }>(page, "POST", "/people", { email: `${first.toLowerCase()}.${run}@wahat.example`, firstName: first, lastName: family, jobTitle: "", departmentId: null });
    ids.push(p.id);
  }
  const group = await call<{ id: string }>(page, "POST", "/groups", { name: `Bulk group ${run}`, description: "", kind: "manual" });

  await page.getByRole("searchbox").fill(family);
  await expect(page.getByRole("row")).toHaveCount(4);
  const toolbar = page.getByRole("toolbar");
  await expect(toolbar).toHaveCount(0);
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await expect(toolbar).toContainText(x("3 selected"));
  await sound(page, "people-bulk-en");

  // All of them join one group.
  await toolbar.getByRole("button", { name: "Add to group" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading")).toContainText(x("Add 3 people to a group"));
  await dialog.getByLabel("Group").selectOption({ label: `Bulk group ${run}` });
  await sound(page, "people-bulk-group-en");
  await dialog.getByRole("button", { name: "Add to group" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText(x("3 people were added"))).toBeVisible();
  await expect(toolbar).toHaveCount(0); // the selection ends with the action
  expect((await call<{ total: number }>(page, "GET", `/groups/${group.id}/members`)).total).toBe(3);

  // Two are suspended, with a reason.
  await page.getByRole("checkbox", { name: x(`Select Amal ${family}`) }).check();
  await page.getByRole("checkbox", { name: x(`Select Basil ${family}`) }).check();
  await expect(toolbar).toContainText(x("2 selected"));
  await toolbar.getByRole("button", { name: "Suspend" }).click();
  await expect(dialog.getByRole("heading")).toContainText(x("Suspend 2 accounts?"));
  await dialog.getByRole("button", { name: "Suspend" }).click();
  await expect(dialog.getByText("This field is required")).toBeVisible();
  await dialog.getByLabel(/Reason/).fill("Bulk test");
  await dialog.getByRole("button", { name: "Suspend" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText(x("2 accounts were suspended"))).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: "Suspended" })).toHaveCount(2);

  // All three: the one that could be suspended is, and the two that already were are named.
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await toolbar.getByRole("button", { name: "Suspend" }).click();
  await dialog.getByLabel(/Reason/).fill("Bulk test");
  await dialog.getByRole("button", { name: "Suspend" }).click();
  await expect(dialog.getByRole("heading")).toContainText(x("2 accounts were not changed"));
  await expect(dialog.getByText(x("1 account was suspended"))).toBeVisible();
  await expect(dialog.getByRole("listitem")).toHaveCount(2);
  await expect(dialog.getByRole("listitem").filter({ hasText: `Amal ${family}` })).toContainText("Its state does not allow this");
  await sound(page, "people-bulk-result-en");
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("row").filter({ hasText: "Suspended" })).toHaveCount(3);

  // Only suspended accounts chosen: the toolbar offers to reactivate them. Nobody signed in yet, so they are invited again.
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await expect(toolbar.getByRole("button", { name: "Suspend" })).toHaveCount(0);
  await toolbar.getByRole("button", { name: "Reactivate" }).click();
  await expect(page.getByText(x("3 accounts were reactivated"))).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: "Invited" })).toHaveCount(3);
  await expect(toolbar).toHaveCount(0);

  // A selection does not survive a change of what is shown.
  await page.getByRole("checkbox", { name: "Select all" }).check();
  await expect(toolbar).toBeVisible();
  await page.getByRole("searchbox").fill(`Amal ${family}`);
  await expect(page.getByRole("row")).toHaveCount(2);
  await expect(toolbar).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: x(`Select Amal ${family}`) })).not.toBeChecked();

  await page.getByRole("searchbox").fill(family);
  await expect(page.getByRole("row")).toHaveCount(4);
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "المستخدمون" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("checkbox", { name: "تحديد الكل" }).check();
  await expect(toolbar).toBeVisible();
  await sound(page, "people-bulk-ar-phone");

  for (const id of ids) await call(page, "POST", `/people/${id}/delete`, { reason: "End of the bulk test" });
  await call(page, "DELETE", `/groups/${group.id}`);
  expect(errors).toEqual([]);
});
