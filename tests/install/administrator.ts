import { createHmac } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, type Page } from "@playwright/test";

/** The administrator of the disposable server. */
export const admin = { first: "Noura", last: "Al-Harbi", email: "noura@wahat.example", password: "a calm river at dawn 7" };

/** The six digits that an authenticator app shows for a setup key. */
export function code(secret: string, at = Date.now()) {
  const bits = [...secret.replace(/\s|=/g, "")].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)));
  const mac = createHmac("sha1", key).update(counter).digest();
  return String((mac.readUInt32BE(mac[19]! & 15) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/** The first sign-in of an administrator or a supervisor: an authenticator app, and recovery codes. The app's key. */
export async function setUpTwoStep(page: Page) {
  const secret = page.locator("#kc-totp-secret-key"), recovery = page.locator("#saveRecoveryAuthnCodesBtn");
  await expect(secret).toBeVisible({ timeout: 30_000 });
  const key = (await secret.textContent())!;
  await page.locator('input[name="totp"]').fill(code(key));
  await page.locator("#saveTOTPBtn").click();
  await expect.poll(async () => !page.url().includes("/realms/") || (await recovery.isVisible())).toBe(true);
  if (await recovery.isVisible()) { await page.getByRole("checkbox").check(); await recovery.click(); }
  return key;
}

/** Signs in to Admin again, as it asks before a sensitive change when the last sign-in is not recent, and keeps the session. */
export async function signInAgain(page: Page, site: string) {
  const key = readFileSync(`${process.env.RIWAQ_SESSION}.key`, "utf8");
  // Admin may be signing in by itself. The sign-in service keeps both in one session, which the first to finish ends.
  await page.waitForLoadState("networkidle");
  await page.goto("about:blank");
  await page.goto(`${site}/admin/auth/login?next=/&fresh=1`);
  await page.locator("#password").waitFor();
  const username = page.locator("#username"); // not asked for while the sign-in service still knows who it is
  if (await username.isVisible() && await username.isEditable()) await username.fill(admin.email);
  await page.locator("#password").fill(admin.password);
  await page.locator("#kc-login").click();
  await page.locator("#otp").waitFor();
  // A code is accepted once, so the next one is awaited when this one may have been used.
  await page.waitForTimeout(30_000 - (Date.now() % 30_000) + 1_000);
  await page.locator("#otp").fill(code(key));
  await page.locator("#kc-login").click();
  await page.waitForURL(`${site}/admin/**`);
  await page.context().storageState({ path: process.env.RIWAQ_SESSION! }); // the earlier session has ended
}
