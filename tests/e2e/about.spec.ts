import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

test("settings show what this installation is made of", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "settings/about");
  const s = await page.evaluate(async () => (await (await fetch("/admin/api/v1/system", { headers: { "X-Riwaq-Request": "1" } })).json()) as unknown) as { version: string; database: string; runtime: string };
  expect(s.database).toMatch(/^18\./);
  const row = (name: string) => page.locator("dt", { hasText: name }).locator("xpath=following-sibling::dd[1]");
  await expect(row("Version")).toHaveText(s.version);
  await expect(row("Database")).toHaveText(`PostgreSQL ${s.database}`);
  await expect(row("Built with")).toContainText(s.runtime);
  await expect(row("License")).toHaveText("AGPL-3.0");
  await expect(page.getByRole("img", { name: "Riwaq" })).toBeVisible();
  await expect(page.getByText("The server's processor, memory and disk are in Monitoring.")).toBeVisible();
  await sound(page, "about-en");

  // The other tab of Settings is one click away, and back.
  await page.getByRole("link", { name: "Email" }).click();
  await expect(page).toHaveURL(/settings\/email/);
  await page.getByRole("link", { name: "About" }).click();
  await expect(row("Version")).toBeVisible();

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("img", { name: "رِواق" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "about-ar-phone");
  expect(errors).toEqual([]);
});
