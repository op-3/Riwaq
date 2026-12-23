import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { answered, api, env, guest, openAdmin, seesOther, setMedia, startMeeting, watch } from "./meetings";

// A second media server (infrastructure/media-node), whose certificate a private authority signed, registered in Admin:
// it is refused until its authority is trusted, carries meetings, and hands them over when it stops. It runs only where
// such a server has been started beside the installation: RIWAQ_NODE is its .env file, RIWAQ_NODE_CA its authority.
test.skip(!process.env.RIWAQ_NODE, "no second media server");
test.use({ storageState: env("RIWAQ_SESSION") });
const A = "/admin/api/v1";

test("another media server carries meetings, and they survive when it stops", async ({ page, browser }) => {
  const node = Object.fromEntries(readFileSync(env("RIWAQ_NODE"), "utf8").trim().split("\n").map((l) => l.trim().split(/=(.*)/s).slice(0, 2))) as Record<string, string>;
  const call = async (method: string, path: string, body?: unknown) => { const r = await api(page, method, A + path, body); expect(r.status, `${method} ${path}: ${JSON.stringify(r.body)}`).toBeLessThan(300); return r.body; };
  const docker = (...a: string[]) => execFileSync("docker", a, { encoding: "utf8" });
  await openAdmin(page);
  const list = async () => (await call("GET", "/meet/servers")).items as { id: string; name: string; builtin: boolean; health?: { up: boolean } }[];
  for (const s of await list()) if (!s.builtin) await call("DELETE", `/meet/servers/${s.id}`);

  // Its authority isn't trusted yet: said so, and nothing is skipped to make it work.
  await page.goto("https://riwaq.localhost/admin/meet/servers");
  await page.getByRole("button", { name: "Add server" }).click();
  const dialog = page.getByRole("dialog");
  const { status, body: added } = await api(page, "POST", `${A}/meet/servers`, { name: "Second", url: `wss://${node.HOST}`, apiUrl: `https://${node.HOST}`, apiKey: node.API_KEY, apiSecret: node.API_SECRET, group: "", priority: 1, maxPeople: 50, metricsUrl: "" });
  expect(status, JSON.stringify(added)).toBeLessThan(300);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  const second = (await list()).find((s) => !s.builtin)!, own = (await list()).find((s) => s.builtin)!;
  const before = await call("POST", `/meet/servers/${second.id}/test`);
  console.log("before trust", JSON.stringify(before));
  if (!before.ok) {
    expect(before.error).toBe("certificate");
    const op = await call("POST", "/security/authorities", { pem: readFileSync(env("RIWAQ_NODE_CA"), "utf8"), key: crypto.randomUUID() });
    await expect(async () => { await openAdmin(page); expect((await api(page, "GET", `${A}/agent/operations/${op.id}`)).body.state).toBe("done"); }).toPass({ timeout: 5 * 60_000, intervals: [3_000] });
    await expect(async () => expect(await call("POST", `/meet/servers/${second.id}/test`)).toMatchObject({ ok: true })).toPass({ timeout: 60_000 });
  }

  // Riwaq's own media server is in maintenance: the meeting is held on the second.
  await setMedia(page, { allowed: ["sfu"], default: "sfu" });
  await expect(async () => expect((await list()).find((s) => s.id === second.id)?.health?.up).toBe(true)).toPass({ timeout: 60_000 });
  await call("PUT", `/meet/servers/${own.id}/state`, { state: "maintenance" });
  const host = await page.context().newPage();
  await watch(host);
  const code = await startMeeting(host), omar = await guest(browser, host, code, "Omar");
  await Promise.all([seesOther(host), seesOther(omar)]);
  await expect.poll(() => answered(host)).toContainEqual(expect.stringContaining(`>${node.NODE_IP}:7882`));
  const live = async () => (await call("GET", "/meet/live")).items.find((m: { people: number }) => m.people === 2) as { server: string } | undefined;
  expect((await live())?.server).toBe(second.id);

  // It stops. The first takes the meeting, and both see each other again without doing anything.
  await call("PUT", `/meet/servers/${own.id}/state`, { state: "active" });
  const at = Date.now();
  docker("stop", "-t", "1", "riwaq-media-node-livekit-1");
  try {
    await expect.poll(async () => (await live())?.server, { timeout: 90_000 }).toBe(own.id);
    const moving = (p: typeof host) => p.evaluate(async () => { const v = [...document.querySelectorAll("video")]; const t = v.map((x) => x.currentTime); await new Promise((r) => setTimeout(r, 700)); return v.length >= 2 && v.every((x, i) => x.currentTime > t[i]!); });
    await expect.poll(() => moving(host), { timeout: 60_000 }).toBe(true);
    await expect.poll(() => moving(omar), { timeout: 60_000 }).toBe(true);
    console.log("back after ms", Date.now() - at);
    await expect.poll(async () => (await list()).find((s) => s.id === second.id)?.health?.up, { timeout: 60_000 }).toBe(false);
    await page.goto(`https://riwaq.localhost/admin/meet/servers/${second.id}`);
    await expect(page.getByRole("main")).toContainText(/not answering|did not answer|doesn.t answer/i);
    await page.screenshot({ path: `${env("RIWAQ_SESSION")}-server-down.png` });
  } finally { docker("start", "riwaq-media-node-livekit-1"); }

  // No media server at all, and only media servers allowed: people are told, and nothing pretends to work.
  await call("PUT", `/meet/servers/${second.id}/state`, { state: "disabled" });
  await call("PUT", `/meet/servers/${own.id}/state`, { state: "disabled" });
  await expect(host.getByText(/no media server is available/)).toBeVisible({ timeout: 90_000 });
  await host.screenshot({ path: `${env("RIWAQ_SESSION")}-no-server.png` });
  await call("PUT", `/meet/servers/${own.id}/state`, { state: "active" });
  await expect.poll(() => seesOther(host).then(() => true), { timeout: 90_000 }).toBe(true);
});
