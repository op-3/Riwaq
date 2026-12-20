import { expect, test } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers";

// History from Prometheus. The development stack runs Prometheus but no Agent: the apps' own metrics are read,
// and the server's load, which only the Agent measures, is shown as not measured rather than as zero.
test("Metrics come from Prometheus; what is not measured says so", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "monitoring/metrics");
  await expect(async () => {
    const h = await call<{ available: boolean; median: Record<string, number> }>(page, "GET", "/monitoring/history");
    expect(h.available).toBe(true);
    expect(h.median.admin).toBeGreaterThan(0);
  }).toPass({ timeout: 60_000 });
  expect((await page.request.get("http://localhost:5181/admin/api/v1/monitoring/metrics?range=1y")).status()).toBe(422);

  await page.goto("http://localhost:5181/admin/monitoring/metrics?range=24h");
  await expect(page.getByRole("tab", { name: "Metrics" }).or(page.getByRole("link", { name: "Metrics" })).first()).toBeVisible();
  await expect(page.getByRole("region", { name: "Disk reads and writes" }).getByText("Not measured on this server")).toBeVisible();
  await expect(page.getByRole("region", { name: "CPU" }).getByText("No measurement in this period yet")).toBeVisible();
  await expect(page.getByText("History is not kept on this server")).toHaveCount(0);
  await page.getByRole("group", { name: "Period" }).getByRole("button", { name: "30 d" }).click();
  await expect(page).toHaveURL(/range=30d/);
  await sound(page, "admin-monitoring-metrics-en");
  expect(errors).toEqual([]);
});

// The Agent's settings: what it does by itself is stated, not offered as switches; the release check is a setting.
test("Agent settings: fixed recovery is stated, and looking for releases can be turned off", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "monitoring/agent/settings");
  await expect(page.getByText("A failed update is undone")).toBeVisible();
  await expect(page.getByText("Not installed")).toBeVisible(); // the development stack has no Agent
  const look = page.getByRole("switch", { name: "Look for new releases on GitHub" });
  await expect(look).toBeChecked();
  await look.click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Update settings saved")).toBeVisible();
  expect((await call<{ settings: { look: boolean } }>(page, "GET", "/updates")).settings.look).toBe(false);
  await sound(page, "admin-agent-settings-en");
  // Back as it was for the tests that follow; a change of the other update settings leaves it alone.
  await page.reload();
  await expect(look).not.toBeChecked();
  await look.click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Save" })).toBeDisabled();
  expect((await call<{ settings: { look: boolean } }>(page, "GET", "/updates")).settings.look).toBe(true);
  expect(errors).toEqual([]);
});
