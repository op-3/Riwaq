import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers";

// Settings > Domains. The development stack has no Agent: the addresses are read, and changing them is not offered,
// with the reason. The change itself is tested on a real server (scripts/install-test.sh).
test("Domains lists the installation's addresses; without an Agent they can't be changed", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "settings/domains");
  await expect(page.getByRole("link", { name: "Domains" }).first()).toBeVisible();
  const rows = page.getByRole("row");
  await expect(rows.filter({ hasText: "Portal" })).toContainText("localhost:5182");
  await expect(rows.filter({ hasText: "Admin" })).toContainText("localhost:5181/admin");
  await expect(rows.filter({ hasText: "Drive" })).toContainText("localhost:5183/drive");
  // The installer did not run here, so nothing is claimed about the certificate.
  await expect(rows.filter({ hasText: "Admin" })).toContainText("Not set by the installer");
  await expect(page.getByText("Addresses are changed by Riwaq Agent")).toBeVisible();
  await expect(page.getByRole("button", { name: "Change addresses" })).toBeDisabled();
  // The server refuses too: there is no Agent to ask.
  const r = await page.request.post("http://localhost:5181/admin/api/v1/settings/domains", { data: { layout: "single-domain", site: "x.example", email: "a@x.example", key: crypto.randomUUID() } });
  expect(r.ok()).toBe(false);
  await sound(page, "admin-settings-domains-en");
  expect(errors).toEqual([]);
});
