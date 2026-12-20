import { expect, test } from "@playwright/test";
import { call, mailServer, newPerson, owner, signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
type Alert = { id: string; email: string; count: number; level: string; locked: boolean; closedAt: string | null };

test("repeated failed sign-ins raise an alert that an administrator reviews and closes", async ({ page, browser }) => {
  test.setTimeout(240_000);
  const errors = watchErrors(page);
  await signIn(page, "");
  const email = `e2e-alert-${run}@wahat.example`, last = `Alert ${run}`;
  const person = await newPerson(page, browser, email, last);
  await person.context.close();
  // A mail server of the test's own, so that the email about the alert can be read.
  const mail = await mailServer();
  await call(page, "PUT", "/settings/mail", { host: "127.0.0.1", port: mail.port, security: "none", username: "", password: null, fromAddress: "riwaq@wahat.example", fromName: "Wahat" });

  // Someone tries their password again and again.
  const stranger = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const visitor = await stranger.newPage();
  await visitor.goto("people");
  await visitor.locator("#kc-page-title").waitFor();
  const other = visitor.locator('a[href="#another"]');
  if (await other.isVisible()) await other.click();
  for (let i = 0; i < 6; i++) {
    await visitor.locator("#username").fill(email);
    await visitor.locator("#password").fill(`not it ${i}`);
    await visitor.locator("#kc-login").click();
    await visitor.waitForLoadState();
    await expect(visitor.locator("#password")).toBeVisible();
  }
  await stranger.close();

  // Riwaq reads the sign-in service's records and looks for this once a minute.
  const open = async () => (await call<{ items: Alert[] }>(page, "GET", "/security/alerts")).items.find((a) => a.email === email);
  await expect.poll(open, { timeout: 150_000, intervals: [3000] }).toBeTruthy();
  const alert = (await open())!;
  expect(alert.count).toBeGreaterThanOrEqual(5);

  // The people who may view Security are told: by the bell in Riwaq...
  await page.reload();
  await page.getByRole("button", { name: /Notifications, \d+ unread/ }).click();
  const panel = page.getByRole("dialog", { name: "Notifications" });
  const notice = panel.getByRole("link").filter({ hasText: run }).first();
  await expect(notice).toContainText(/Failed sign-ins|Account locked/);
  await expect(notice).toContainText(/\d+\s*failed attempts/);
  await sound(page, "notifications-panel-en");
  await panel.getByRole("button", { name: "Mark all read" }).click();
  await expect(page.getByRole("button", { name: "Notifications", exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Mark all read" })).toHaveCount(0);
  await notice.click();
  await expect(page.getByRole("heading", { level: 1, name: /failed sign-ins/ })).toBeVisible();
  await expect(panel).toBeHidden();

  // ...and by email, with a link to the alert.
  const text = (m: string) => Buffer.from(m.slice(m.indexOf("\r\n\r\n") + 4).replace(/\r\n/g, ""), "base64").toString("utf8");
  const mine = () => mail.messages.find((m) => m.includes(`To: <${owner.email}>`) && text(m).includes(`/security/alerts/${alert.id}`));
  await expect.poll(mine, { timeout: 60_000, intervals: [2000] }).toBeTruthy();
  expect(text(mine()!)).toMatch(/Review the alert|راجع التنبيه/);

  // What is told and how is a setting, and what was sent is listed.
  await page.getByRole("button", { name: "Notifications", exact: true }).click();
  await panel.getByRole("link", { name: "Notification settings" }).click();
  const byEmail = page.getByRole("switch", { name: /Security.*by email/ });
  await expect(byEmail).toBeChecked();
  await expect(page.getByRole("switch", { name: /Security.*in Riwaq/ })).toBeChecked();
  // Updates and backup are told about too, both ways unless changed.
  // The topic is set apart with direction marks, so the names are matched as patterns, as Security's is above.
  for (const name of [/Updates.*in Riwaq/, /Updates.*by email/, /Backup.*in Riwaq/, /Backup.*by email/]) await expect(page.getByRole("switch", { name })).toBeChecked();
  await expect(page.getByRole("button", { name: "Save" })).toBeDisabled();
  await byEmail.click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.reload();
  await expect(byEmail).not.toBeChecked();
  await byEmail.click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("button", { name: "Save" })).toBeDisabled();
  expect((await call<{ security: { email: boolean; inApp: boolean } }>(page, "GET", "/settings/notifications")).security).toEqual({ inApp: true, email: true });
  await sound(page, "notification-settings-en");
  await page.getByRole("link", { name: "Delivery history" }).click();
  await page.getByRole("searchbox").fill(owner.email);
  const sent = page.getByRole("row").filter({ hasText: run }).first();
  await expect(sent).toContainText("Sent");
  await expect(sent).toContainText(owner.email);
  await sound(page, "notification-history-en");

  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Security" }).click();
  await page.getByRole("link", { name: "Alerts" }).click();
  const row = page.getByRole("row").filter({ hasText: email });
  await expect(row).toContainText(/\d+\s*failed sign-ins/);
  await expect(row).toContainText(alert.locked ? "High" : "Medium");
  await sound(page, "alerts-en");
  await row.getByRole("link", { name: new RegExp(`Review the alert about.*${run}`) }).click();

  await expect(page.getByRole("heading", { level: 1, name: /failed sign-ins/ })).toBeVisible();
  const happened = page.getByRole("region", { name: "What happened" });
  expect(await happened.getByRole("listitem").count()).toBeGreaterThanOrEqual(5);
  await expect(happened.getByText("Wrong password or code").first()).toBeVisible();
  await expect(page.getByRole("region", { name: "Account" })).toContainText(email);
  const details = await call<{ ip: string; yourAddress: boolean }>(page, "GET", `/security/alerts/${alert.id}`);
  await expect(page.getByRole("region", { name: "Address" })).toContainText(details.ip);
  await sound(page, "alert-en");
  if (details.yourAddress) {
    // Nobody blocks their own address.
    await expect(page.getByRole("region", { name: "Address" })).toContainText("This is your own address.");
    await expect(page.getByRole("button", { name: "Block address" })).toHaveCount(0);
  } else {
    // The address can be blocked from here. It then stands in the list of networks, from where the test removes it again.
    await page.getByRole("button", { name: "Block address" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Block address" }).click();
    await expect(page.getByRole("dialog")).toBeHidden();
    const nets = await call<{ blocked: { id: string; cidr: string; name: string }[] }>(page, "GET", "/security/networks");
    const made = nets.blocked.filter((b) => b.cidr.startsWith(`${details.ip}/`));
    expect(made).toHaveLength(1);
    expect(made[0]!.name).toContain("Alert");
    await call(page, "DELETE", `/security/networks/${made[0]!.id}`);
  }

  await page.getByRole("button", { name: "Close alert" }).click();
  await expect(page.getByText(/Closed .* by/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Close alert" })).toHaveCount(0);
  expect(await open()).toBeUndefined();
  await page.getByRole("link", { name: "Alerts" }).first().click();
  await expect(page.getByRole("row").filter({ hasText: email })).toHaveCount(0);
  await page.getByRole("group", { name: "Show" }).getByRole("button", { name: "Closed" }).click();
  await expect(page.getByRole("row").filter({ hasText: email })).toHaveCount(1);

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("link", { name: "التنبيهات" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "alerts-ar-phone");
  await page.getByRole("row").filter({ hasText: email }).getByRole("link").click();
  await expect(page.getByRole("region", { name: "ما الذي حدث" })).toBeVisible();
  await sound(page, "alert-ar-phone");

  await page.goto("settings/notifications");
  await expect(page.getByRole("switch", { name: /الأمان.*بالبريد/ })).toBeChecked();
  await sound(page, "notification-settings-ar-phone");
  await page.goto("settings/notifications/history");
  await expect(page.getByRole("row").nth(1)).toBeVisible();
  await sound(page, "notification-history-ar-phone");
  mail.close();

  // The account is removed again.
  const people = await call<{ items: { id: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(email)}`);
  for (const p of people.items) await call(page, "POST", `/people/${p.id}/delete`, { reason: "End of the alerts test" });
  expect(errors).toEqual([]);
});
