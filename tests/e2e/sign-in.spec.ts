import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { call, code, newPerson, signIn, sound, watchErrors } from "./helpers";

const run = Date.now().toString(36);
const arabic = async (page: Page) => { await page.getByRole("button", { name: "Your account" }).click(); await page.getByRole("menuitem", { name: "العربية" }).click(); await expect(page.locator("html")).toHaveAttribute("dir", "rtl"); };

test("the sign-in section in both languages", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "sign-in/methods");
  for (const name of ["Authenticator app", "Security key", "Recovery codes"]) { const s = page.getByRole("switch", { name }); if (await s.getAttribute("aria-checked") === "true") await s.click(); }
  await page.getByRole("button", { name: "Everyone" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Switch on the authenticator app or security keys first")).toBeVisible();
  for (const name of ["Authenticator app", "Security key", "Recovery codes"]) await page.getByRole("switch", { name }).click();
  await page.getByRole("button", { name: "No one" }).click();
  await page.getByRole("switch", { name: "Passkey" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Changes saved").last()).toBeVisible();
  await page.getByRole("switch", { name: "Passkey" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Save" })).toBeDisabled();
  await sound(page, "sign-in-methods-en");

  await page.getByRole("link", { name: "Policies" }).click();
  await page.getByLabel("Shortest length").fill("4");
  await page.getByLabel("When idle for").selectOption({ label: "8 hours" });
  await page.getByLabel("Sign out after").selectOption({ label: "4 hours" });
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("This value is outside the allowed range")).toBeVisible();
  await expect(page.getByText("This is longer than the session itself")).toBeVisible();
  await sound(page, "sign-in-policies-wrong-en");
  await page.getByLabel("Remember last 5 passwords").click();
  await page.getByRole("button", { name: "Restore defaults" }).click();
  await expect(page.getByLabel("Shortest length")).toHaveValue("12");
  if (await page.getByRole("button", { name: "Save" }).isEnabled()) {
    const saved = page.waitForResponse((r) => r.request().method() === "PUT");
    await page.getByRole("button", { name: "Save" }).click();
    expect((await saved).status()).toBe(200);
  }
  await page.reload();
  await expect(page.getByLabel("Shortest length")).toHaveValue("12");
  await sound(page, "sign-in-policies-en");

  await page.getByRole("link", { name: "Sessions" }).click();
  await page.getByRole("searchbox").fill("noura");
  await expect(page.getByText("This one")).toBeVisible();
  await expect(page.getByText(/Chrome/).first()).toBeVisible();
  await sound(page, "sign-in-sessions-en");
  await page.getByRole("button", { name: "End all sessions" }).click();
  await sound(page, "sign-in-end-all-en");
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("link", { name: "Sign-in history" }).click();
  await expect(page.getByRole("row", { name: /Signed in/ }).first()).toBeVisible();
  await sound(page, "sign-in-history-en");
  // What the filters show can be taken out as a file, and taking it out is recorded.
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export" }).click()]);
  expect(file.suggestedFilename()).toMatch(/^riwaq-sign-ins-\d{4}-\d{2}-\d{2}\.csv$/);
  const lines = readFileSync(await file.path(), "utf8").trim().split("\n");
  expect(lines[0]).toContain("time,person,email,person_id,result,app,ip");
  expect(lines.length).toBeGreaterThan(1);
  expect(lines.slice(1).some((l) => l.includes("noura@wahat.example") && l.includes(",ok,"))).toBe(true);
  const exports = await call<{ items: { action: string }[] }>(page, "GET", "/audit?action=signin.export&pageSize=1");
  expect(exports.items).toHaveLength(1);
  await page.getByRole("link", { name: "Overview" }).last().click(); // the tab; the rail has an Overview of its own, earlier in the page
  await expect(page.getByText("Sign-ins today")).toBeVisible();
  await sound(page, "sign-in-overview-en");

  await arabic(page);
  for (const [path, name] of [["", "overview"], ["/methods", "methods"], ["/policies", "policies"], ["/sessions", "sessions"], ["/history", "history"]] as const) {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`sign-in${path}`);
    await expect(page.getByRole("heading", { name: "الدخول", level: 1 })).toBeVisible();
    await sound(page, `sign-in-${name}-ar`);
    await page.setViewportSize({ width: 390, height: 844 });
    await sound(page, `sign-in-${name}-ar-phone`);
  }
  expect(errors).toEqual([]);
});

test("a person sets up two steps, loses the phone and is helped", async ({ page, browser }) => {
  test.setTimeout(240_000);
  const errors = watchErrors(page);
  await signIn(page, "people");
  const name = `Harbi ${run}`, email = `salem.${run}@wahat.example`;
  const { page: visitor, context, password } = await newPerson(page, browser, email, name);
  const { items } = await call<{ items: { id: string }[] }>(page, "GET", `/people?search=${email}`);
  const id = items[0]!.id;
  const toast = (text: string) => expect(page.getByText(text).last()).toBeVisible();
  const enter = async (path = "people") => { await visitor.goto(new URL(path, page.url().replace(/\/admin\/.*/, "/admin/")).href); await visitor.locator("#username").fill(email); await visitor.locator("#password").fill(password); await visitor.locator("#kc-login").click(); };

  await enter(); // The account counts as active after the first sign-in.
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();
  await context.clearCookies();
  await expect.poll(async () => (await call<{ status: string }>(page, "GET", `/people/${id}`)).status, { timeout: 30_000 }).toBe("active");

  await page.goto(`people/${id}`);
  const manage = async () => { await page.getByRole("button", { name: "Manage" }).click(); return page.getByRole("dialog"); };
  await (await manage()).getByRole("button", { name: "Ask to set up again" }).click();
  await toast("The next sign-in will ask for it");
  await sound(page, "person-two-step-asked-en");
  await page.getByRole("dialog").getByRole("button", { name: "Done" }).click();

  await enter();
  await expect(visitor.locator("#kc-totp-secret-key")).toBeVisible();
  await sound(visitor, "sso-code-setup-en");
  const secret = (await visitor.locator("#kc-totp-secret-key").textContent())!;
  await visitor.locator('input[name="totp"]').fill("000000");
  await visitor.locator("#saveTOTPBtn").click();
  await expect(visitor.locator(".field-error").first()).toBeVisible();
  await sound(visitor, "sso-code-setup-wrong-en");
  await visitor.locator('input[name="totp"]').fill(code(secret));
  await visitor.locator("#saveTOTPBtn").click();
  await expect(visitor.locator("#kc-recovery-codes-list li")).toHaveCount(12);
  await sound(visitor, "sso-recovery-codes-en");
  const recovery = (await visitor.locator("#kc-recovery-codes-list li").first().textContent())!;
  await visitor.getByRole("checkbox").check();
  await visitor.locator("#saveRecoveryAuthnCodesBtn").click();
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();
  await context.clearCookies();

  await enter();
  await expect(visitor.getByRole("heading", { level: 1 })).toBeVisible();
  await sound(visitor, "sso-code-en");
  await visitor.locator("#otp").fill("000000");
  await visitor.locator('button[type="submit"]').first().click();
  await expect(visitor.locator("#otp-error")).toBeVisible();
  await sound(visitor, "sso-code-wrong-en");
  await visitor.locator("#try-another-way").click();
  await expect(visitor.locator(".choice").first()).toBeVisible();
  await sound(visitor, "sso-other-ways-en");
  await visitor.locator(".choice", { hasText: /recovery/i }).click();
  await expect(visitor.locator('input[name="recoveryCodeInput"]')).toBeVisible();
  await sound(visitor, "sso-recovery-code-en");
  await visitor.locator('input[name="recoveryCodeInput"]').fill(recovery);
  await visitor.locator('[type="submit"]').first().click();
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();

  await page.goto(`people/${id}/sessions`);
  await expect(page.getByRole("row", { name: /Chrome/ }).first()).toBeVisible();
  await sound(page, "person-sessions-en");
  await page.getByRole("button", { name: "End", exact: true }).first().click();
  await sound(page, "end-session-en");
  await page.getByRole("dialog").getByRole("button", { name: "End session" }).click();
  await toast("The session was ended");
  await page.getByRole("link", { name: "Summary" }).click();
  await expect(page.getByText("Authenticator app")).toBeVisible();
  const box = await manage();
  await expect(box.getByText("11 of 12 left")).toBeVisible();
  await sound(page, "person-two-step-en");
  await box.getByRole("button", { name: "Remove" }).first().click();
  await expect(box.getByText(/less protected/)).toBeVisible();
  await box.getByRole("button", { name: "Remove now" }).click();
  await toast("The method was removed");
  await box.getByRole("button", { name: "Remove" }).first().click();
  await box.getByRole("button", { name: "Remove now" }).click();
  await expect(box.getByText("Not set up")).toHaveCount(3);
  await box.getByRole("button", { name: "Done" }).click();

  // A security key instead of the phone.
  await call(page, "POST", `/people/${id}/two-step`, { method: "webauthn" });
  const cdp = await context.newCDPSession(visitor);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "usb", hasResidentKey: false, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  await context.clearCookies();
  await enter();
  await expect(visitor.locator("#registerWebAuthn")).toBeVisible();
  await sound(visitor, "sso-key-setup-en");
  visitor.once("dialog", (d) => void d.accept("Blue key"));
  await visitor.locator("#registerWebAuthn").click();
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();
  await context.clearCookies();
  await enter();
  await expect(visitor.locator("#authenticateWebAuthnButton")).toBeVisible();
  await sound(visitor, "sso-key-en");
  await visitor.locator("#authenticateWebAuthnButton").click();
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();

  // Too many wrong passwords.
  await context.clearCookies();
  await visitor.goto(page.url());
  for (let i = 0; i < 6; i++) { await visitor.locator("#username").fill(email); await visitor.locator("#password").fill("not it"); await visitor.locator("#kc-login").click(); await expect(visitor.getByRole("alert")).toBeVisible(); }
  await sound(visitor, "sso-locked-en");
  await page.goto(`people/${id}`);
  await expect(page.getByText(/is locked out/)).toBeVisible();
  await sound(page, "person-locked-en");
  await page.goto("sign-in");
  await expect(page.getByText(/is locked out/).first()).toBeVisible();
  await sound(page, "sign-in-overview-locked-en");
  await page.goto(`people/${id}`);
  await page.getByRole("button", { name: "Unlock" }).click();
  await toast("The account is unlocked");
  await page.getByRole("button", { name: "Reset password" }).click();
  await sound(page, "reset-password-en");
  await page.getByText("Require a change at next sign-in").click();
  await page.getByRole("button", { name: "Require change" }).click();
  await expect(page.getByText("Must change")).toBeVisible();
  await arabic(page);
  await sound(page, "person-security-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "person-security-ar-phone");
  expect(errors).toEqual([]);
});
