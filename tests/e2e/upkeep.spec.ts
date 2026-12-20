import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

// The development stack has no Riwaq Agent and no release repository. Updates and Backup say so, show no version,
// backup or measurement in their place, and offer no button that could only fail. The server refuses by itself.
// Real updates and restores are tested with an Agent in scripts/upkeep-test.sh.

test("Updates without an Agent or a release repository say so and offer nothing to install", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Updates" }).click();
  await expect(page).toHaveURL(/\/updates$/);
  await expect(page.getByText("This installation runs without Riwaq Agent")).toBeVisible();
  await expect(page.getByText("This build does not look for updates")).toBeVisible();
  await expect(page.getByRole("button", { name: /Update now|Check again|Schedule/ })).toHaveCount(0);
  await sound(page, "updates-available-absent-en");

  await page.getByRole("navigation", { name: "Updates" }).getByRole("link", { name: "Installed versions" }).click();
  await expect(page.getByText("No signed release is installed")).toBeVisible();
  await page.getByRole("navigation", { name: "Updates" }).getByRole("link", { name: "Offline package" }).click();
  await expect(page.getByText("For servers without internet access")).toBeVisible();
  await expect(page.getByRole("button", { name: "Choose file" })).toHaveCount(0);
  await sound(page, "updates-offline-absent-en");
  await page.getByRole("navigation", { name: "Updates" }).getByRole("link", { name: "History" }).click();
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();

  // Settings are Admin's own and can be saved without an Agent.
  await page.getByRole("navigation", { name: "Updates" }).getByRole("link", { name: "Settings" }).click();
  await page.getByRole("radio", { name: "Every day" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Update settings saved")).toBeVisible();
  await page.reload();
  await expect(page.getByRole("radio", { name: /Every day/ })).toHaveAttribute("aria-checked", "true");
  await sound(page, "updates-settings-en");
  await page.getByRole("radio", { name: /Fri/ }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Update settings saved")).toBeVisible();

  const answers = await page.evaluate(async () => {
    const post = async (path: string, body: unknown) => {
      const r = await fetch(`/admin/api/v1${path}`, { method: "POST", headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: JSON.stringify(body) });
      return `${r.status} ${(await r.json().catch(() => ({}))).code ?? ""}`.trim();
    };
    return [await post("/updates/1.5.0/apply", { key: crypto.randomUUID() }), await post("/updates/packages", { size: 10 })];
  });
  expect(answers).toEqual(["503 agent_absent", "422 invalid"]);
  expect(errors.filter((e) => !/status of (503|422)/.test(e))).toEqual([]);
});

test("Backup without an Agent says so, in both languages, and the server refuses to back up", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backup" }).click();
  await expect(page).toHaveURL(/\/backup$/);
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await expect(page.getByRole("button", { name: /Back up now|Restore/ })).toHaveCount(0);
  await sound(page, "backup-overview-absent-en");
  await page.getByRole("navigation", { name: "Backup" }).getByRole("link", { name: "History" }).click();
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await page.getByRole("link", { name: "Schedule and destinations" }).click();
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await page.goto("backup/restore");
  await expect(page.getByText(/Restoring needs Riwaq Agent/)).toBeVisible();

  const answer = await page.evaluate(async () => {
    const r = await fetch("/admin/api/v1/backups", { method: "POST", headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: JSON.stringify({ scope: "everything", key: crypto.randomUUID() }) });
    return { status: r.status, code: (await r.json()).code };
  });
  expect(answer).toEqual({ status: 503, code: "agent_absent" });

  await page.goto("backup");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "النسخ الاحتياطي" })).toBeVisible();
  await sound(page, "backup-overview-absent-ar");
  await page.goto("updates/settings");
  await expect(page.getByRole("heading", { level: 1, name: "التحديثات" })).toBeVisible();
  await sound(page, "updates-settings-ar");
  expect(errors.filter((e) => !/status of 503/.test(e))).toEqual([]);
});
