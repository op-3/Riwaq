import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

// The development stack has no Riwaq Agent: Admin runs on this machine, not in the installation's containers.
// The pages say so and show nothing in place of measurements. scripts/routing-test.sh covers a real Agent.
test("without an Agent, Monitoring says so instead of showing anything, and restarting is refused", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Monitoring" }).click();
  await expect(page).toHaveURL(/\/monitoring$/);
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await expect(page.getByText(/%|KB\/s/)).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Restart/ })).toHaveCount(0);
  await sound(page, "monitoring-health-absent-en");

  await page.getByRole("navigation", { name: "Monitoring" }).getByRole("link", { name: "Logs" }).click();
  await expect(page).toHaveURL(/\/monitoring\/logs$/);
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Export" })).toHaveCount(0);

  await page.getByRole("link", { name: "Agent", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Riwaq Agent" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();
  await page.getByRole("link", { name: "Operations" }).click();
  await expect(page.getByRole("heading", { name: "This installation runs without Riwaq Agent" })).toBeVisible();

  // The server refuses by itself; nothing depends on the missing button.
  const answer = await page.evaluate(async () => {
    const r = await fetch("/admin/api/v1/monitoring/services/postgres/restart", {
      method: "POST", headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: JSON.stringify({ key: crypto.randomUUID() }),
    });
    return { status: r.status, code: (await r.json()).code };
  });
  expect(answer).toEqual({ status: 503, code: "agent_absent" });
  const logs = await page.evaluate(async () => (await fetch("/admin/api/v1/monitoring/services/postgres/logs")).status);
  expect(logs).toBe(503);
  expect(errors.filter((e) => !/status of 503/.test(e))).toEqual([]);
});
