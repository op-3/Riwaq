import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

test("the overview shows what is measured and says what is not", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await expect(page.getByRole("heading", { level: 1, name: /Good (morning|afternoon|evening),\s*\u2068?Noura/ })).toBeVisible();

  // Each service was really asked: it answers, with the time that took.
  const health = page.getByRole("region", { name: "System health" });
  await expect(health.getByText("Operational")).toBeVisible();
  for (const service of ["Database", "Session store", "Sign-in service"]) {
    await expect(health.getByRole("listitem").filter({ hasText: service })).toContainText(/Answers in[\s\u2068\u2069]*[\d,]+[\s\u2068\u2069]*ms/);
  }
  await expect(health.getByText("Checked when this page opened.")).toBeVisible();

  // The person who just signed in is counted today.
  const signedIn = page.getByRole("region", { name: "Signed in today" });
  const today = Number((await signedIn.locator(".text-number").innerText()).replace(/\D/g, ""));
  expect(today).toBeGreaterThanOrEqual(1);
  await expect(signedIn.getByRole("img", { name: /People who signed in, last 7 days/ })).toBeVisible();

  const figures = await page.evaluate(async () => (await (await fetch("/admin/api/v1/overview", { headers: { "X-Riwaq-Request": "1" } })).json()) as { people: { active: number }; activity: unknown[]; signedIn: { people: number }[] });
  expect(figures.signedIn).toHaveLength(7);
  expect(figures.signedIn[6]!.people).toBe(today);
  await expect(page.getByRole("region", { name: "People" }).getByText(new Intl.NumberFormat("en").format(figures.people.active), { exact: true }).first()).toBeVisible();
  await expect(page.getByRole("region", { name: "Admin activity" }).getByRole("listitem")).toHaveCount(figures.activity.length);
  await expect(page.getByRole("region", { name: "Sign-in security" }).getByRole("link", { name: "Review sign-ins" })).toBeVisible();
  // The server's own figures: measured by the Agent, or said to be missing. Never a claim that nothing measures them.
  await expect(page.getByRole("region", { name: "Server", exact: true })).toContainText(/Memory[\s\S]*%|Agent isn.t answering/);
  await expect(page.getByRole("region", { name: "Last backup" })).toBeVisible();
  await sound(page, "overview-en");

  await page.getByRole("region", { name: "Sign-in security" }).getByRole("link", { name: "Review sign-ins" }).click();
  await expect(page).toHaveURL(/sign-in\/history\?result=failed/);
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Overview" }).click();
  await expect(page.getByRole("region", { name: "System health" })).toBeVisible();

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("region", { name: "سلامة النظام" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "overview-ar-phone");
  expect(errors).toEqual([]);
});
