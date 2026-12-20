import { expect, test } from "@playwright/test";
import { call, mailServer, readMail, signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
type Templates = { templates: { id: string; langs: Record<"en" | "ar", { subject: string; title: string; text: string; button: string; custom: boolean }> }[] };

test("an administrator rewords the invitation email and the sign-in service sends it that way", async ({ page }) => {
  test.setTimeout(180_000);
  const errors = watchErrors(page);
  await signIn(page, "");
  await call(page, "DELETE", "/settings/mail/templates/invitation/en");
  const organization = (await call<{ nameEn: string }>(page, "GET", "/organization")).nameEn;
  const mail = await mailServer();
  await call(page, "PUT", "/settings/mail", { host: "host.docker.internal", port: mail.port, security: "none", username: "", password: null, fromAddress: "riwaq@wahat.example", fromName: "Wahat" });

  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Settings" }).click();
  await page.getByRole("link", { name: "Email", exact: true }).click();
  const templates = page.getByRole("region", { name: "Templates" });
  await expect(templates.getByRole("listitem").filter({ hasText: "Invitation" })).toContainText("Standard wording");
  await sound(page, "email-templates-en");
  await templates.getByRole("link", { name: /Invitation/ }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Invitation" })).toBeVisible();

  // Arabic first, as approved; the test changes the English wording.
  await expect(page.getByLabel("Subject")).toHaveValue("حسابك في رِواق بانتظارك");
  await page.getByRole("group", { name: "Language" }).getByRole("button", { name: "English" }).click();
  await expect(page.getByLabel("Subject")).toHaveValue("Your Riwaq account is waiting");
  await expect(page.getByRole("button", { name: "Restore default" })).toBeDisabled();
  const subject = `Join us ${run}`;
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Heading").fill("Welcome to {organization}");
  await page.getByLabel("Message").fill("It's <b>ready</b> & waiting.\nSee you at ");
  await page.getByRole("button", { name: "{organization}" }).click();
  await expect(page.getByLabel("Message")).toHaveValue("It's <b>ready</b> & waiting.\nSee you at {organization}");
  await page.getByLabel("Button").fill("Begin");
  const preview = page.getByRole("region", { name: "Preview" });
  await expect(preview).toContainText(`Welcome to ${organization}`);
  await expect(preview).toContainText(`See you at ${organization}`);
  await expect(preview).toContainText("<b>ready</b>");
  await sound(page, "email-template-en");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Restore default" })).toBeEnabled();

  // The sign-in service sends what was saved. The change reaches it within seconds, so the invitation is
  // repeated until the new wording arrives.
  const email = `e2e-template-${run}@wahat.example`;
  await call(page, "POST", "/invitations", { emails: [email], departmentId: null, groupId: null, days: 7 });
  const worded = () => mail.messages.find((m) => m.includes(email) && m.includes(subject));
  await expect(async () => {
    if (!worded()) {
      const person = (await call<{ items: { id: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(email)}`)).items[0]!;
      await call(page, "POST", `/people/${person.id}/invite`, { days: 7 });
    }
    await expect.poll(worded, { timeout: 8000 }).toBeTruthy();
  }).toPass({ timeout: 60_000 });
  const { body } = readMail(worded()!);
  expect(body).toContain(`Welcome to ${organization}`);
  expect(body).toContain("&lt;b&gt;ready&lt;/b&gt; &amp; waiting.");
  expect(body).not.toContain("<b>ready</b>");
  expect(body).toContain(`See you at ${organization}`);
  expect(body).toMatch(/>\s*Begin\s*<\/a>/);
  expect(worded()!).toContain("It's <b>ready</b> & waiting."); // the plain text part says it as written

  // The standard wording comes back.
  await page.getByRole("button", { name: "Restore default" }).click();
  await expect(page.getByText("The standard wording is back")).toBeVisible();
  await expect(page.getByLabel("Subject")).toHaveValue("Your Riwaq account is waiting");
  const saved = await call<Templates>(page, "GET", "/settings/mail/templates");
  expect(saved.templates.find((x) => x.id === "invitation")!.langs.en.custom).toBe(false);
  const audit = JSON.stringify(await call(page, "GET", "/audit?pageSize=10"));
  expect(audit).toContain("mail.template_restore");

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "الدعوة" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "email-template-ar-phone");

  mail.close();
  const people = await call<{ items: { id: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(email)}`);
  for (const p of people.items) await call(page, "POST", `/people/${p.id}/delete`, { reason: "End of the templates test" });
  expect(errors).toEqual([]);
});
