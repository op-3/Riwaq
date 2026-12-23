import { expect, test } from "@playwright/test";
import { api, env, openAdmin, site } from "./shared";

// The updated installation offers Riwaq Meet, and installs it when asked.
test("Riwaq Meet is installed from the Application Center of the updated installation", async ({ page }) => {
  await openAdmin(page, "/apps/center");
  await page.getByRole("link", { name: /^Install\W*Riwaq Meet/ }).click();
  await page.getByRole("button", { name: "Install", exact: true }).click();
  await page.getByLabel("Public address for media").fill(env("RIWAQ_MEDIA_IP"));
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Install", exact: true }).click();
  await expect(page).toHaveURL(/\/operations\//);
  const failed = page.getByText("Failed", { exact: true }).first(), done = page.getByText("Riwaq Meet is installed");
  await expect(done.or(failed).first()).toBeVisible({ timeout: 15 * 60_000 });
  if (await failed.isVisible()) throw new Error(await page.locator("main").innerText());
  // Installing took longer than a sign-in counts as recent for: giving access asks for a new one.
  await page.context().clearCookies();
  await openAdmin(page);
  const people = await api<{ items: { id: string; email: string }[] }>(page, "GET", "/admin/api/v1/people");
  const me = people.items.find((p) => p.email === "noura@wahat.example")!;
  await api(page, "PUT", `/admin/api/v1/apps/meet/people/${me.id}`, { allow: true, until: null });
  await expect(async () => {
    await page.goto(`${site}/meet/`);
    await expect(page.getByRole("heading", { level: 1, name: /^Good / })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000, intervals: [2_000, 5_000] });
});
