import { expect, test } from "@playwright/test";
import { api, compare, env, openAdmin, saved, site, snapshot } from "./shared";

// The backup the update made brings the version before it back, with its data, also after a product that version
// does not know was installed.
test("restoring the update's backup brings the previous version and its data back", async ({ page }) => {
  const A = "/admin/api/v1";
  await openAdmin(page);
  const { backups } = await api<{ backups: { id: string; reason: string; version: string; created: string }[] }>(page, "GET", `${A}/backups`);
  const last = backups.filter((b) => b.reason === "update" && b.version === env("RIWAQ_FROM")).sort((a, b) => b.created.localeCompare(a.created))[0]!;
  const op = await api<{ id: string }>(page, "POST", `${A}/backups/${last.id}/restore`, { scope: "everything", key: crypto.randomUUID() });
  // Everybody is signed out by it. The page comes back when the older Admin runs.
  await page.waitForTimeout(30_000);
  await expect(async () => {
    await openAdmin(page);
    const o = await api<{ state: string; failure?: unknown }>(page, "GET", `${A}/agent/operations/${op.id}`);
    expect(["done", "failed"]).toContain(o.state);
    expect(o.state, JSON.stringify(o.failure)).toBe("done");
  }).toPass({ timeout: 10 * 60_000, intervals: [5_000] });
  const v = await api<{ installed: { version: string } }>(page, "GET", `${A}/updates`);
  expect(v.installed.version).toBe(env("RIWAQ_FROM"));
  await expect(async () => { await page.goto(`${site}/drive/`); await expect(page.getByRole("heading", { level: 1 })).toBeVisible({ timeout: 3_000 }); }).toPass({ timeout: 90_000 });
  await expect(async () => { expect((await api<{ running: unknown }>(page, "GET", `${A}/security/authorities`)).running).toBeNull(); }).toPass({ timeout: 90_000 });
  const { backups: _, audit: __, ...before } = saved();
  expect(compare(before, await snapshot(page))).toEqual([]);
});
