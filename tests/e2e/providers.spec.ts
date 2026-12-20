import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { call, newPerson, signIn, sound, watchErrors } from "./helpers";

// Another organization's sign-in service: a second realm in the development Keycloak, reached under the name that
// containers use for this computer. Chrome is told that the name means this computer. Only that realm is created
// and removed here.
const keycloak = "http://localhost:58080", partner = "http://host.docker.internal:58080/realms/riwaq-e2e-partner";
const run = Date.now().toString(36);
test.use({ launchOptions: { args: ["--host-resolver-rules=MAP host.docker.internal 127.0.0.1"] } });

async function admin(method: string, path: string, body?: unknown) {
  const secret = /^KEYCLOAK_BOOTSTRAP_SECRET=(.*)$/m.exec(readFileSync(".dev/env", "utf8"))![1]!.trim();
  const token = await (await fetch(`${keycloak}/realms/master/protocol/openid-connect/token`, { method: "POST", body: new URLSearchParams({ grant_type: "client_credentials", client_id: "riwaq-bootstrap", client_secret: secret }) })).json() as { access_token: string };
  const res = await fetch(`${keycloak}/admin/realms${path}`, { method, headers: { Authorization: `Bearer ${token.access_token}`, "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
  if (!res.ok && !(method === "DELETE" && res.status === 404)) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
}
const email = `e2e.idp.${run}@wahat.example`;

test.beforeAll(async () => {
  await admin("DELETE", "/riwaq-e2e-partner");
  await admin("POST", "", { realm: "riwaq-e2e-partner", enabled: true, sslRequired: "none" });
  const back = [`${keycloak}/realms/riwaq/broker/*`];
  await admin("POST", "/riwaq-e2e-partner/clients", { clientId: "riwaq", secret: "e2e-partner-secret", protocol: "openid-connect", publicClient: false, standardFlowEnabled: true, redirectUris: back });
  await admin("POST", "/riwaq-e2e-partner/clients", { clientId: `${keycloak}/realms/riwaq`, protocol: "saml", redirectUris: back, attributes: { "saml.assertion.signature": "true", "saml.server.signature": "true", "saml.client.signature": "false", "saml_name_id_format": "email" } });
  await admin("POST", "/riwaq-e2e-partner/users", { username: "salem.there", email, emailVerified: true, enabled: true, firstName: "Salem", lastName: "There", credentials: [{ type: "password", value: "partner pass 77", temporary: false }] });
});
test.afterAll(async () => { await admin("DELETE", "/riwaq-e2e-partner"); });

/** Chooses the provider on Riwaq's sign-in page and signs in at the partner. */
async function throughPartner(page: Page, name: string) {
  await page.goto("people");
  await page.getByRole("link", { name: `Continue with ${name}` }).click();
  await page.locator("#username").fill("salem.there");
  await page.locator("#password").fill("partner pass 77");
  await page.locator("#kc-login").click();
}

test("an OpenID Connect provider is added, used and removed", async ({ page, browser }) => {
  test.setTimeout(240_000);
  const errors = watchErrors(page);
  await signIn(page, "sign-in/providers");
  for (const p of (await call<{ items: { id: string; name: string }[] }>(page, "GET", "/providers")).items) if (p.name.startsWith("E2E ")) await call(page, "DELETE", `/providers/${p.id}`);
  const person = await newPerson(page, browser, email, "Idp");
  await person.context.close();
  await page.reload();

  const name = `E2E national ${run}`;
  await page.getByRole("button", { name: "Add provider" }).click();
  await sound(page, "providers-add-menu-en");
  await page.getByRole("menuitem", { name: "OpenID Connect" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "New OpenID Connect provider" })).toBeVisible();
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByText("This field is required").first()).toBeVisible();
  await sound(page, "provider-new-wrong-en");

  // A wrong address says so, the right one fills the form.
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByLabel("Address of the provider").fill(`${partner}-nobody`);
  await page.getByRole("button", { name: "Read", exact: true }).click();
  await expect(page.getByText("The provider's description could not be read.")).toBeVisible();
  await page.getByLabel("Address of the provider").fill(partner);
  await page.getByRole("button", { name: "Read", exact: true }).click();
  await expect(page.getByLabel("Issuer")).toHaveValue(partner);
  await expect(page.getByLabel("Token address")).toHaveValue(`${partner}/protocol/openid-connect/token`);
  await page.getByLabel("Client ID").fill("riwaq");
  await page.getByLabel("Client secret").fill("e2e-partner-secret");
  await page.getByRole("switch", { name: "Offer on the sign-in page" }).click();
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await expect(page.getByText("Not used yet")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Redirect address" })).toHaveValue(/\/realms\/riwaq\/broker\/p-[0-9a-f]+\/endpoint$/);
  await expect(page.getByLabel("Client secret")).toHaveValue(""); // Never shown again.
  await sound(page, "provider-oidc-en");

  // The person signs in at the partner, and Riwaq asks once who they are.
  const first = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const visitor = await first.newPage();
  await throughPartner(visitor, name);
  await expect(visitor.locator("#password")).toBeVisible();
  await expect(visitor).toHaveURL(/\/realms\/riwaq\//);
  await sound(visitor, "sso-link-account-en");
  await visitor.locator("#password").fill("not the password 5");
  await visitor.locator("#kc-login").click();
  await expect(visitor).toHaveURL(/\/realms\/riwaq\//); // Still not in.
  if (await visitor.locator("#username").isEditable()) await visitor.locator("#username").fill(email);
  await visitor.locator("#password").fill(person.password);
  await visitor.locator("#kc-login").click();
  await expect(visitor).toHaveURL(/localhost:5181\/admin/);
  await first.close();
  // The next time the partner's sign-in is enough.
  const second = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const again = await second.newPage();
  await throughPartner(again, name);
  await expect(again).toHaveURL(/localhost:5181\/admin/);
  await second.close();

  await expect.poll(async () => { await page.reload(); await expect(page.getByRole("heading", { level: 1, name })).toBeVisible(); return page.getByText("Working", { exact: true }).count(); }, { timeout: 40_000, intervals: [1500] }).toBe(1);
  await expect(page.getByText("People linked").locator("xpath=following-sibling::*[1]")).toHaveText("1");
  await sound(page, "provider-oidc-working-en");

  // The person's page shows the link, and an administrator can end it.
  await page.goto(`people?search=${encodeURIComponent(email)}`);
  await page.getByRole("link", { name: /Idp/ }).first().click();
  await expect(page.getByText("Signs in through")).toBeVisible();
  await expect(page.getByText("salem.there")).toBeVisible();
  await sound(page, "provider-person-link-en");
  await page.getByRole("button", { name: "End link", exact: true }).click();
  await page.getByRole("button", { name: "End link and sign out" }).click();
  await expect(page.getByText("Link ended")).toBeVisible();
  await expect(page.getByText("Signs in through")).toHaveCount(0);

  // The list, in Arabic and at phone width.
  await page.goto("sign-in/providers");
  await expect(page.getByRole("row", { name: new RegExp(name) })).toContainText("OpenID Connect");
  await sound(page, "providers-list-en");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await sound(page, "providers-list-ar");
  await page.getByRole("row", { name: new RegExp(name) }).getByRole("link").click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await sound(page, "provider-oidc-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "provider-oidc-ar-phone");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "حسابك" }).click();
  await page.getByRole("menuitem", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "ltr");

  // As the main way to sign in, the sign-in page offers it first and keeps the password one step away.
  await page.getByRole("switch", { name: "Main way to sign in" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved").first()).toBeVisible();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const fresh = await ctx.newPage();
  await fresh.goto("people");
  await expect(fresh.getByRole("heading", { level: 1, name: `Continue to ${name}` })).toBeVisible();
  await expect(fresh.locator("#password")).toBeHidden();
  await sound(fresh, "sso-continue-to-en");
  // The other way is the usual form, with the provider still on offer.
  await fresh.getByRole("link", { name: "Sign in another way" }).click();
  await expect(fresh.locator("#password")).toBeVisible();
  await expect(fresh.locator("#go-main")).toBeHidden();
  await expect(fresh.getByRole("link", { name: `Continue with ${name}` })).toBeVisible();
  await sound(fresh, "sso-another-way-en");
  await fresh.goBack();
  await fresh.locator(".language").click();
  await expect(fresh.locator("html")).toHaveAttribute("dir", "rtl");
  await expect(fresh.getByRole("heading", { level: 1, name: `المتابعة إلى ${name}` })).toBeVisible();
  await sound(fresh, "sso-continue-to-ar");
  await fresh.setViewportSize({ width: 390, height: 844 });
  await sound(fresh, "sso-continue-to-ar-phone");
  await fresh.setViewportSize({ width: 1440, height: 900 });
  await fresh.locator("#go-main").click();
  await fresh.locator("#username").fill("salem.there");
  await fresh.locator("#password").fill("partner pass 77");
  await fresh.locator("#kc-login").click();
  await expect(fresh.locator("#password")).toBeVisible(); // The link was ended above: Riwaq asks again who this is.
  await expect(fresh).toHaveURL(/\/realms\/riwaq\//);
  await ctx.close();
  await page.getByRole("switch", { name: "Offer on the sign-in page" }).click();
  await expect(page.getByRole("switch", { name: "Main way to sign in" })).toBeDisabled();
  await page.getByRole("switch", { name: "Offer on the sign-in page" }).click();

  // Switched off, it is no longer offered.
  await page.getByRole("switch", { name: "Offer on the sign-in page" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Off", { exact: true }).first()).toBeVisible();
  const third = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const nobody = await third.newPage();
  await nobody.goto("people");
  await expect(nobody.locator("#kc-login")).toBeVisible();
  await expect(nobody.getByRole("link", { name: `Continue with ${name}` })).toHaveCount(0);
  await third.close();

  await page.getByRole("button", { name: "Remove provider" }).last().click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove provider" }).click();
  await expect(page.getByText("Provider removed")).toBeVisible();
  await expect(page.getByRole("row", { name: new RegExp(name) })).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("a SAML provider is described by its metadata", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "sign-in/providers");
  const name = `E2E partner ${run}`;
  await page.getByRole("button", { name: "Add provider" }).click();
  await page.getByRole("menuitem", { name: "SAML 2.0" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "New SAML provider" })).toBeVisible();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByText("This field is required").first()).toBeVisible();
  await page.getByLabel("Address of the metadata").fill(`${partner}/protocol/saml/descriptor`);
  await page.getByRole("button", { name: "Read", exact: true }).click();
  await expect(page.getByLabel("Entity ID of the provider")).toHaveValue(partner);
  await expect(page.getByText("1 new certificate, not saved yet")).toBeVisible();
  await page.getByLabel("People are named by").selectOption({ label: "An ID of the provider's own" });
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByLabel("Attribute with the email address")).toBeVisible();
  await expect(page.getByText("This field is required")).toBeVisible();
  await page.getByLabel("Attribute with the email address").fill("mail");
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await expect(page.getByText(/^Valid until /)).toBeVisible();
  await expect(page.getByText(/^SHA-256 [0-9a-f]{64}$/)).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Reply address (ACS)" })).toHaveValue(/\/broker\/p-[0-9a-f]+\/endpoint$/);
  await sound(page, "provider-saml-en");
  // What Riwaq publishes for the provider is real metadata, once the provider is on.
  await expect(page.getByText("The metadata address answers once the provider is switched on.")).toBeVisible();
  await page.getByRole("switch", { name: "Offer on the sign-in page" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Not used yet")).toBeVisible();
  const metadata = await page.getByRole("textbox", { name: "Riwaq metadata" }).inputValue();
  expect(await (await fetch(metadata)).text()).toContain("AssertionConsumerService");

  await page.getByRole("button", { name: "Remove provider" }).last().click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove provider" }).click();
  await expect(page.getByText("Provider removed")).toBeVisible();
  expect(errors).toEqual([]);
});
