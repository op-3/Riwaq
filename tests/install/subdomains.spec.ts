import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { admin, setUpTwoStep } from "./administrator";
import { answered, api, env, guest, seesOther, setMedia, startMeeting, watch } from "./meetings";

// The other address layout, a name for every app, from the wizard to a meeting through the media server and the relay.
// Run by scripts/install-test.sh with RIWAQ_TEST_LAYOUT=subdomains.
const at = (app: string) => `https://${app}.riwaq.localhost`;
const next = (page: Page) => page.getByRole("button", { name: "Continue", exact: true }).click();

test("Riwaq with an address for each app is set up, and people meet in it", async ({ page, browser }) => {
  await watch(page);
  await page.goto(`https://${env("RIWAQ_TEST_BIND")}/`);
  await page.getByLabel("Setup code").fill(env("RIWAQ_SETUP_CODE"));
  await page.getByRole("button", { name: "Start setup" }).click();
  await expect(page.getByRole("heading", { name: "This server is ready" })).toBeVisible();
  await next(page);
  await page.getByLabel("Name (English)").fill("Wahat Authority");
  await page.getByLabel("Name (Arabic)").fill("هيئة الواحات");
  await next(page);
  await page.getByLabel("First name").fill(admin.first);
  await page.getByLabel("Last name").fill(admin.last);
  await page.getByLabel("Email").fill(admin.email);
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await next(page);
  await page.getByLabel("Domain").fill("riwaq.localhost");
  await page.getByRole("button", { name: "An address per product" }).click();
  await page.getByRole("radio", { name: /Upload our own certificate/ }).check();
  await page.getByLabel("Certificate", { exact: true }).fill(readFileSync(env("RIWAQ_CERT"), "utf8"));
  await page.getByLabel("Private key").fill(readFileSync(env("RIWAQ_KEY"), "utf8"));
  await page.getByRole("button", { name: "Upload certificate" }).click();
  await expect(page.getByText("A certificate for these addresses is uploaded.")).toBeVisible();
  await next(page);
  await page.getByRole("button", { name: "Skip" }).click();
  await page.getByRole("radio", { name: /Standard/ }).check();
  await next(page);
  await page.getByRole("checkbox", { name: /^Install\W*Riwaq Meet\W*$/ }).check();
  await next(page);
  await page.getByLabel("Public address for media").fill(env("RIWAQ_MEDIA_IP"));
  await next(page);
  await expect(page.getByRole("heading", { name: "Check and install" })).toBeVisible();
  await expect(page.locator("dl")).toContainText("meet.riwaq.localhost");
  await page.getByRole("button", { name: "Install Riwaq" }).click();
  const ready = page.getByRole("heading", { name: "Riwaq is ready" }), stopped = page.getByRole("heading", { name: "Installation stopped" });
  await expect(ready.or(stopped)).toBeVisible({ timeout: 14 * 60_000 });
  if (await stopped.isVisible()) throw new Error(`the installation stopped: ${await page.locator("main").innerText()}`);
  await expect(page.getByText(/Setup is closed/)).toBeVisible({ timeout: 60_000 });

  await page.getByRole("link", { name: "Sign in to Admin" }).click();
  await expect(page).toHaveURL(/^https:\/\/sso\.riwaq\.localhost\//);
  await page.locator("#username").fill(admin.email);
  await page.locator("#password").fill(admin.password);
  await page.locator("#kc-login").click();
  await setUpTwoStep(page);
  await expect(page).toHaveURL(new RegExp(`^${at("admin")}/`));

  const people = (await api(page, "GET", "/api/v1/people")).body.items as { id: string; email: string }[];
  const me = people.find((p) => p.email === admin.email)!.id;
  for (const app of ["drive", "meet"]) expect((await api(page, "PUT", `/api/v1/apps/${app}/people/${me}`, { allow: true, until: null })).status).toBe(200);
  await setMedia(page, { allowed: ["direct", "sfu"], default: "sfu" });

  // Every app at its own name, with one sign-in; Portal leads to each.
  await page.goto(`${at("portal")}/`);
  for (const [name, app] of [[/^Drive\b/, "drive"], [/^Meet\b/, "meet"]] as const) {
    await expect(page.getByRole("link", { name })).toBeVisible({ timeout: 90_000 });
    await expect(async () => {
      await page.goto(`${at("portal")}/open/${app}`);
      await expect(page).toHaveURL(new RegExp(`^${at(app)}/`), { timeout: 15_000 });
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible({ timeout: 5_000 });
    }).toPass({ timeout: 90_000 });
    await page.goto(`${at("portal")}/`);
  }

  const code = await startMeeting(page);
  expect(page.url()).toBe(`${at("meet")}/${code}`);
  const omar = await guest(browser, page, code, "Omar", true);
  await Promise.all([seesOther(page), seesOther(omar)]);
  const port = `${env("RIWAQ_MEDIA_IP")}:7882`;
  await expect.poll(async () => (await answered(omar)).some((p) => p.startsWith("relay/") && p.endsWith(`>${port}`)), { timeout: 20_000 }).toBe(true);
  await page.screenshot({ path: `${env("RIWAQ_SESSION")}-subdomains.png` });
  await page.context().storageState({ path: env("RIWAQ_SESSION") }); // for looking at a server that is kept (KEEP=1)
});
