import { createHmac } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer, type Server } from "node:net";
import { expect, type Browser, type Page } from "@playwright/test";

export const owner = { email: "noura@wahat.example", password: readFileSync(".dev/owner-password", "utf8").trim() };

export async function signIn(page: Page, path = "people") {
  await page.goto(path);
  // With a main provider, the form is one step away.
  await page.locator("#kc-page-title").waitFor();
  const other = page.locator('a[href="#another"]');
  if (await other.isVisible()) await other.click();
  await page.locator("#username").fill(owner.email);
  await page.locator("#password").fill(owner.password);
  await page.locator("#kc-login").click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
}

/** Nothing may run off the side of the page. */
export async function sound(page: Page, name: string) {
  // Measured once the page has its styles and fonts: a page that is still loading is wider than it will be.
  await page.waitForLoadState("load");
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), `${name} scrolls sideways`).toBeLessThanOrEqual(0);
  await page.screenshot({ path: `test-results/screens/${name}.png`, animations: "disabled" });
}

/** Collects script errors and console errors. Refusals that a test provokes on purpose are not errors. */
export function watchErrors(page: Page) {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error" && !/status of (401|403|409|422)/.test(m.text())) errors.push(m.text()); });
  return errors;
}

/** A mail server that accepts everything and keeps the messages. */
export function mailServer() {
  const messages: string[] = [];
  const server: Server = createServer((socket) => {
    let data: string | null = null, rest = "";
    const say = (line: string) => socket.write(`${line}\r\n`);
    say("220 test");
    socket.on("error", () => {});
    socket.on("data", (chunk) => {
      rest += chunk.toString("utf8");
      for (let end = rest.indexOf("\r\n"); end >= 0; end = rest.indexOf("\r\n")) {
        const line = rest.slice(0, end);
        rest = rest.slice(end + 2);
        if (data !== null) {
          if (line === ".") { messages.push(data); data = null; say("250 kept"); } else data += `${line}\r\n`;
        } else if (/^DATA/i.test(line)) { data = ""; say("354 go on"); } else if (/^QUIT/i.test(line)) { say("221 bye"); socket.end(); } else say("250 ok");
      }
    });
  });
  return new Promise<{ port: number; messages: string[]; close: () => void }>((ready) =>
    server.listen(0, "127.0.0.1", () => ready({ port: (server.address() as { port: number }).port, messages, close: () => server.close() })));
}

/** The HTML part of a message and its one-time link. */
export function readMail(message: string) {
  const html = message.split(/\r\n--/).find((p) => /text\/html/.test(p))!;
  const coded = html.slice(html.indexOf("\r\n\r\n") + 4);
  const body = /base64/i.test(html.slice(0, 300)) ? Buffer.from(coded, "base64") : Buffer.from(coded.replace(/=\r\n/g, "").replace(/=([0-9A-F]{2})/g, (_, h: string) => String.fromCharCode(parseInt(h, 16))), "latin1");
  return { body: body.toString("utf8"), link: message.replace(/=\r\n/g, "").replace(/=3D/g, "=").match(/https?:\/\/[^\s"<>]*action-token[^\s"<>]*/)![0] };
}

/** Calls the Admin API as the person who is signed in on this page. */
export const call = <T>(page: Page, method: string, path: string, body?: unknown) =>
  page.evaluate(async ([method, path, body]) => {
    const res = await fetch(`/admin/api/v1${path}`, { method: method as string, headers: { "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: body ? JSON.stringify(body) : undefined });
    const text = await res.text();
    if (!res.ok) throw new Error(`${res.status} ${text}`);
    return (text ? JSON.parse(text) : null) as unknown;
  }, [method, path, body] as const) as Promise<T>;

/** Invites someone and accepts the invitation in a browser of their own. */
export async function newPerson(admin: Page, browser: Browser, email: string, lastName: string) {
  const mail = await mailServer();
  await call(admin, "PUT", "/settings/mail", { host: "host.docker.internal", port: mail.port, security: "none", username: "", password: null, fromAddress: "riwaq@wahat.example", fromName: "Wahat" });
  await call(admin, "POST", "/invitations", { emails: [email], departmentId: null, groupId: null, days: 7 });
  const mine = () => mail.messages.find((m) => m.includes(`To: ${email}`) || m.includes(`<${email}>`));
  await expect.poll(mine, { timeout: 30_000 }).toBeTruthy();
  mail.close();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: "en-GB" });
  const page = await context.newPage(), password = `a phrase for ${lastName}`;
  await page.goto(readMail(mine()!).link);
  await page.getByRole("link", { name: "Continue" }).click();
  for (let step = 0; step < 2; step++) {
    await expect(page.locator("form")).toBeVisible();
    if (await page.locator("#password-new").count()) {
      await page.locator("#password-new").fill(password);
      await page.locator("#password-confirm").fill(password);
    } else {
      await page.locator("#firstName").fill("Salem");
      await page.locator("#lastName").fill(lastName);
    }
    await page.locator('form [type="submit"]').first().click();
    await page.waitForLoadState();
  }
  await expect(page.getByRole("heading", { name: "Your account is ready" })).toBeVisible();
  return { page, context, email, password };
}

/** The six digits that an authenticator app shows for a setup key. */
export function code(secret: string, at = Date.now()) {
  const bits = [...secret.replace(/\s|=/g, "")].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)));
  const mac = createHmac("sha1", key).update(counter).digest();
  return String((mac.readUInt32BE(mac[19]! & 15) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}
