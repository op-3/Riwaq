import { expect, test, type Browser } from "@playwright/test";
import { call, newPerson, signIn, sound, watchErrors } from "./helpers";

const run = Date.now().toString(36);
const realm = "http://localhost:58080/realms/riwaq";
// The connected app itself does not exist. Its address is answered here, so the browser has somewhere to land.
const back = "http://maps.e2e.test/callback";

/** Opens the app as this person would: the app sends the browser to Riwaq, and Riwaq sends it back or refuses. */
async function openApp(browser: Browser, clientId: string, who: { email: string; password: string }) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  // Chrome may try the address over https first, so both are answered.
  await context.route(/^https?:\/\/maps\.e2e\.test\//, (route) => route.fulfill({ contentType: "text/html", body: "<title>Maps</title><h1>Inside the app</h1>" }));
  const page = await context.newPage();
  // Where Riwaq sends the browser back to, with the code for the app. Empty when Riwaq refuses.
  let landed = "";
  page.on("request", (r) => { if (r.url().startsWith(`${back}?`)) landed = r.url(); });
  await page.goto(`${realm}/protocol/openid-connect/auth?${new URLSearchParams({ client_id: clientId, redirect_uri: back, response_type: "code", scope: "openid", state: "s" })}`);
  await page.locator("#username").fill(who.email);
  await page.locator("#password").fill(who.password);
  await page.locator("#kc-login").click();
  await page.waitForLoadState();
  return { context, page, landed: () => landed };
}

test("an app is connected, limited to a group, and disconnected", async ({ page, browser }) => {
  test.setTimeout(300_000);
  const errors = watchErrors(page);
  await signIn(page, "sign-in/apps");
  for (const a of (await call<{ items: { id: string; name: string; builtIn: boolean }[] }>(page, "GET", "/connected-apps")).items) if (a.name.startsWith("E2E ") && !a.builtIn) await call(page, "DELETE", `/connected-apps/${a.id}`);
  for (const g of (await call<{ items: { id: string; name: string }[] }>(page, "GET", "/groups?search=E2E%20planners&pageSize=100")).items) await call(page, "DELETE", `/groups/${g.id}`);
  const group = await call<{ id: string }>(page, "POST", "/groups", { name: `E2E planners ${run}`, description: "", kind: "manual" });
  const member = await newPerson(page, browser, `e2e.app.in.${run}@wahat.example`, "Member");
  await member.context.close();
  const outsider = await newPerson(page, browser, `e2e.app.out.${run}@wahat.example`, "Outsider");
  await outsider.context.close();
  const people = await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(`e2e.app.in.${run}`)}`);
  await call(page, "POST", `/groups/${group.id}/members`, { users: [people.items[0]!.id], role: "member" });
  await page.reload();

  // The list: Riwaq's own app is there and can't be opened for editing.
  await expect(page.getByRole("row", { name: /Riwaq Admin/ })).toContainText("Built in");
  await expect(page.getByRole("row", { name: /Riwaq Admin/ }).getByRole("link")).toHaveCount(0);
  await page.getByRole("link", { name: "Connect app" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Connect an app" })).toBeVisible();
  await page.getByRole("button", { name: "Connect app" }).click();
  await expect(page.getByText("This field is required").first()).toBeVisible();
  await sound(page, "app-new-wrong-en");

  const name = `E2E maps ${run}`;
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByLabel("Redirect addresses").fill("http://maps.e2e.test/*");
  await page.getByRole("button", { name: "Connect app" }).click();
  await expect(page.getByText("Enter a full web address")).toBeVisible(); // Patterns are refused.
  await page.getByLabel("Redirect addresses").fill(back);
  await page.getByRole("switch", { name: "Department" }).click();
  await page.getByLabel("Who can sign in").selectOption({ label: `E2E planners ${run}` });
  await page.getByRole("button", { name: "Connect app" }).click();
  // Connecting an app is many requests to Keycloak: 2 to 5 seconds, the longer right after Keycloak started.
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible({ timeout: 20_000 });
  // The secret is shown now and never again.
  await expect(page.getByText("Copy the secret now. It is not shown again.")).toBeVisible();
  const secret = await page.getByRole("textbox", { name: "Client secret" }).inputValue();
  expect(secret.length).toBeGreaterThan(20);
  const clientId = await page.getByRole("textbox", { name: "Client ID" }).inputValue();
  expect(clientId).toMatch(/^riwaq-e2e-maps-[a-z0-9-]+-[0-9a-f]{4}$/);
  await expect(page.getByRole("textbox", { name: "Discovery document" })).toHaveValue(`${realm}/.well-known/openid-configuration`);
  await expect(page.getByRole("listitem").filter({ hasText: /^department$/ })).toBeVisible();
  await sound(page, "app-oidc-secret-en");
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await expect(page.getByText("Copy the secret now. It is not shown again.")).toHaveCount(0);
  await expect(page.getByText(/^Shown once\. Last replaced /)).toBeVisible();
  await sound(page, "app-oidc-en");

  // A member gets in. Someone outside the group is refused, in plain words, and is not locked out for it.
  await expect.poll(async () => {
    const inside = await openApp(browser, clientId, member);
    const url = inside.landed();
    await inside.context.close();
    return new URLSearchParams(url.split("?")[1] ?? "").get("code") !== null && url.includes("state=s");
  }, { timeout: 60_000, intervals: [2000] }).toBe(true);
  const refused = await openApp(browser, clientId, outsider);
  await expect(refused.page.getByRole("heading", { level: 1, name: `You can’t open ${name}` })).toBeVisible();
  expect(refused.landed()).toBe("");
  await expect(refused.page.getByText("Your account isn’t on the list for this app")).toBeVisible();
  await sound(refused.page, "sso-app-refused-en");
  await refused.page.locator(".language").click();
  await expect(refused.page.locator("html")).toHaveAttribute("dir", "rtl");
  await expect(refused.page.getByRole("heading", { level: 1, name: `لا يمكنك فتح ${name}` })).toBeVisible();
  await sound(refused.page, "sso-app-refused-ar");
  await refused.context.close();
  const still = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const admin = await still.newPage(); // The outsider can still sign in to Riwaq itself.
  await admin.goto("people");
  await admin.locator("#username").fill(outsider.email);
  await admin.locator("#password").fill(outsider.password);
  await admin.locator("#kc-login").click();
  await expect(admin.getByRole("heading", { name: /^You can.t open Admin$/ })).toBeVisible();
  await still.close();

  // A new secret replaces the old one.
  await page.getByRole("button", { name: "Replace secret" }).click();
  await sound(page, "app-replace-secret-en");
  await page.getByRole("dialog").getByRole("button", { name: "Replace secret" }).click();
  await expect(page.getByText("Secret replaced")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Client secret" })).not.toHaveValue(secret);

  // A tighter rule says what it will do.
  await page.getByLabel("Who can sign in").selectOption({ label: "No one" });
  await expect(page.getByText("A tighter rule signs out the people who are in the app now.")).toBeVisible();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Changes saved")).toBeVisible();

  // The list, in Arabic and at phone width.
  await page.goto("sign-in/apps");
  await expect(page.getByRole("row", { name: new RegExp(name) })).toContainText("OpenID Connect");
  await expect(page.getByRole("row", { name: new RegExp(name) })).toContainText("No one");
  await sound(page, "apps-list-en");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await sound(page, "apps-list-ar");
  await page.getByRole("row", { name: new RegExp(name) }).getByRole("link").click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await sound(page, "app-oidc-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "app-oidc-ar-phone");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "حسابك" }).click();
  await page.getByRole("menuitem", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "ltr");

  // A group that an app is limited to can't be removed from under it. This app is for no one now, so it can.
  await page.getByRole("button", { name: "Disconnect" }).click();
  await sound(page, "app-disconnect-en");
  await page.getByRole("dialog").getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByText("App disconnected")).toBeVisible();
  await expect(page.getByRole("row", { name: new RegExp(name) })).toHaveCount(0);
  await call(page, "DELETE", `/groups/${group.id}`);
  expect(errors).toEqual([]);
});

test("a SAML app is described by its metadata", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "sign-in/apps/new");
  const name = `E2E tenders ${run}`, entity = `https://tenders-${run}.e2e.test/saml`;
  await page.getByRole("group", { name: "Protocol" }).getByRole("button", { name: "SAML" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "From the app" })).toBeVisible();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByLabel("Import metadata").setInputFiles({ name: "not-metadata.xml", mimeType: "text/xml", buffer: Buffer.from("<html>no</html>") });
  await expect(page.getByText("This file is not the metadata of a SAML app.")).toBeVisible();
  await page.getByLabel("Import metadata").setInputFiles({ name: "sp.xml", mimeType: "text/xml", buffer: Buffer.from(`<?xml version="1.0"?>
<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="${entity}"><md:SPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
<md:NameIDFormat>urn:oasis:names:tc:SAML:2.0:nameid-format:persistent</md:NameIDFormat>
<md:AssertionConsumerService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="http://tenders.e2e.test/acs" index="0"/></md:SPSSODescriptor></md:EntityDescriptor>`) });
  await expect(page.getByLabel("Entity ID", { exact: true })).toHaveValue(entity);
  await expect(page.getByLabel("Reply address (ACS)")).toHaveValue("http://tenders.e2e.test/acs");
  await expect(page.getByLabel("Name ID format")).toHaveValue("persistent");
  await expect(page.getByText("No certificate: requests from the app are not signed.")).toBeVisible();
  // The address as name needs name and email to be shared.
  await page.getByLabel("Name ID format").selectOption({ label: "Email address" });
  await page.getByRole("switch", { name: "Name and email" }).click();
  await page.getByRole("button", { name: "Connect app" }).click();
  await expect(page.getByText("The email address is the name, so name and email must be shared")).toBeVisible();
  await page.getByRole("switch", { name: "Name and email" }).click();
  await page.getByRole("switch", { name: "Groups" }).click();
  await page.getByRole("button", { name: "Connect app" }).click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await expect(page.getByText("Copy the secret now. It is not shown again.")).toHaveCount(0); // A SAML app has none.
  await expect(page.getByRole("textbox", { name: "Riwaq entity ID" })).toHaveValue(realm);
  for (const sent of ["email", "firstName", "lastName", "groups"]) await expect(page.getByRole("listitem").filter({ hasText: new RegExp(`^${sent}$`) })).toBeVisible();
  // What Riwaq publishes is real metadata, and the certificate can be taken along.
  expect(await (await fetch(await page.getByRole("textbox", { name: "Riwaq metadata" }).inputValue())).text()).toContain("IDPSSODescriptor");
  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download certificate" }).click();
  expect((await download).suggestedFilename()).toBe("riwaq-signing.pem");
  await sound(page, "app-saml-en");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "app-saml-en-phone");
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.getByRole("button", { name: "Disconnect" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByText("App disconnected")).toBeVisible();
  expect(errors).toEqual([]);
});
