import { expect, test, type BrowserContext, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { request as httpsRequest } from "node:https";

const layout = process.env.RIWAQ_LAYOUT as "single-domain" | "subdomains";
const admin = `${process.env.ADMIN_URL}/`, sso = process.env.SSO_URL!, portal = `${process.env.PORTAL_URL}/`;
const owner = { email: "noura@wahat.example", password: process.env.OWNER_PASSWORD! };
const adminAt = new URL(admin), ssoAt = new URL(sso);
const sessionCookie = "__Secure-riwaq_admin_session";
const ca = readFileSync(process.env.RIWAQ_CA!);

type Answer = { status: number; headers: Record<string, string | string[] | undefined>; text: string };

/**
 * One request from outside the browser, so that headers a browser would not let a page set (Origin,
 * X-Forwarded-For) can be sent and redirects are seen as they are. The names end in .localhost, which this
 * machine does not look up, so the connection goes to the loopback address; the certificate is still checked
 * for the name, against the test's own authority.
 */
function send(method: string, url: string, o: { headers?: Record<string, string>; json?: unknown; cookiesOf?: BrowserContext } = {}): Promise<Answer> {
  return (async () => {
    const at = new URL(url), body = o.json === undefined ? undefined : JSON.stringify(o.json);
    const cookie = o.cookiesOf ? (await o.cookiesOf.cookies(url)).map((c) => `${c.name}=${c.value}`).join("; ") : "";
    const headers: Record<string, string> = { Host: at.host, ...(body ? { "Content-Type": "application/json", "Content-Length": String(Buffer.byteLength(body)) } : {}), ...(cookie ? { Cookie: cookie } : {}), ...o.headers };
    return new Promise<Answer>((resolve, reject) => {
      const req = httpsRequest({ host: "127.0.0.1", port: at.port, servername: at.hostname, path: at.pathname + at.search, method, headers, ca }, (res) => {
        let text = "";
        res.setEncoding("utf8").on("data", (d: string) => (text += d)).on("end", () => resolve({ status: res.statusCode!, headers: res.headers, text }));
      });
      req.on("error", reject).end(body);
    });
  })();
}

function watchErrors(page: Page, expected = /status of 401/) {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  // A visitor without a session is answered 401 once and sent to sign in. Nothing else is expected.
  page.on("console", (m) => { if (m.type() === "error" && !expected.test(m.text())) errors.push(m.text()); });
  return errors;
}

async function signIn(page: Page, path: string) {
  // Docker may still be changing the runner's networks when the first page opens: Chrome then reports the change once.
  await page.goto(admin + path).catch((e: Error) => {
    if (!e.message.includes("ERR_NETWORK_CHANGED")) throw e;
    return page.goto(admin + path);
  });
  await page.locator("#kc-page-title").waitFor();
  expect(page.url().startsWith(`${sso}/realms/riwaq/`), page.url()).toBe(true);
  await page.locator("#username").fill(owner.email);
  await page.locator("#password").fill(owner.password);
  await page.locator("#kc-login").click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
}

test(`${layout}: a nested address opens through sign-in, survives a refresh, and the pages run under their policy`, async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "settings/about");
  expect(page.url()).toBe(`${admin}settings/about`);
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();

  const reloaded = await page.reload();
  expect(page.url()).toBe(`${admin}settings/about`);
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
  const headers = reloaded!.headers();
  expect(headers["content-security-policy"]).toMatch(/default-src 'self'; script-src 'self' 'sha256-[^;]+; style-src 'self'/);
  expect(headers["content-security-policy"]).toContain("frame-ancestors 'none'");
  expect(headers["strict-transport-security"]).toContain("max-age=31536000");
  expect(headers["cache-control"]).toBe("no-cache");
  expect(headers["server"]).toBeUndefined();

  // Every section loads its scripts, styles, fonts and pictures from its own address, without a refused request.
  for (const [path, heading] of [["", /Noura/], ["people", "People"], ["organization", /./], ["sign-in", "Sign-in"], ["sign-in/history", "Sign-in"], ["apps", "Apps"], ["security", "Security"], ["audit", /./], ["settings/email", "Settings"]] as const) {
    await page.goto(admin + path);
    await expect(page.getByRole("heading", { level: 1, name: heading })).toBeVisible();
    await page.waitForLoadState("networkidle");
  }
  // Moving inside the app and opening a deep address directly give the same page.
  await page.goto(`${admin}people`);
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Settings" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
  expect(new URL(page.url()).pathname.startsWith(`${adminAt.pathname}settings`)).toBe(true);
  expect(errors).toEqual([]);

  // A fingerprinted file may be kept for good; a missing one is missing, not the page under another name.
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => e.name).find((n) => /\/assets\/[^/]+\.js$/.test(n)));
  expect(loaded, "the page loaded no script from assets/").toBeTruthy();
  expect(loaded!.startsWith(`${admin}assets/`), loaded).toBe(true);
  const script = await send("GET", loaded!);
  expect(script.status).toBe(200);
  expect(script.headers["cache-control"]).toBe("public, max-age=31536000, immutable");
  expect(script.headers["content-type"]).toContain("javascript");
  expect((await send("GET", `${admin}assets/missing-0000.js`)).status).toBe(404);
  const unknown = await send("GET", `${admin}api/v1/no-such-thing`, { cookiesOf: page.context() });
  expect(unknown.status).toBe(404);
  expect(unknown.headers["content-type"]).toContain("application/problem+json");
});

test(`${layout}: cookies belong to one product and changes need the product's own origin`, async ({ page, context }) => {
  await signIn(page, "people");
  const cookies = await context.cookies([admin, `${sso}/realms/riwaq/`]);
  const session = cookies.find((c) => c.name === sessionCookie)!;
  expect(session, cookies.map((c) => c.name).join(", ")).toBeTruthy();
  expect({ domain: session.domain, path: session.path, secure: session.secure, httpOnly: session.httpOnly, sameSite: session.sameSite })
    .toEqual({ domain: adminAt.hostname, path: adminAt.pathname, secure: true, httpOnly: true, sameSite: "Lax" });
  // Nothing is set for a whole parent domain, and nothing readable by scripts carries a session.
  for (const c of cookies) {
    expect(c.domain.startsWith("."), `${c.name} is set for ${c.domain}`).toBe(false);
    expect(c.secure, c.name).toBe(true);
  }
  const signInCookies = cookies.filter((c) => c.name.startsWith("KEYCLOAK_") || c.name === "AUTH_SESSION_ID");
  expect(signInCookies.length).toBeGreaterThan(0);
  for (const c of signInCookies) {
    expect(c.domain, c.name).toBe(ssoAt.hostname);
    expect(c.path, c.name).toBe(`${ssoAt.pathname === "/" ? "" : ssoAt.pathname}/realms/riwaq/`);
  }
  // The sign-in service never receives Admin's session, and Admin never receives the sign-in service's.
  expect((await context.cookies(`${sso}/realms/riwaq/`)).some((c) => c.name === sessionCookie)).toBe(false);
  expect((await context.cookies(admin)).some((c) => c.name.startsWith("KEYCLOAK_"))).toBe(false);

  const body = { nameEn: "Routing", nameAr: "التوجيه", parentId: null };
  const post = (headers: Record<string, string>) => send("POST", `${admin}api/v1/departments`, { json: body, headers, cookiesOf: context });
  expect((await post({ Origin: "https://elsewhere.example", "X-Riwaq-Request": "1" })).status).toBe(403);
  expect((await post({ Origin: adminAt.origin })).status).toBe(403);
  expect((await post({ "X-Riwaq-Request": "1" })).status).toBe(403);
  if (layout === "subdomains") expect((await post({ Origin: ssoAt.origin, "X-Riwaq-Request": "1" })).status).toBe(403);
  const list = () => send("GET", `${admin}api/v1/departments`, { cookiesOf: context });
  expect((await list()).status).toBe(200);
  expect((await list()).text).not.toContain("Routing");
  // The same request from the product's own origin is accepted, so the refusals above were about the origin.
  const own = await post({ Origin: adminAt.origin, "X-Riwaq-Request": "1" });
  expect(own.status, own.text).toBe(201);
  expect((await list()).text).toContain("Routing");

  // A visitor can't choose the address Riwaq records for them.
  const networks = JSON.parse((await send("GET", `${admin}api/v1/security/networks`, { cookiesOf: context, headers: { "X-Forwarded-For": "203.0.113.99", "X-Real-IP": "203.0.113.99", Forwarded: "for=203.0.113.99" } })).text) as { yourAddress: string };
  expect(networks.yourAddress).toMatch(/^\d+\.\d+\.\d+\.\d+$/);
  expect(networks.yourAddress).not.toBe("203.0.113.99");
});

test(`${layout}: only signing in reaches Keycloak, and it describes itself by its public address`, async () => {
  const found = await send("GET", `${sso}/realms/riwaq/.well-known/openid-configuration`);
  expect(found.status).toBe(200);
  const d = JSON.parse(found.text) as Record<string, string>;
  expect(d.issuer).toBe(`${sso}/realms/riwaq`);
  for (const k of ["authorization_endpoint", "token_endpoint", "jwks_uri", "end_session_endpoint", "userinfo_endpoint"]) expect(d[k]!.startsWith(`${sso}/realms/riwaq/`), `${k}: ${d[k]}`).toBe(true);
  for (const path of ["/admin/", "/admin/master/console/", "/admin/realms/riwaq/users", "/realms/master/.well-known/openid-configuration", "/realms/master/protocol/openid-connect/token", "/metrics", "/health", "/health/ready"]) {
    const res = await send(path.endsWith("/token") ? "POST" : "GET", sso + path);
    expect(res.status, path).toBe(404);
    expect(String(res.headers["content-type"] ?? ""), path).not.toContain("json"); // Caddy's answer, not Keycloak's
  }
  if (layout === "single-domain") {
    const bare = await send("GET", admin.slice(0, -1));
    expect([bare.status, bare.headers["location"]]).toEqual([308, "/admin/"]);
    // Portal is the front door, and its pages answer every address no other product has.
    for (const path of ["/", "/no-such-product/"]) {
      const door = await send("GET", `${adminAt.origin}${path}`);
      expect([door.status, door.headers["content-type"]], path).toEqual([200, "text/html; charset=utf-8"]);
      expect(door.text, path).toMatch(/"\/assets\/[^"]+\.js"/); // Portal's own files, at the root
    }
    expect((await send("GET", `${adminAt.origin}/api/v1/apps`)).status).toBe(401);
    expect((await send("GET", `${adminAt.origin}/sso`)).status).toBe(404);
  } else {
    expect((await send("GET", `${ssoAt.origin}/`)).status).toBe(404);
  }
});

test(`${layout}: signing out ends the session everywhere`, async ({ page, context }) => {
  const errors = watchErrors(page);
  await signIn(page, "people");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  // Back at Admin, which sends a visitor with no session to the sign-in page.
  await page.locator("#kc-page-title").waitFor();
  expect(page.url().startsWith(`${sso}/realms/riwaq/`)).toBe(true);
  expect((await context.cookies(admin)).some((c) => c.name === sessionCookie)).toBe(false);
  expect((await send("GET", `${admin}api/v1/me`, { cookiesOf: context })).status).toBe(401);
  expect(errors).toEqual([]);
});

test(`${layout}: Monitoring shows what the Agent measures, and a restart goes through the Agent and is recorded`, async ({ page, context }) => {
  test.setTimeout(180_000);
  // While the database restarts, Admin answers 503 for a moment and the browser reports each such answer. On Linux
  // the restarted container also gets a new network interface on the host, which Chrome reports as a network change.
  const errors = watchErrors(page, /status of (401|503)|net::ERR_NETWORK_CHANGED/);
  await signIn(page, "monitoring");
  await expect(page.getByRole("heading", { level: 1, name: "Monitoring" })).toBeVisible();
  const cards = page.getByRole("listitem").filter({ has: page.getByRole("heading", { level: 3 }) });
  // The installation's own services, and nothing of the other projects on this machine.
  for (const name of ["Database", "Session store", "Sign-in service", "Riwaq Admin", "Riwaq Portal", "Web server", "Riwaq Agent"]) {
    await expect(page.getByRole("heading", { level: 3, name, exact: true })).toBeVisible();
  }
  await expect(cards).toHaveCount(7);
  await expect(page.getByRole("heading", { name: "Every service is running" })).toBeVisible({ timeout: 60_000 });
  await expect(page.getByText(/NaN|undefined/)).toHaveCount(0);
  // Every figure is measured: the disk is the one holding the installation, not an empty in-memory directory.
  await expect(page.getByText(/^0 B of /)).toHaveCount(0);
  // The Agent can't be restarted from here, and the API refuses it as well.
  await expect(page.getByRole("button", { name: /^Restart\W*Riwaq Agent\W*$/ })).toHaveCount(0);
  const own = { Origin: adminAt.origin, "X-Riwaq-Request": "1" };
  const self = await send("POST", `${admin}api/v1/monitoring/services/agent/restart`, { json: { key: crypto.randomUUID() }, headers: own, cookiesOf: context });
  expect([self.status, JSON.parse(self.text).code]).toEqual([422, "agent_not_restartable"]);
  const stranger = await send("POST", `${admin}api/v1/monitoring/services/postgres/restart`, { json: { key: crypto.randomUUID() }, headers: { "X-Riwaq-Request": "1" }, cookiesOf: context });
  expect(stranger.status).toBe(403);

  await page.getByRole("button", { name: /^Restart\W*Database\W*$/ }).click();
  const dialog = page.getByRole("dialog", { name: /^Restart\W*Database\W*\?$/ });
  await expect(dialog).toContainText(/Restarted after it, because they depend on it: \W*Sign-in service/);
  await dialog.getByRole("button", { name: "Restart" }).click();
  await page.waitForURL(/monitoring\/agent\/operations\/[0-9a-f]{28}$/);
  await expect(page.getByRole("heading", { level: 1, name: /^Restart\W*Database\W*$/ })).toBeVisible();
  await expect(page.getByText("Done", { exact: true })).toBeVisible({ timeout: 120_000 });
  await expect(page.getByText("Something went wrong")).toHaveCount(0);
  await expect(page.getByText("This page is not up to date")).toHaveCount(0);
  for (const step of ["Stop the service", "Start it again", "Wait until it is healthy", "Restart the services that depend on it"]) await expect(page.getByText(step)).toBeVisible();
  // The sign-in service holds connections the restart closed, so it is declared to follow, and does.
  await expect(page.getByRole("region", { name: "Log" })).toContainText("keycloak is declared to be restarted with postgres");
  await expect(page.getByRole("region", { name: "Log" })).toContainText("Stopping postgres");
  await expect(page.getByRole("region", { name: "Log" })).toContainText("postgres is running and reports healthy");
  await expect(page.locator("dl").getByText("Noura Al-Harbi")).toBeVisible(); // who asked

  // Admin uses the database again after the restart, and the request is in the audit log.
  await page.goto(`${admin}audit?action=service.restart`);
  await expect(page.getByText("Asked the Agent to restart a service").first()).toBeVisible();
  await page.goto(`${admin}monitoring/agent/operations`);
  await expect(page.getByRole("link", { name: /^Restart\W*Database\W*$/ })).toHaveCount(1);
  await page.goto(`${admin}monitoring`);
  await expect(page.getByRole("heading", { name: "Every service is running" })).toBeVisible({ timeout: 60_000 });
  expect(errors).toEqual([]);
});

test(`${layout}: each product is listed with the full address the installation's settings give it, and the sign-in service with the version it reports`, async ({ page }) => {
  await signIn(page, "apps");
  type App = { id: string; url: string; address: string; version: string };
  const list = async () => (await page.evaluate(async (base) => (await fetch(`${base}api/v1/apps`, { headers: { "X-Riwaq-Request": "1" } })).json(), admin)).items as App[];
  await expect.poll(async () => (await list()).find((a) => a.id === "sso")?.version, { timeout: 60_000 }).toBe("26.8.3");
  const apps = await list();
  expect(apps.find((a) => a.id === "admin")?.address).toBe(admin);
  expect(apps.find((a) => a.id === "sso")?.address).toBe(`${sso}/`);
});

test(`${layout}: Portal opens with the same sign-in, lists what the person may open, and leads to Admin without signing in again`, async ({ page, context }) => {
  const errors = watchErrors(page);
  await page.goto(portal);
  await page.locator("#kc-page-title").waitFor();
  expect(page.url().startsWith(`${sso}/realms/riwaq/`), page.url()).toBe(true);
  await page.locator("#username").fill(owner.email);
  await page.locator("#password").fill(owner.password);
  await page.locator("#kc-login").click();
  // Only core products are installed: there is nothing to launch yet, and the page says so.
  await expect(page.getByRole("heading", { level: 1, name: "No apps yet" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Account" })).toContainText("Noura");
  expect(page.url()).toBe(portal);
  const cookies = await context.cookies(portal);
  const own = cookies.find((c) => c.name === "__Secure-riwaq_portal_session");
  expect(own?.httpOnly && own.secure && own.sameSite === "Lax", JSON.stringify(own)).toBe(true);
  // The administrator's own Admin, from the account menu's neighbours: the session of the sign-in service is enough.
  await page.goto(admin);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("Noura");
  expect(page.url()).toBe(admin);
  // Portal's API needs Portal's own session and origin.
  expect((await send("GET", `${portal}api/v1/me`)).status).toBe(401);
  const foreign = await send("POST", `${portal}auth/logout`, { headers: { Origin: "https://evil.example" }, cookiesOf: context });
  expect(foreign.status).toBe(403);
  expect(errors).toEqual([]);
});
