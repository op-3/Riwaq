import { expect, test } from "@playwright/test";
import { owner, sound, watchErrors } from "./helpers";

test("the sign-in pages in both languages", async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto("people");
  await expect(page.getByRole("heading", { name: "Sign in", level: 1 })).toBeVisible();
  await expect(page.getByLabel("Email")).toBeFocused();
  await sound(page, "sso-sign-in-en");

  await page.getByLabel("Email").fill("nobody@wahat.example");
  await page.getByLabel("Password", { exact: true }).fill("wrong password");
  await page.getByRole("button", { name: "Show password" }).click();
  await expect(page.locator("#password")).toHaveAttribute("type", "text");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toContainText("Email or password is wrong");
  await sound(page, "sso-wrong-en");

  await page.getByRole("link", { name: "العربية" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await expect(page.getByRole("heading", { name: "تسجيل الدخول", level: 1 })).toBeVisible();
  await sound(page, "sso-sign-in-ar");
  await page.getByRole("link", { name: "نسيت كلمة المرور؟" }).click();
  await expect(page.getByRole("heading", { name: "نسيت كلمة المرور؟" })).toBeVisible();
  await sound(page, "sso-forgot-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "sso-forgot-ar-phone");
  await page.getByRole("link", { name: "العودة إلى الدخول" }).click();
  await sound(page, "sso-sign-in-ar-phone");

  await page.getByRole("link", { name: "English" }).click();
  await page.getByLabel("Email").fill(owner.email);
  await page.getByLabel("Password", { exact: true }).fill(owner.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "People", level: 1 })).toBeVisible();
  expect(errors.filter((e) => !/400|401/.test(e))).toEqual([]);
});
