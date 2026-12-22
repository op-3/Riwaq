import { readFileSync, writeFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { admin, code } from "./administrator";

const env = (name: string) => process.env[name]!;

/** An operation's page, followed until it says what it should; a failure is told at once, with the page's words. */
async function finished(page: Page, words: string) {
  const done = page.getByText(words), failed = page.getByText("Failed", { exact: true }).first();
  await expect(done.or(failed).first()).toBeVisible({ timeout: 10 * 60_000 });
  if (await failed.isVisible()) throw new Error(`it failed: ${await page.locator("main").innerText()}`);
}

const next = (page: Page) => page.getByRole("button", { name: "Continue", exact: true }).click();

test("a new server is set up through the wizard, and its administrator signs in to Admin", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));

  // The wizard is at the server's own address. The code of the first run was replaced by the rerun.
  await page.goto(`https://${env("RIWAQ_TEST_BIND")}/`);
  await expect(page).toHaveURL(/\/setup$/);
  await expect(page.getByRole("heading", { name: "Set up Riwaq on your server" })).toBeVisible();
  await page.getByLabel("Setup code").fill(env("RIWAQ_FIRST_CODE"));
  await page.getByRole("button", { name: "Start setup" }).click();
  await expect(page.getByText("This setup code is not right.")).toBeVisible();
  await page.getByLabel("Setup code").fill(env("RIWAQ_SETUP_CODE"));
  await page.getByRole("button", { name: "Start setup" }).click();

  // What the installer measured, and the Agent answering now.
  await expect(page.getByRole("heading", { name: "This server is ready" })).toBeVisible();
  await expect(page.getByText("Ubuntu 24.04")).toBeVisible();
  await expect(page.locator("li", { hasText: "Riwaq Agent" })).toContainText("Running");
  await expect(page.getByText("Not measured")).toHaveCount(0);
  await next(page);

  await expect(page.getByRole("heading", { name: "Your organization" })).toBeVisible();
  await page.getByLabel("Name (English)").fill("Wahat Authority");
  await page.getByLabel("Name (Arabic)").fill("هيئة الواحات");
  await page.getByLabel("Default language").selectOption("en");
  await page.getByLabel("Time zone").selectOption("Asia/Riyadh");
  await next(page);

  await expect(page.getByRole("heading", { name: "Create the first administrator" })).toBeVisible();
  await page.getByLabel("First name").fill(admin.first);
  await page.getByLabel("Last name").fill(admin.last);
  await page.getByLabel("Email").fill(admin.email);
  await page.getByLabel("Password", { exact: true }).fill("short");
  await next(page);
  await expect(page.getByText("This password is too short")).toBeVisible();
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await next(page);

  // The organization's own certificate: one that does not fit is refused, the right one is accepted.
  await expect(page.getByRole("heading", { name: "Where will people open Riwaq?" })).toBeVisible();
  await page.getByLabel("Domain").fill("riwaq.localhost");
  await page.getByRole("radio", { name: /Upload our own certificate/ }).check();
  await page.getByLabel("Certificate", { exact: true }).fill(readFileSync(env("RIWAQ_CERT"), "utf8"));
  await page.getByLabel("Private key").fill("-----BEGIN EC PRIVATE KEY-----\nnot a key\n-----END EC PRIVATE KEY-----\n");
  await page.getByRole("button", { name: "Upload certificate" }).click();
  await expect(page.getByText("The certificate and the key do not belong together")).toBeVisible();
  await page.getByLabel("Private key").fill(readFileSync(env("RIWAQ_KEY"), "utf8"));
  await page.getByRole("button", { name: "Upload certificate" }).click();
  await expect(page.getByText("A certificate for these addresses is uploaded.")).toBeVisible();

  // The organization's own certificate authority, for its directory: a server certificate is refused, the authority
  // is shown before it is kept.
  const pem = page.getByLabel("Authority certificate (PEM)");
  await pem.fill(readFileSync(env("RIWAQ_LDAP_LEAF"), "utf8"));
  await page.getByRole("button", { name: "Check", exact: true }).click();
  await expect(page.getByText("This is not an authority's certificate. Add the authority that signed it")).toBeVisible();
  await pem.fill(readFileSync(env("RIWAQ_DIRECTORY_CA"), "utf8"));
  await page.getByRole("button", { name: "Check", exact: true }).click();
  await expect(page.getByText("SHA-256 fingerprint")).toBeVisible();
  await expect(page.getByText("CN=Wahat Directory CA", { exact: false }).first()).toBeVisible();
  await page.getByRole("button", { name: "Trust these" }).click();
  await expect(page.getByRole("button", { name: "Remove", exact: true })).toBeVisible();
  await next(page);

  await expect(page.getByRole("heading", { name: "Email server" })).toBeVisible();
  await page.getByRole("button", { name: "Skip" }).click();

  await expect(page.getByRole("heading", { name: "Starting security level" })).toBeVisible();
  await page.getByRole("radio", { name: /Standard/ }).check();
  await next(page);

  // Riwaq Drive is chosen unless it is left out. scripts/upkeep-test.sh lets setup install it; this test installs it
  // later from the Application Center.
  await expect(page.getByRole("heading", { name: "Choose apps" })).toBeVisible();
  const withDrive = process.env.RIWAQ_DRIVE_FROM === "setup";
  const chooseDrive = page.getByRole("checkbox", { name: /^Install\W*Riwaq Drive\W*$/ });
  await expect(chooseDrive).toBeChecked();
  // Riwaq Meet is not, since it needs ports of its own. Chosen, it adds a step.
  const chooseMeet = page.getByRole("checkbox", { name: /^Install\W*Riwaq Meet\W*$/ });
  await expect(chooseMeet).not.toBeChecked();
  if (withDrive) await chooseMeet.check(); else await chooseDrive.uncheck();
  await next(page);
  if (withDrive) {
    await expect(page.getByRole("heading", { name: "Meetings", level: 1 })).toBeVisible();
    await page.getByLabel("Public address for media").fill("not an address");
    await next(page);
    await expect(page.getByText("Enter an IPv4 address, such as 203.0.113.24")).toBeVisible();
    await page.getByLabel("Public address for media").fill(env("RIWAQ_MEDIA_IP"));
    await next(page);
  }

  await expect(page.getByRole("heading", { name: "Check and install" })).toBeVisible();
  const review = page.locator("dl");
  for (const text of ["Wahat Authority", admin.email, "riwaq.localhost, own certificate", "Wahat Directory CA", "Managed by Riwaq, on this server", "Not set up", "Standard",
    withDrive ? "Riwaq Drive, Riwaq Meet" : "None now, the Application Center later"]) await expect(review).toContainText(text);
  await page.getByRole("button", { name: "Install Riwaq" }).click();

  // The real install: the Agent starts the services, the wizard sets up the sign-in service and the organization.
  await expect(page.getByRole("heading", { name: "Installing Riwaq" })).toBeVisible();
  const ready = page.getByRole("heading", { name: "Riwaq is ready" });
  const stopped = page.getByRole("heading", { name: "Installation stopped" });
  await expect(ready.or(stopped)).toBeVisible({ timeout: 12 * 60_000 });
  if (await stopped.isVisible()) throw new Error(`the installation stopped: ${await page.locator("main").innerText()}`);
  // Inserted values are isolated with invisible direction marks, as in every message.
  await expect(page.getByText(/Sign in as \W*noura@wahat\.example\W* to add people\./)).toBeVisible();
  await expect(page.getByText(/Setup is closed/)).toBeVisible({ timeout: 30_000 });
  await page.screenshot({ path: "../../test-results/install/complete.png" });

  // The installed Admin, at the chosen address with the uploaded certificate, through the sign-in service.
  await page.getByRole("link", { name: "Sign in to Admin" }).click();
  await expect(page).toHaveURL(/^https:\/\/riwaq\.localhost\/sso\//);
  await page.locator("#username").fill(admin.email);
  await page.locator("#password").fill(admin.password);
  await page.locator("#kc-login").click();
  // The standard level chosen in the wizard asks administrators for two steps: the first sign-in sets one up.
  const secret = page.locator("#kc-totp-secret-key");
  await expect(secret).toBeVisible({ timeout: 30_000 });
  const key = (await secret.textContent())!;
  writeFileSync(`${env("RIWAQ_SESSION")}.key`, key); // the tests after this one confirm the sign-in with it
  await page.locator('input[name="totp"]').fill(code(key));
  await page.locator("#saveTOTPBtn").click();
  const inAdmin = () => /^https:\/\/riwaq\.localhost\/admin\//.test(page.url());
  const recovery = page.locator("#saveRecoveryAuthnCodesBtn");
  await expect.poll(async () => inAdmin() || (await recovery.isVisible())).toBe(true);
  if (await recovery.isVisible()) { await page.getByRole("checkbox").check(); await recovery.click(); }
  await expect(page).toHaveURL(/^https:\/\/riwaq\.localhost\/admin\//);
  await expect(page.getByRole("heading", { level: 1 })).toContainText(admin.first);

  // A directory whose certificate the authority given to setup signed: LDAPS and STARTTLS work. A second directory,
  // signed by an authority nobody added, is refused with the reason, until that authority is added in Admin.
  const test = async (server: string, way: "LDAPS" | "STARTTLS", works: boolean) => {
    await page.getByLabel("Server").fill(server);
    await page.getByRole("button", { name: way }).click();
    await page.getByRole("button", { name: "Test connection" }).click();
    const expected = works ? page.getByText(/Connection works/) : page.getByText("The directory's certificate is signed by an authority Riwaq does not trust.", { exact: false });
    await expect(expected).toBeVisible({ timeout: 30_000 });
  };
  const directoryForm = async () => {
    await page.goto("https://riwaq.localhost/admin/sign-in/providers");
    await page.getByRole("button", { name: "Add provider" }).click();
    await page.getByRole("menuitem", { name: "Directory (Active Directory or LDAP)" }).click();
    await page.getByRole("button", { name: "LDAP", exact: true }).click();
    await page.getByLabel("Name", { exact: true }).fill("Head office");
    await page.getByLabel("Search base").fill("dc=wahat,dc=example");
    await page.getByLabel("Service account").fill("cn=admin,dc=wahat,dc=example");
    await page.getByLabel("Password", { exact: true }).fill("dir-test");
  };
  await directoryForm();
  await test("ldap.wahat.test", "LDAPS", true);
  await test("ldap.wahat.test", "STARTTLS", true);
  await test("ldap2.wahat.test", "LDAPS", false);
  await test("ldap2.wahat.test", "STARTTLS", false);

  await page.goto("https://riwaq.localhost/admin/security/authorities");
  await expect(page.locator("li", { hasText: "Wahat Directory CA" })).toBeVisible();
  await page.getByRole("button", { name: "Add authority" }).click();
  await page.getByLabel("Authority certificate (PEM)").fill(readFileSync(env("RIWAQ_BRANCH_CA"), "utf8"));
  await page.getByRole("button", { name: "Check", exact: true }).click();
  await expect(page.getByRole("dialog").getByText("CN=Wahat Branch CA", { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "Trust", exact: true }).click();
  // The Agent writes it and restarts the sign-in service; its operation page follows it to the end.
  await expect(page).toHaveURL(/\/admin\/monitoring\/agent\/operations\//);
  await expect(page.getByText("Done", { exact: true }).first()).toBeVisible({ timeout: 6 * 60_000 });
  await expect(page.getByText("Failed", { exact: true })).toHaveCount(0);
  await page.goto("https://riwaq.localhost/admin/security/authorities");
  await expect(page.locator("li", { hasText: "Wahat Branch CA" })).toBeVisible();

  await directoryForm();
  await test("ldap2.wahat.test", "LDAPS", true);
  await test("ldap2.wahat.test", "STARTTLS", true);

  // Riwaq Drive, installed from the Application Center: from the release this server runs, by the Agent, with a
  // backup first. Then it opens at its path for someone given access, with the same sign-in.
  await page.goto("https://riwaq.localhost/admin/apps/center");
  await expect(page.getByRole("heading", { level: 2, name: "Riwaq Drive" })).toBeVisible();
  if (withDrive) {
    // Setup installed it: the Application Center offers to manage it, not to install it again.
    await expect(page.getByRole("link", { name: /^Manage\W*Riwaq (Drive|Meet)/ })).toHaveCount(2);
    await expect(page.getByText(/^Installed, version /)).toHaveCount(2);
  } else {
    await page.getByRole("link", { name: /^Install\s*Riwaq Drive$/ }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Riwaq Drive" })).toBeVisible();
    await expect(page.getByText("Ready", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Install", exact: true }).click();
    const confirm = page.getByRole("dialog");
    await expect(confirm.getByText("https://riwaq.localhost/drive/")).toBeVisible();
    await expect(confirm.getByRole("checkbox", { name: "Back up before installing" })).toBeChecked();
    await confirm.getByRole("button", { name: "Install", exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/monitoring\/agent\/operations\//);
    // Admin and the web server restart near the end: the page keeps what it showed and catches up.
    await finished(page, "Riwaq Drive is installed");
  }

  // Riwaq Meet, with the media server, the recorder and live captions: asked for in one form, installed in one operation.
  if (!withDrive) {
    await page.goto("https://riwaq.localhost/admin/apps/center");
    // Live captions wait for it.
    await expect(page.getByRole("listitem", { name: "Live captions" })).toContainText(/Needs \W*Riwaq Meet/);
    await page.getByRole("link", { name: /^Install\W*Riwaq Meet/ }).click();
    await page.getByRole("button", { name: "Install", exact: true }).click();
    await page.getByLabel("Public address for media").fill(env("RIWAQ_MEDIA_IP"));
    await expect(page.getByRole("switch", { name: "Recording" })).toBeChecked();
    await page.getByRole("switch", { name: "Live captions" }).click();
    await page.screenshot({ path: "../../test-results/install/meet-setup.png", fullPage: true });
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    const confirm = page.getByRole("dialog");
    await expect(confirm).toContainText("https://riwaq.localhost/meet/");
    await confirm.getByRole("button", { name: "Install", exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/monitoring\/agent\/operations\//);
    await finished(page, "Riwaq Meet is installed");
  }

  // Nobody has it yet; the administrator gives it to themselves.
  const owner = await page.evaluate(async (email) => {
    const res = await fetch(`/admin/api/v1/people?search=${encodeURIComponent(email)}`, { headers: { "X-Riwaq-Request": "1" } });
    return ((await res.json()) as { items: { id: string; email: string }[] }).items.find((p) => p.email === email)!.id;
  }, admin.email);
  for (const app of ["drive", "meet"]) {
    const given = await page.evaluate(async ([app, id]) => (await fetch(`/admin/api/v1/apps/${app}/people/${id}`, { method: "PUT", headers: { "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: JSON.stringify({ allow: true, until: null }) })).status, [app, owner]);
    expect(given).toBe(200);
  }
  await expect(async () => {
    await page.goto("https://riwaq.localhost/drive/");
    await expect(page.getByRole("heading", { level: 1, name: /^Hello, / })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000, intervals: [2_000, 5_000] });
  // Its storage answers: an empty Drive says how much it holds, measured.
  await page.goto("https://riwaq.localhost/drive/storage");
  await expect(page.getByRole("heading", { level: 1, name: "Storage" })).toBeVisible();
  await expect(async () => {
    await page.goto("https://riwaq.localhost/meet/");
    await expect(page.getByRole("heading", { level: 1, name: /^Good / })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 90_000, intervals: [2_000, 5_000] });
  // Portal lists them.
  await page.goto("https://riwaq.localhost/");
  // Portal names its apps by their short name.
  const tile = page.getByRole("link", { name: /^Drive\b/ });
  await expect(tile).toBeVisible({ timeout: 30_000 });
  await expect(tile).toHaveAttribute("href", "/open/drive");
  await expect(page.getByRole("link", { name: /^Meet\b/ })).toHaveAttribute("href", "/open/meet");
  expect(errors).toEqual([]);
  // meet.spec.ts goes on as this administrator.
  await page.context().storageState({ path: env("RIWAQ_SESSION") });
});
