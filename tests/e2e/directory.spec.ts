import { execFileSync } from "node:child_process";
import { expect, test } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers";

// A real LDAP server next to the development Keycloak. Only this container is created and removed here.
const server = "riwaq-e2e-ldap", network = "riwaq-dev_default";
const run = Date.now().toString(36);
const docker = (args: string[], input?: string) => execFileSync("docker", args, { input, stdio: ["pipe", "pipe", "pipe"] }).toString();
const entry = (uid: string, first: string, last: string) =>
  `dn: uid=${uid},ou=staff,dc=wahat,dc=example\nobjectClass: inetOrgPerson\nuid: ${uid}\ncn: ${first} ${last}\ngivenName: ${first}\nsn: ${last}\nmail: ${uid}@wahat.example\ntitle: Planner\nuserPassword: pw-${uid}-long\n\n`;

test.beforeAll(async () => {
  test.setTimeout(120_000);
  try { docker(["rm", "-f", server]); } catch { /* not there */ }
  docker(["run", "-d", "--name", server, "--label", "riwaq.env=test", "--network", network, "-e", "LDAP_ORGANISATION=Wahat", "-e", "LDAP_DOMAIN=wahat.example", "-e", "LDAP_ADMIN_PASSWORD=dir-test", "-e", "LDAP_TLS=false", "osixia/openldap:1.5.0"]);
  const ldif = `dn: ou=staff,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: staff\n\n${entry(`lina.${run}`, "Lina", "Qasem")}${entry(`omar.${run}`, "Omar", "Saleh")}dn: ou=groups,dc=wahat,dc=example\nobjectClass: organizationalUnit\nou: groups\n`;
  const planners = `dn: cn=planners,ou=groups,dc=wahat,dc=example\nobjectClass: groupOfUniqueNames\ncn: planners\nuniqueMember: uid=lina.${run},ou=staff,dc=wahat,dc=example\n`;
  const admin = ["-x", "-H", "ldap://localhost", "-D", "cn=admin,dc=wahat,dc=example", "-w", "dir-test"];
  await expect.poll(() => { // The server restarts once while it sets itself up.
    try { docker(["exec", "-i", server, "ldapadd", "-x", "-H", "ldap://localhost", "-D", "cn=admin,dc=wahat,dc=example", "-w", "dir-test"], ldif); return true; } catch { return false; }
  }, { timeout: 60_000, intervals: [1000] }).toBe(true);
  // The server only records who is in a group once it has finished setting itself up. A group added before that
  // has members that don't know about it, so it is added again until they do.
  await expect.poll(() => {
    try { docker(["exec", server, "ldapdelete", ...admin, "cn=planners,ou=groups,dc=wahat,dc=example"]); } catch { /* not there yet */ }
    try {
      docker(["exec", "-i", server, "ldapadd", ...admin], planners);
      return docker(["exec", server, "ldapsearch", "-LLL", ...admin, "-b", "ou=staff,dc=wahat,dc=example", `(uid=lina.${run})`, "memberOf"]).includes("cn=planners");
    } catch { return false; }
  }, { timeout: 60_000, intervals: [1000] }).toBe(true);
});
test.afterAll(() => { try { docker(["rm", "-f", server]); } catch { /* already gone */ } });

test("a directory is connected, read and disconnected", async ({ page }) => {
  test.setTimeout(120_000);
  const errors = watchErrors(page);
  await signIn(page, "sign-in/providers");
  for (const d of (await call<{ items: { id: string; name: string }[] }>(page, "GET", "/directories")).items) if (d.name.startsWith("E2E ")) await call(page, "DELETE", `/directories/${d.id}`);
  const group = await call<{ id: string }>(page, "POST", "/groups", { name: `E2E planners ${run}`, description: "", kind: "manual" });
  await page.reload();
  await sound(page, "directories-list-before-en");

  // Directories are added from the same menu as the other providers.
  await page.getByRole("button", { name: "Add provider" }).click();
  await page.getByRole("menuitem", { name: "Directory (Active Directory or LDAP)" }).click();
  await page.getByRole("button", { name: "LDAP", exact: true }).click();
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByText("This field is required").first()).toBeVisible();
  await sound(page, "directory-new-wrong-en");

  const name = `E2E ${run}`;
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByLabel("Server").fill(server);
  // Both ways to encrypt are offered, and the usual port follows the choice. This test server has no certificate.
  await expect(page.getByLabel("Port")).toHaveValue("636");
  await page.getByRole("button", { name: "STARTTLS" }).click();
  await expect(page.getByLabel("Port")).toHaveValue("389");
  await page.getByRole("button", { name: "LDAPS" }).click();
  await expect(page.getByLabel("Port")).toHaveValue("636");
  await page.getByRole("switch", { name: "Encrypt with TLS" }).click();
  await expect(page.getByLabel("Port")).toHaveValue("389");
  await expect(page.getByRole("button", { name: "STARTTLS" })).toHaveCount(0);
  await expect(page.getByText("Passwords cross the network unprotected.")).toBeVisible();
  await page.getByLabel("Search base").fill("ou=staff,dc=wahat,dc=example");
  await page.getByLabel("Service account").fill("cn=admin,dc=wahat,dc=example");
  await page.getByLabel("Password", { exact: true }).fill("wrong");
  await page.getByRole("button", { name: "Test connection" }).click();
  await expect(page.getByText("The directory refused the service account or its password.")).toBeVisible();
  await page.getByLabel("Password", { exact: true }).fill("dir-test");
  await page.getByRole("button", { name: "Test connection" }).click();
  await expect(page.getByText(/Connection works/)).toBeVisible();
  await sound(page, "directory-new-tested-en");

  await page.getByRole("button", { name: "Add group" }).click();
  await page.getByLabel("Group in the directory (full name)").fill("not a name");
  await page.getByLabel("Group in Riwaq").selectOption({ label: `E2E planners ${run}` });
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByText("Enter a full name, such as OU=Staff,DC=example,DC=com")).toBeVisible();
  await page.getByLabel("Group in the directory (full name)").fill("cn=planners,ou=groups,dc=wahat,dc=example");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await expect(page.getByText("Connected", { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByRole("button", { name: "Synchronize now" })).toBeEnabled({ timeout: 30_000 });
  await expect(page.getByText("Nobody", { exact: true })).toBeVisible(); // Nobody was left out.
  await sound(page, "directory-connected-en");
  await page.getByText("Groups from the directory").scrollIntoViewIfNeeded();
  await sound(page, "directory-groups-en");
  const members = await call<{ items: { email: string }[] }>(page, "GET", `/groups/${group.id}/members`);
  expect(members.items.map((m) => m.email)).toEqual([`lina.${run}@wahat.example`]);

  // The people are there, and their password stays where it is.
  await page.goto(`people?search=lina.${run}`);
  await page.getByRole("link", { name: /Lina Qasem/ }).first().click();
  await expect(page.getByText("Checked by the connected directory")).toBeVisible();
  await expect(page.getByRole("button", { name: "Reset password" })).toHaveCount(0);
  await sound(page, "directory-person-en");

  await page.goto("sign-in/providers");
  await expect(page.getByRole("row", { name: new RegExp(name) })).toContainText("2");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await sound(page, "directories-list-ar");
  await page.getByRole("row", { name: new RegExp(name) }).getByRole("link").click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
  await sound(page, "directory-connected-ar");
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "directory-connected-ar-phone");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "Your account" }).or(page.getByRole("button", { name: "حسابك" })).first().click();
  await page.getByRole("menuitem", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "ltr");

  // The stored password is not sent to another server.
  await page.getByLabel("Server").fill("elsewhere.example");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Enter the password again for the changed server")).toBeVisible();
  await page.reload();

  await page.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByRole("dialog")).toContainText("2 people can't sign in until you invite them.");
  await sound(page, "directory-disconnect-en");
  await page.getByRole("dialog").getByRole("button", { name: "Disconnect" }).click();
  await page.getByRole("button", { name: "Add provider" }).click();
  await expect(page.getByRole("menuitem", { name: "Directory (Active Directory or LDAP)" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("row", { name: new RegExp(name) })).toHaveCount(0);
  const people = await call<{ items: { status: string; source: string }[] }>(page, "GET", `/people?search=lina.${run}`);
  expect(people.items.map((p) => `${p.source} ${p.status}`)).toEqual(["local invited"]);
  // Whoever the directory put into a group stays there, now as if added by hand.
  expect((await call<{ items: unknown[] }>(page, "GET", `/groups/${group.id}/members`)).items).toHaveLength(1);
  await call(page, "DELETE", `/groups/${group.id}`);
  expect(errors).toEqual([]);
});
