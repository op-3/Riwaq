import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers";

const keycloak = "http://localhost:58080";
const run = Date.now().toString(36);

async function admin<T>(method: string, path: string, body?: unknown) {
  const secret = /^KEYCLOAK_BOOTSTRAP_SECRET=(.*)$/m.exec(readFileSync(".dev/env", "utf8"))![1]!.trim();
  const token = await (await fetch(`${keycloak}/realms/master/protocol/openid-connect/token`, { method: "POST", body: new URLSearchParams({ grant_type: "client_credentials", client_id: "riwaq-bootstrap", client_secret: secret }) })).json() as { access_token: string };
  const res = await fetch(`${keycloak}/admin/realms/riwaq${path}`, { method, headers: { Authorization: `Bearer ${token.access_token}`, "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  const text = await res.text();
  return (text ? JSON.parse(text) : null) as T;
}
type Account = { id: string; enabled: boolean; email: string };
const accounts = (email: string) => admin<Account[]>("GET", `/users?exact=true&email=${encodeURIComponent(email)}`);

test("Riwaq compares its records with the sign-in service, repairs its own and shows accounts of nobody", async ({ page }) => {
  const errors = watchErrors(page);
  // "0" so that it is among the first listed, whatever earlier runs left behind.
  const stray = `0-stray.${run}@elsewhere.example`, email = `drift.${run}@wahat.example`;
  await signIn(page, "sign-in");

  // Somebody makes an account in Keycloak's own console, and switches off the account of a person who is not suspended.
  await admin("POST", "/users", { username: stray, email: stray, enabled: true });
  const person = await call<{ id: string }>(page, "POST", "/people", { email, firstName: "Drift", lastName: run, jobTitle: "", departmentId: null });
  await expect.poll(async () => (await accounts(email)).length, { timeout: 30_000 }).toBe(1);
  await expect.poll(async () => (await call<{ signInState: string }>(page, "GET", `/people/${person.id}`)).signInState, { timeout: 30_000 }).toBe("synced");
  const mine = (await accounts(email))[0]!;
  expect(mine.enabled).toBe(true);
  await admin("PUT", `/users/${mine.id}`, { ...(await admin<object>("GET", `/users/${mine.id}`)), enabled: false });
  expect((await accounts(email))[0]!.enabled).toBe(false);

  const card = page.getByRole("region", { name: "Records and sign-in accounts" });
  await card.getByRole("button", { name: "Compare now" }).click();
  await expect(page.getByText("Compared", { exact: true })).toBeVisible();
  await expect(card.getByText(/differed and (is|are) being put right/)).toBeVisible();
  await expect(card.getByText(/Last compared .* people\./)).toBeVisible();
  await expect(page.getByRole("main")).not.toContainText("signIn.match"); // no text is missing
  // The person's account is put right without anyone doing anything.
  await expect.poll(async () => (await accounts(email))[0]!.enabled, { timeout: 30_000 }).toBe(true);

  // The account of nobody is shown, and nothing was done to it.
  const row = card.getByRole("listitem").filter({ hasText: stray });
  await expect(row).toContainText("Can sign in");
  expect((await accounts(stray))[0]!.enabled).toBe(true);
  await sound(page, "sign-in-reconciliation-en");

  await row.getByRole("button", { name: /Switch off/ }).click();
  await expect(row).toContainText("Switched off");
  await expect(row.getByRole("button", { name: /Switch off/ })).toHaveCount(0);
  expect((await accounts(stray))[0]!.enabled).toBe(false);

  // A person's own account cannot be closed through this door, whatever the browser sends.
  const refused = await page.evaluate(async (id) => (await fetch(`/admin/api/v1/sign-in/reconciliation/accounts/${id}/remove`, { method: "POST", headers: { "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: "{}" })).status, mine.id);
  expect(refused).toBe(409);
  expect(await accounts(email)).toHaveLength(1);

  await row.getByRole("button", { name: /Remove/ }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("can't be undone");
  await dialog.getByRole("button", { name: "Remove" }).click();
  await expect(dialog).toBeHidden();
  await expect(row).toHaveCount(0);
  expect(await accounts(stray)).toHaveLength(0);
  const recorded = await call<{ items: { action: string }[] }>(page, "GET", `/audit?action=identity.account_remove&search=${encodeURIComponent(stray)}`);
  expect(recorded.items).toHaveLength(1);

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("region", { name: "السجلات وحسابات الدخول" })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole("region", { name: "السجلات وحسابات الدخول" })).toContainText("آخر مقارنة");
  const closeToast = page.getByRole("button", { name: "إغلاق" });
  while (await closeToast.count()) await closeToast.first().click(); // so that the picture shows the card
  await page.getByRole("region", { name: "السجلات وحسابات الدخول" }).scrollIntoViewIfNeeded();
  await sound(page, "sign-in-reconciliation-ar-phone");

  await call(page, "POST", `/people/${person.id}/delete`, { reason: "End of the reconciliation test" });
  expect(errors.filter((e) => !/409/.test(e))).toEqual([]);
});
