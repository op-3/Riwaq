import { expect, test, type Page } from "@playwright/test";
import { call, signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
type Keys = { enabled: boolean; keys: { id: string; name: string; lastUsedAt: string | null }[] };
type Nets = { trusted: { id: string; name: string }[]; yourAddress: string; yourNetwork: string | null };

/** Calls the Admin API the way a program would: with a key and without the browser's session. */
const withKey = (page: Page, key: string, path: string, method = "GET") =>
  page.evaluate(async ([key, path, method]) => {
    const res = await fetch(`/admin/api/v1${path}`, { method, credentials: "omit", headers: { Authorization: `Bearer ${key}`, "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: method === "GET" ? undefined : "{}" });
    const body = (await res.json().catch(() => ({}))) as { code?: string; items?: unknown[] };
    return { status: res.status, code: body.code ?? "", items: body.items?.length ?? -1 };
  }, [key, path, method] as const);

test("a program reads from Riwaq with a key that an administrator creates and revokes", async ({ page }) => {
  test.setTimeout(120_000);
  const errors = watchErrors(page);
  await signIn(page, "");
  for (const k of (await call<Keys>(page, "GET", "/settings/api-keys")).keys) if (k.name.startsWith("E2E ")) await call(page, "DELETE", `/settings/api-keys/${k.id}`);
  for (const n of (await call<Nets>(page, "GET", "/security/networks")).trusted) if (n.name === "E2E keys") await call(page, "DELETE", `/security/networks/${n.id}`);
  const nets = await call<Nets>(page, "GET", "/security/networks");
  await call(page, "PUT", "/settings/api-keys/access", { enabled: false });

  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Settings" }).click();
  await page.getByRole("link", { name: "API keys" }).click();
  const access = page.getByRole("switch", { name: "API access" });
  await expect(access).not.toBeChecked();

  // The key is shown once.
  const name = `E2E report ${run}`;
  await page.getByRole("button", { name: "Create key" }).click();
  const form = page.getByRole("dialog", { name: "Create key" });
  await form.getByLabel("Name").fill(name);
  await form.getByLabel("Role").selectOption({ label: "Auditor" });
  await form.getByLabel("Expires").selectOption("30");
  await form.getByRole("button", { name: "Create key" }).click();
  const made = page.getByRole("dialog", { name: "Copy your key now" });
  const key = (await made.getByLabel("Key").innerText()).trim();
  expect(key).toMatch(/^rwq_[A-Za-z0-9_-]{43}$/);
  await expect(made).toContainText("You won't be able to see it again.");
  await sound(page, "api-key-created-en");
  await made.getByRole("button", { name: "I've copied it" }).click();
  const row = page.getByRole("row").filter({ hasText: name });
  await expect(row).toContainText(`rwq_••••${key.slice(-4)}`);
  await expect(row).toContainText("Never");
  await expect(page.getByText(key)).toHaveCount(0);
  expect(JSON.stringify(await call(page, "GET", "/settings/api-keys"))).not.toContain(key.slice(4, 40));
  expect(JSON.stringify(await call(page, "GET", `/audit?search=${encodeURIComponent(name)}`))).not.toContain(key.slice(4, 40));

  // Off, the key is refused. On, it still needs a trusted network.
  expect(await withKey(page, key, "/audit")).toMatchObject({ status: 403, code: "api_off" });
  await access.click();
  await expect(page.getByText("API access is on")).toBeVisible();
  if (!nets.yourNetwork) expect(await withKey(page, key, "/audit")).toMatchObject({ status: 403, code: "network_not_allowed" });
  const mine = nets.yourAddress.includes(":") ? `${nets.yourAddress}/128` : `${nets.yourAddress}/32`;
  if (!nets.yourNetwork) await call(page, "POST", "/security/networks", { kind: "trusted", name: "E2E keys", cidr: mine });

  // It reads what its role can view, and nothing else.
  const read = await withKey(page, key, "/audit?pageSize=5");
  expect(read.status).toBe(200);
  expect(read.items).toBeGreaterThan(0);
  expect(await withKey(page, key, "/people")).toMatchObject({ status: 403, code: "forbidden" });
  expect(await withKey(page, key, "/me")).toMatchObject({ status: 403, code: "key_not_person" });
  expect(await withKey(page, key, "/settings/api-keys")).toMatchObject({ status: 403, code: "key_not_person" });
  expect(await withKey(page, key, "/audit/keep", "PUT")).toMatchObject({ status: 403, code: "key_read_only" });
  expect(await withKey(page, `${key.slice(0, -1)}${key.endsWith("A") ? "B" : "A"}`, "/audit")).toMatchObject({ status: 401, code: "bad_key" });
  await page.reload();
  await expect(row).not.toContainText("Never");
  await sound(page, "api-keys-en");

  // Revoked, it stops at once.
  await row.getByRole("button", { name: /Revoke/ }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Revoke" }).click();
  await expect(page.getByText(/was revoked/)).toBeVisible();
  await expect(row).toHaveCount(0);
  expect(await withKey(page, key, "/audit")).toMatchObject({ status: 401, code: "bad_key" });
  const audit = JSON.stringify(await call(page, "GET", `/audit?search=${encodeURIComponent(name)}`));
  expect(audit).toContain("apikey.create");
  expect(audit).toContain("apikey.revoke");

  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("switch", { name: "الوصول عبر API" })).toBeChecked();
  await page.setViewportSize({ width: 390, height: 844 });
  await sound(page, "api-keys-ar-phone");

  for (const n of (await call<Nets>(page, "GET", "/security/networks")).trusted) if (n.name === "E2E keys") await call(page, "DELETE", `/security/networks/${n.id}`);
  await call(page, "PUT", "/settings/api-keys/access", { enabled: false });
  expect(errors).toEqual([]);
});
