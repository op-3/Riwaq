import { expect, test } from "@playwright/test";
import { mailServer, readMail, signIn, sound, watchErrors } from "./helpers";

const run = Date.now().toString(36);

test("an administrator sets up email and invites someone, who then signs in", async ({ page, browser }) => {
  test.setTimeout(120_000);
  const errors = watchErrors(page);
  const mail = await mailServer();
  await signIn(page, "settings/email");
  await page.getByLabel("Server", { exact: true }).fill("bad host");
  await page.getByRole("button", { name: "None" }).or(page.getByRole("radio", { name: "None" })).first().click();
  await page.getByLabel("User name").fill("");
  await page.getByLabel("Sender address").fill("riwaq@wahat.example");
  await page.getByLabel("Sender name").fill(`Wahat ${run}`);
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Enter a server name, such as mail.example.com")).toBeVisible();
  await page.getByLabel("Server", { exact: true }).fill("127.0.0.1");
  await page.getByLabel("Port").fill(String(mail.port));
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Changes saved")).toBeVisible();
  await page.getByRole("button", { name: "Send test email" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Send test email" }).click();
  await expect(dialog.getByText(/The mail server accepted it in/)).toBeVisible();
  expect(mail.messages.pop()).toContain("To: <noura@wahat.example>");
  await sound(page, "settings-test-email-en");
  await dialog.getByRole("button", { name: "Close" }).last().click();
  await sound(page, "settings-email-en");
  await expect(dialog).toBeHidden();
  await page.getByLabel("Server", { exact: true }).fill("host.docker.internal"); // Invitations leave from Keycloak's container.
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Send test email" })).toBeEnabled();

  const email = `reem.${run}@wahat.example`;
  await page.getByRole("link", { name: "People" }).first().click();
  await page.getByRole("button", { name: "Invite" }).click();
  const box = dialog.getByLabel("Email addresses");
  await box.fill(`Reem <${email}>, noura@wahat.example, reem@wahat `);
  await expect(dialog.getByText(/reem@wahat\W* is not a full email address/)).toBeVisible();
  await expect(dialog.getByRole("button", { name: /Send 2 invitations/ })).toBeDisabled();
  await sound(page, "invite-en");
  await dialog.getByRole("button", { name: /Remove .*reem@wahat\W*$/ }).click();
  await dialog.getByRole("button", { name: /Send 2 invitations/ }).click();
  await expect(page.getByText(/The invitation is on its way\. 1 address already has an account\./)).toBeVisible();

  // Undelivered invitations of earlier runs may arrive here as well.
  const mine = () => mail.messages.find((m) => m.includes(`To: ${email}`) || m.includes(`<${email}>`));
  await expect.poll(mine, { timeout: 30_000 }).toBeTruthy();
  const message = mine()!;
  const { body, link } = readMail(message);
  expect(body).toMatch(/Set up your account[\s\S]*for 7 days/);
  const visitor = await (await browser.newContext()).newPage();
  await visitor.setContent(body);
  await sound(visitor, "email-invitation-en");
  await visitor.goto(link);
  await expect(visitor.getByRole("heading", { name: "Welcome to Riwaq" })).toBeVisible();
  await sound(visitor, "sso-welcome-en");
  await visitor.getByRole("link", { name: "Continue" }).click();
  const password = `a phrase for ${run}`;
  for (let step = 0; step < 2; step++) {
    await expect(visitor.locator("form")).toBeVisible();
    if (await visitor.locator("#password-new").count()) {
      await visitor.locator("#password-new").fill("short");
      await sound(visitor, "sso-password-en");
      await visitor.locator("#password-new").fill(password);
      await visitor.locator("#password-confirm").fill(password);
    } else {
      await sound(visitor, "sso-name-en");
      await visitor.locator("#firstName").fill("Reem");
      await visitor.locator("#lastName").fill(`Nasser ${run}`);
    }
    await visitor.locator('form [type="submit"]').first().click();
    await visitor.waitForLoadState();
  }
  await expect(visitor.getByRole("heading", { name: "Your account is ready" })).toBeVisible();
  await sound(visitor, "sso-ready-en");
  await visitor.goto(page.url());
  await visitor.locator("#username").fill(email);
  await visitor.locator("#password").fill(password);
  await visitor.locator("#kc-login").click();
  await expect(visitor.getByText("You can't open Admin")).toBeVisible();

  // Admin learns the name and the first sign-in from Keycloak.
  await expect(async () => {
    await page.goto(`people?search=${email}`);
    await expect(page.getByRole("link", { name: `Reem Nasser ${run}` })).toBeVisible({ timeout: 2000 });
  }).toPass({ timeout: 30_000 });
  await expect(page.getByRole("row", { name: /Reem/ })).toContainText("Active");

  // An invitation that cannot be delivered is shown as such.
  mail.close();
  await page.getByRole("button", { name: "Invite" }).click();
  await box.fill(`late.${run}@wahat.example`);
  await dialog.getByRole("button", { name: "Send invitation" }).click();
  await expect(dialog).toBeHidden();
  await page.getByRole("searchbox").fill(`late.${run}`);
  await page.getByRole("link", { name: `late.${run}@wahat.example` }).click();
  await expect(page).toHaveURL(/\/people\/[0-9a-f-]{36}$/);
  await expect(async () => {
    await page.reload();
    await expect(page.getByText("The invitation could not be sent")).toBeVisible({ timeout: 2000 });
  }).toPass({ timeout: 30_000 });
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByText("تعذر إرسال الدعوة")).toBeVisible();
  await sound(page, "person-invitation-failing-ar");
  await page.goto("settings/email");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await sound(page, "settings-email-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "settings-email-ar-phone");
  await page.goto("people");
  await page.getByRole("button", { name: "دعوة" }).click();
  await box.or(dialog.getByLabel("عناوين البريد")).first().fill("huda@wahat.example, zayd@wahat.example ");
  await sound(page, "invite-ar-phone");
  expect(errors).toEqual([]);
});
