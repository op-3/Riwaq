import { expect, test } from "@playwright/test";
import { answered, api, env, guest, openAdmin, paths, seesOther, setMedia, startMeeting, watch } from "./meetings";

// Meetings on the server that install.spec.ts has set up: through its web server, its media server and its relay, as
// published by Docker. Run by scripts/install-test.sh; the sign-in is the one that test left.
test.use({ storageState: env("RIWAQ_SESSION") });
test("people meet through the installed media server and relay, and a recording reaches Drive", async ({ page, browser }) => {
  await openAdmin(page);
  const servers = await api(page, "GET", "/admin/api/v1/meet/servers");
  expect(servers.body.items[0].health.up).toBe(true);

  await watch(page);
  // 1. Two people, connected directly (with a guest Meet would choose the media server). The guest may use only the
  // relay, so its port and credentials are proved.
  await setMedia(page, { allowed: ["direct"], default: "auto" });
  let code = await startMeeting(page);
  let omar = await guest(browser, page, code, "Omar", true);
  await Promise.all([seesOther(page), seesOther(omar)]);
  const relayed = await paths(omar);
  expect(relayed.length).toBeGreaterThan(0);
  for (const p of relayed) expect(p).toMatch(/^relay\//);

  // 2. A meeting of three on the media server. Its published port carries it over UDP (TCP is only the way out of strict
  // networks), and the guest who can use only the relay reaches it too.
  await omar.context().close();
  await setMedia(page, { allowed: ["direct", "sfu"], default: "auto" });
  code = await startMeeting(page);
  omar = await guest(browser, page, code, "Omar", true);
  const layla = await guest(browser, page, code, "Layla");
  await expect(async () => {
    const live = await api(page, "GET", "/admin/api/v1/meet/live");
    expect(live.body.items[0]).toMatchObject({ mode: "sfu", people: 3 });
  }).toPass({ timeout: 30_000 });
  const port = `${env("RIWAQ_MEDIA_IP")}:7882`;
  await expect(async () => {
    expect(await paths(layla)).not.toEqual([]);
    expect((await answered(omar)).filter((p) => p.startsWith("relay/") && p.endsWith(`>${port}`))).not.toEqual([]);
    for (const p of await paths(layla)) expect(p).toMatch(/^(host|srflx|prflx)\/udp>/);
    for (const p of await paths(omar)) expect(p).toMatch(/^relay\//);
  }).toPass({ timeout: 20_000 });
  await Promise.all([page, omar, layla].map((p) => seesOther(p, 3)));
  await page.screenshot({ path: "../../test-results/install/meeting.png" });

  // 3. Recording, by the recorder on the private networks, into the organizer's Drive.
  await page.getByRole("button", { name: "More", exact: true }).click();
  await page.getByRole("menuitem", { name: /record/i }).click();
  const start = page.getByRole("dialog").getByRole("button", { name: /record/i });
  await start.click();
  await expect(layla.getByText(/^(Recording|REC)/i).first()).toBeVisible({ timeout: 60_000 });
  await page.waitForTimeout(12_000);
  await page.getByRole("button", { name: "Leave", exact: true }).click();
  await page.getByRole("menuitem", { name: "End for everyone" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "End for everyone" }).click();
  await expect(layla.getByText("The host ended the meeting")).toBeVisible();
  await expect(async () => {
    const r = await api(page, "GET", "/meet/api/v1/recordings");
    expect(r.body.items[0]).toMatchObject({ state: "completed" });
  }).toPass({ timeout: 3 * 60_000, intervals: [3_000] });
});
