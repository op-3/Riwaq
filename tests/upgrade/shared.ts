import { createHash, createHmac } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { expect, type Page } from "@playwright/test";

export const env = (name: string) => process.env[name]!;
export const site = "https://riwaq.localhost";
export const admin = { email: "noura@wahat.example", password: "a calm river at dawn 7" };

export const api = async <T = never>(page: Page, method: string, path: string, body?: unknown): Promise<T> => {
  const r = await page.evaluate(async ([m, p, b]) => {
    const res = await fetch(p as string, { method: m as string, headers: { "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: b === undefined ? undefined : JSON.stringify(b) });
    return { status: res.status, text: await res.text() };
  }, [method, path, body] as const);
  if (r.status >= 300) throw new Error(`${method} ${path}: ${r.status} ${r.text}`);
  return (r.text ? JSON.parse(r.text) : null) as T;
};

/** The six digits an authenticator app shows for a setup key. */
function code(secret: string, at = Date.now()) {
  const bits = [...secret.replace(/\s|=/g, "")].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)));
  const mac = createHmac("sha1", key).update(counter).digest();
  return String((mac.readUInt32BE(mac[19]! & 15) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/** Opens Admin, signing in with the password and the second step when it asks. */
export async function openAdmin(page: Page, path = "/") {
  await page.goto(`${site}/admin${path}`);
  const user = page.locator("#username"), pass = page.locator("#password"), otp = page.locator("#otp"), in_ = page.getByRole("heading", { level: 1 });
  await expect(user.or(pass).or(in_).first()).toBeVisible({ timeout: 60_000 });
  if (/\/sso\//.test(page.url())) {
    if (await user.isVisible()) await user.fill(admin.email);
    await pass.fill(admin.password);
    await page.locator("#kc-login").click();
    await expect(otp.or(in_).first()).toBeVisible();
    // A code is accepted once. When the sign-in before this one used it, the next is awaited.
    for (let i = 0; i < 2 && await otp.isVisible(); i++) {
      if (i) await page.waitForTimeout(30_000 - (Date.now() % 30_000) + 1_000);
      await otp.fill(code(readFileSync(env("RIWAQ_TOTP"), "utf8")));
      await page.locator("#kc-login").click();
      await page.waitForLoadState();
      await page.waitForTimeout(1_000);
    }
  }
  await expect(page).toHaveURL(/^https:\/\/riwaq\.localhost\/admin\//);
}

/** Everything an administrator can read that an update must not change. */
export async function snapshot(page: Page) {
  const A = "/admin/api/v1", out: Record<string, unknown> = {};
  const get = async (p: string) => { out[p] = await api(page, "GET", p); return out[p]; };
  for (const p of ["/organization", "/departments", "/people", "/groups", "/roles", "/role-assignments", "/directories", "/providers", "/connected-apps", "/sign-in/settings", "/security/networks", "/security/authorities",
    "/settings/domains", "/settings/mail", "/settings/webhooks", "/settings/api-keys", "/drive/policy", "/audit/keep"]) await get(A + p);
  out.updates = (await api<{ settings: unknown }>(page, "GET", `${A}/updates`)).settings;
  for (const kind of ["groups", "roles", "directories", "providers"]) {
    const items = (out[`${A}/${kind}`] as { items?: { id: string }[] } | { id: string }[] | undefined);
    for (const x of Array.isArray(items) ? items : items?.items ?? []) { await get(`${A}/${kind}/${x.id}`); if (kind === "groups") await get(`${A}/groups/${x.id}/members`); }
  }
  // Drive: every item, its versions, who has it, and the bytes themselves.
  const D = "/drive/api/v1", files: Record<string, unknown> = {};
  const walk = async (folder?: string) => {
    const list = await api<{ items: { id: string; name: string; kind: string }[] }>(page, "GET", `${D}/items${folder ? `?folder=${folder}` : ""}`);
    for (const i of list.items) {
      const bytes = i.kind === "folder" ? "" : createHash("sha256").update(Buffer.from(await page.evaluate(async (id) => btoa(String.fromCharCode(...new Uint8Array(await (await fetch(`/drive/api/v1/items/${id}/content`)).arrayBuffer()))), i.id), "base64")).digest("hex");
      files[i.name] = { id: i.id, bytes, versions: i.kind === "folder" ? null : await api(page, "GET", `${D}/items/${i.id}/versions`), access: await api(page, "GET", `${D}/items/${i.id}/access`) };
      if (i.kind === "folder") await walk(i.id);
    }
  };
  await walk();
  out.drive = files;
  return out;
}

export const saved = () => (existsSync(env("RIWAQ_BEFORE")) ? (JSON.parse(readFileSync(env("RIWAQ_BEFORE"), "utf8")) as Record<string, unknown>) : {});

/** What was lost or changed. Not counted: what changes by itself, or grows with a version: times of a last look, and fields the older version did not have. */
export function compare(before: unknown, after: unknown, at = ""): string[] {
  if (/(lastSeen|lastActive|lastSignIn|lastUsed|checked|tried|lastSync|syncedAt|lastRun|updatedAt|nextSync|waiting|sessions?)(At)?$/i.test(at)) return [];
  if (Array.isArray(before)) {
    if (!Array.isArray(after) || after.length < before.length) return [`${at}: ${before.length} → ${Array.isArray(after) ? after.length : after}`];
    const key = (x: unknown) => (x && typeof x === "object" && "id" in x ? (x as { id: unknown }).id : undefined);
    return before.flatMap((x, i) => {
      if (key(x) !== undefined) return compare(x, after.find((y) => key(y) === key(x)), `${at}[${i}]`);
      // Entries without an ID (a role's permissions): each one has to be there still, wherever newer ones were put.
      if (x && typeof x === "object") return after.some((y) => compare(x, y).length === 0) ? [] : [`${at}[${i}]: ${JSON.stringify(x)} is gone`];
      return compare(x, after[i], `${at}[${i}]`);
    });
  }
  if (before && typeof before === "object") {
    if (!after || typeof after !== "object") return [`${at}: gone`];
    return Object.entries(before).flatMap(([k, v]) => compare(v, (after as Record<string, unknown>)[k], `${at}.${k}`));
  }
  // The Agent is replaced by the update: its version and start are meant to change.
  if (/\.agent\.(version|startedAt)$/.test(at)) return [];
  // 0.2.0 brings one role of its own (it may watch meetings).
  if (/\/roles\.total$/.test(at) && after === Number(before) + 1) return [];
  return before === after ? [] : [`${at}: ${JSON.stringify(before)} → ${JSON.stringify(after)}`];
}
