import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

type Figures = { checks: { id: string; met: boolean }[]; people: number; withTwoStep: number; superAdmins: number; failedSignIns: number; refused: number };

test("the security overview and the history of changes", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Security" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Security" })).toBeVisible();

  // What the page says is what the server counted.
  const f = await page.evaluate(async () => (await (await fetch("/admin/api/v1/security/overview", { headers: { "X-Riwaq-Request": "1" } })).json()) as unknown) as Figures;
  expect(f.checks.map((c) => c.id)).toEqual(["two_step", "super_admins", "review", "records"]);
  const met = f.checks.filter((c) => c.met).length;
  const said = page.getByRole("region", { name: "Recommendations met" });
  await expect(said.getByRole("img")).toHaveAccessibleName(new RegExp(`${met}\\D+${f.checks.length}`));
  const titles: Record<string, string> = { two_step: "Require two-step sign-in", super_admins: "Keep 2 to 4 super administrators", review: "Review who holds which role", records: "Keep audit records for a year or more" };
  const recommended = page.getByRole("region", { name: "Recommended" });
  // Only what is not met is recommended.
  for (const c of f.checks) await expect(recommended.getByText(titles[c.id]!)).toHaveCount(c.met ? 0 : 1);
  if (met === f.checks.length) await expect(recommended.getByText("Nothing to recommend right now.")).toBeVisible();
  const n = (v: number) => new Intl.NumberFormat("en").format(v);
  await expect(page.getByRole("heading", { name: "Super administrators" }).locator("..")).toContainText(n(f.superAdmins));
  await expect(page.getByRole("heading", { name: "Failed sign-ins" }).locator("..")).toContainText(n(f.failedSignIns));
  await expect(page.getByRole("heading", { name: "Refused actions" }).locator("..")).toContainText(n(f.refused));
  await expect(page.getByText(/^Links that open files outside the organization are counted in Drive administration\./)).toBeVisible();
  await sound(page, "security-en");

  // A recommendation leads to where it is acted on.
  const first = f.checks.find((c) => !c.met);
  if (first) {
    await recommended.getByRole("listitem").first().getByRole("link").click();
    await expect(page).toHaveURL({ two_step: /sign-in\/policies/, super_admins: /roles/, review: /reviews/, records: /audit/ }[first.id]!);
    await page.goBack();
    await expect(recommended).toBeVisible();
  }

  // A change to protection shows up in the history.
  const added = (await page.evaluate(async () => {
    const h = { "X-Riwaq-Request": "1", "Content-Type": "application/json" };
    const cidr = `100.${64 + Math.floor(Math.random() * 64)}.${Math.floor(Math.random() * 256)}.0/24`; // the history keeps earlier runs, so the range must not repeat
    const made = await fetch("/admin/api/v1/security/networks", { method: "POST", headers: h, body: JSON.stringify({ kind: "blocked", name: "E2E history", cidr }) });
    const list = (await (await fetch("/admin/api/v1/security/networks", { headers: h })).json()) as { blocked: { id: string; cidr: string }[] };
    const id = list.blocked.find((b) => b.cidr === cidr)?.id;
    if (id) await fetch(`/admin/api/v1/security/networks/${id}`, { method: "DELETE", headers: h });
    return { ok: made.ok, cidr };
  }));
  expect(added.ok).toBe(true);
  await page.getByRole("link", { name: "Change history" }).click();
  const items = page.getByRole("listitem").filter({ hasText: added.cidr });
  await expect(items.filter({ hasText: "Added a network" })).toHaveCount(1);
  await expect(items.filter({ hasText: "Removed a network" })).toHaveCount(1);
  await expect(items.first()).toContainText("Networks");
  await sound(page, "security-history-en");
  await items.filter({ hasText: "Added a network" }).getByRole("link").click();
  await expect(page).toHaveURL(/audit\?action=network\.add/);
  await page.goBack();
  await expect(items.first()).toBeVisible(); // back on the history, so the menu is not opened on a page that is about to go

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("link", { name: "سجل التغييرات" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "security-history-ar-phone");
  await page.getByRole("link", { name: "نظرة عامة" }).last().click();
  await expect(page.getByRole("region", { name: "موصى به" })).toBeVisible();
  await sound(page, "security-ar-phone");
  expect(errors).toEqual([]);
});
