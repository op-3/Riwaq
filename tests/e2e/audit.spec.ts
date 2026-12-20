import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);

test("a change appears in the audit log with what changed", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "organization/departments");
  const api = (method: string, path: string, body?: unknown) => page.evaluate(async ([m, p, b]) => {
    const r = await fetch(`/admin/api/v1${p}`, { method: m, headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: b ? JSON.stringify(b) : undefined });
    if (!r.ok) throw new Error(`${p}: ${r.status} ${await r.text()}`);
    return (r.status === 204 ? null : await r.json()) as { id: string } | null;
  }, [method, path, body] as const);
  const input = { nameEn: `Archive ${run}`, nameAr: `الأرشيف ${run}`, parentId: null, managerId: null, quotaBytes: null };
  const created = await api("POST", "/departments", input);
  await api("PUT", `/departments/${created!.id}`, { ...input, nameEn: `Records ${run}` });
  await api("DELETE", `/departments/${created!.id}`);

  await page.getByRole("link", { name: "Monitoring" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Monitoring" })).toBeVisible(); // the page we came from has a search box too
  await page.getByRole("link", { name: "Audit log" }).click();
  await expect(page.getByRole("searchbox")).toBeVisible();
  await page.getByRole("searchbox").fill(run);
  await expect(page.getByRole("row")).toHaveCount(4);
  await page.getByLabel("Event").selectOption({ label: "Changed a department" });
  await expect(page.getByRole("row")).toHaveCount(2);
  await page.getByRole("button", { name: /Changed a department/ }).click();
  const details = page.getByRole("dialog");
  const changed = details.getByRole("row", { name: /Name in English/ });
  await expect(changed).toContainText(`Archive ${run}`);
  await expect(changed).toContainText(`Records ${run}`);
  await expect(details.getByRole("row", { name: /Name in Arabic/ })).toBeHidden();
  await sound(page, "audit-details-en");
  await details.getByRole("button", { name: "Close" }).last().click();

  // The export holds what the list is narrowed to, and taking it is itself recorded.
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export" }).click()]);
  expect(file.suggestedFilename()).toMatch(/^riwaq-audit-\d{4}-\d{2}-\d{2}\.csv$/);
  const csv = readFileSync(await file.path(), "utf8");
  const lines = csv.trim().split("\n");
  expect(lines[0]).toContain("time,actor,actor_id,action");
  expect(lines).toHaveLength(2);
  expect(lines[1]).toContain("department.update");
  expect(lines[1]).toContain(`Records ${run}`);
  await expect(page.getByText("The file was saved")).toBeVisible();
  await page.goto("audit?action=audit.export");
  await expect(page.getByRole("button", { name: "Exported the audit log" }).first()).toBeVisible();

  // How long records are kept: never removed until someone chooses, and the page says which.
  await page.goto("audit");
  await expect(page.getByText("Records can't be edited. They are never removed.")).toBeVisible();
  await page.getByRole("button", { name: "Record keeping" }).click();
  const keep = page.getByRole("dialog");
  await expect(keep.getByRole("button", { name: "Save" })).toBeDisabled();
  await keep.getByLabel("Keep for").selectOption({ label: "10 years" });
  await expect(keep.getByText("Records older than this are removed for good within a day.")).toBeVisible();
  await sound(page, "audit-keep-en");
  await keep.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText(/They are removed after .*3,?650.* days\./)).toBeVisible();
  await page.getByRole("button", { name: "Record keeping" }).click();
  await keep.getByLabel("Keep for").selectOption({ label: "Always" });
  await keep.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("They are never removed.")).toBeVisible();

  await expect(page.getByRole("heading", { name: "Monitoring", level: 1 })).toBeVisible();
  await sound(page, "audit-en");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { name: "المراقبة", level: 1 })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "audit-ar-phone");
  expect(errors).toEqual([]);
});
