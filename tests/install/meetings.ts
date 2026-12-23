import { expect, type Browser, type Page } from "@playwright/test";
import { signInAgain } from "./administrator";

// What the meeting tests on an installed server share.
export const env = (name: string) => process.env[name]!;
export const site = "https://riwaq.localhost";
/** Where an app is, in the address layout under test (RIWAQ_TEST_LAYOUT): under the one address, or at a name of its own. */
export const appAt = (app: string) => (process.env.RIWAQ_TEST_LAYOUT === "subdomains" ? `https://${app}.riwaq.localhost` : `${site}/${app}`);

export const api = (page: Page, method: string, path: string, body?: unknown) => page.evaluate(async ([m, p, b]) => {
  const res = await fetch(p as string, { method: m as string, headers: { "X-Riwaq-Request": "1", "Content-Type": "application/json" }, body: b === undefined ? undefined : JSON.stringify(b) });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null };
}, [method, path, body] as const);

/** Keeps every connection the page makes, and can force it through the relay. */
export const watch = (page: Page, relayOnly = false) => page.addInitScript((only) => {
  const all: RTCPeerConnection[] = [];
  (globalThis as unknown as { pcs: RTCPeerConnection[] }).pcs = all;
  const Real = RTCPeerConnection;
  globalThis.RTCPeerConnection = class extends Real {
    constructor(c?: RTCConfiguration) { super(only ? { ...c, iceTransportPolicy: "relay" } : c); all.push(this); }
    override setConfiguration(c?: RTCConfiguration) { super.setConfiguration(only ? { ...c, iceTransportPolicy: "relay" } : c); }
  };
}, relayOnly);

/** The paths media really takes: "local type/protocol>remote address:port". */
export const paths = (page: Page) => routes(page, true);
/** Every path on which the other end has answered, taken or not. The one taken can name a port of the network between. */
export const answered = (page: Page) => routes(page, false);
const routes = (page: Page, taken: boolean) => page.evaluate(async (only) => {
  const out: string[] = [];
  for (const pc of (globalThis as unknown as { pcs: RTCPeerConnection[] }).pcs) {
    if (pc.connectionState !== "connected") continue;
    const s = new Map<string, Record<string, unknown>>();
    (await pc.getStats()).forEach((v) => s.set(v.id, v));
    const chosen = [...s.values()].filter((v) => v.type === "transport").map((v) => v.selectedCandidatePairId);
    for (const pair of s.values()) if (pair.type === "candidate-pair" && (only ? chosen.includes(pair.id) : Number(pair.responsesReceived) > 0)) {
      const l = s.get(pair.localCandidateId as string)!, r = s.get(pair.remoteCandidateId as string)!;
      out.push(`${l.candidateType}/${l.relayProtocol ?? l.protocol}>${r.address}:${r.port}`);
    }
  }
  return [...new Set(out)];
}, taken);

/** Every picture on the page, one's own among them, moves. */
export const seesOther = (page: Page, people = 2) => page.waitForFunction((n) => { const v = [...document.querySelectorAll("video")]; return v.length >= n && v.every((x) => x.currentTime > 0 && x.videoWidth > 0); }, people, { timeout: 30_000 });

/** One's own picture, before going in. The browser's simulated camera is now and then missing at first, for every page. */
async function camera(page: Page) {
  await expect(async () => {
    const off = page.getByRole("button", { name: "Turn on camera" });
    if (await off.isVisible()) await off.click();
    await page.waitForFunction(() => [...document.querySelectorAll("video")].some((v) => v.currentTime > 0), null, { timeout: 3_000 });
  }).toPass({ timeout: 30_000 });
}

/** "Start a meeting now", and in: the meeting's code. */
export async function startMeeting(page: Page) {
  await page.goto(`${appAt("meet")}/`);
  await page.getByRole("button", { name: /Start a meeting now/ }).click();
  await page.waitForURL(/\/\d{3}-\d{3}-\d{3}/);
  await camera(page);
  await page.getByRole("button", { name: "Join now" }).click();
  await page.getByRole("button", { name: "Leave", exact: true }).waitFor();
  return /\/(\d{3}-\d{3}-\d{3})/.exec(page.url())![1]!;
}

/** Somebody from outside asks to join, and the host lets them in. */
export async function guest(browser: Browser, host: Page, code: string, name: string, relayOnly = false) {
  const page = await (await browser.newContext({ storageState: { cookies: [], origins: [] } })).newPage();
  await watch(page, relayOnly);
  await page.goto(`${appAt("meet")}/${code}`);
  await page.getByLabel("Your name").fill(name);
  await camera(page);
  await page.getByRole("button", { name: /^(Ask to join|Join now)$/ }).click();
  await host.getByRole("button", { name: "Admit", exact: true }).first().click({ timeout: 20_000 });
  return page;
}

/** Opens Admin, signed in recently enough for sensitive changes. */
export async function openAdmin(page: Page) {
  await page.goto(`${site}/admin/`);
  const me = await api(page, "GET", "/admin/api/v1/me");
  if (me.status !== 200 || Date.parse(me.body.freshUntil) < Date.now() + 120_000) await signInAgain(page, site);
}

export async function setMedia(page: Page, change: Record<string, unknown>) {
  const A = `${new URL(appAt("admin")).pathname.replace(/\/$/, "")}/api/v1`;
  const { body } = await api(page, "GET", `${A}/meet/settings`);
  const res = await api(page, "PUT", `${A}/meet/settings/media`, { ...body.media, ...change });
  expect(res.status, JSON.stringify(res.body)).toBeLessThan(300);
}
