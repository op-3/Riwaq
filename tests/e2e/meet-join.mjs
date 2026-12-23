// Two people join a meeting, see each other, and leave, several times. A camera and the
// other's microphone that started at the same moment once left both without any media: both sides offered at once.
// Run by apps/meet/backend/internal/api/browser_test.go, which says how.
import assert from "node:assert/strict";
import { chromium } from "playwright-core";

const [url, code, ...users] = process.argv.slice(2);
const args = ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--enable-features=RunVideoCaptureServiceInBrowserProcess"];

for (let round = 0; round < 6; round++) {
  const errors = [], signals = [];
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || undefined, args });
  try {
    const pages = await Promise.all(users.map(async (user, i) => {
      const page = await (await browser.newContext({ extraHTTPHeaders: { "X-Test-User": user } })).newPage();
      await page.addInitScript(() => {
        globalThis.pcs = [];
        // The camera is a drawn picture and the microphone a tone: Chromium's own fake camera drops out for a moment
        // after a cold start, on any page. `readyAt` is when a device being opened is ready, the same in both pages.
        globalThis.readyAt = 0;
        const ready = () => new Promise((r) => setTimeout(r, Math.max(0, globalThis.readyAt - Date.now())));
        navigator.mediaDevices.getUserMedia = async (c) => {
          if (c.audio) {
            const ctx = new AudioContext(), tone = ctx.createOscillator(), out = ctx.createMediaStreamDestination();
            tone.connect(out);
            tone.start();
            await ready();
            return out.stream;
          }
          const canvas = Object.assign(document.createElement("canvas"), { width: 640, height: 360 }), g = canvas.getContext("2d");
          let n = 0;
          setInterval(() => { g.fillStyle = `hsl(${n++ * 7} 60% 50%)`; g.fillRect(0, 0, 640, 360); }, 50);
          const s = canvas.captureStream(20);
          await ready();
          return s;
        };
        const Real = RTCPeerConnection;
        globalThis.RTCPeerConnection = class extends Real { constructor(...a) { super(...a); globalThis.pcs.push(this); } };
      });
      page.on("pageerror", (e) => errors.push(e.message));
      page.on("websocket", (ws) => ws.on("framesent", ({ payload }) => {
        const m = typeof payload === "string" ? JSON.parse(payload) : {};
        if (m.t === "signal" && (m.data.candidate === undefined || m.data.candidate)) signals.push(`${i}: ${m.data.candidate?.candidate ?? m.data.description?.type ?? JSON.stringify(m.data)} ${JSON.stringify(m.data.labels ?? {})}`);
      }));
      await page.goto(`${url}/${code}`);
      return page;
    }));
    // Every other round both come in with everything off; then one's camera and the other's microphone start together.
    const late = round % 2 === 1;
    if (late) for (const p of pages) for (const k of ["camera", "microphone"]) await p.getByRole("button", { name: `Turn off ${k}` }).first().click();
    const join = (p) => p.getByRole("button", { name: "Join now" }).click();
    if (round % 4 < 2) for (const p of pages) await join(p);
    else await Promise.all(pages.map(join));
    if (late) {
      await Promise.all(pages.map((p) => p.waitForFunction(() => globalThis.pcs.some((c) => c.connectionState === "connected"), null, { timeout: 8000 })));
      const at = Date.now() + 1000;
      await Promise.all(pages.map((p) => p.evaluate((v) => { globalThis.readyAt = v; }, at)));
      await Promise.all(pages.map((p, i) => p.getByRole("button", { name: i ? "Turn on microphone" : "Turn on camera" }).click()));
      await pages[1].waitForTimeout(at + 500 - Date.now());
      await pages[1].getByRole("button", { name: "Turn on camera" }).click();
    }
    for (const p of pages) {
      // Two cameras, the other's really playing.
      await p.waitForFunction(() => { const v = [...document.querySelectorAll("video")]; return v.length === 2 && v.every((x) => x.currentTime > 0); }, null, { timeout: 8000 })
        .catch(async () => {
          const now = await Promise.all(pages.map((q) => q.evaluate(() => ({
            videos: [...document.querySelectorAll("video")].map((v) => ({ time: v.currentTime, ready: v.readyState, paused: v.paused, muted: v.srcObject?.getTracks().map((x) => `${x.readyState} ${x.muted}`) })),
            pcs: globalThis.pcs?.map((c) => [c.connectionState, c.iceConnectionState, c.signalingState]) }))));
          assert.fail(`round ${round}: no video from the other\n${JSON.stringify(now, null, 1)}\n${signals.join("\n")}`);
        });
    }
    if (round === 0) {
      // The browser ends the camera (unplugged, say): it is opened again, and the other sees it.
      await pages[0].evaluate(() => { const v = [...document.querySelectorAll("video")].at(-1); globalThis.old = v.srcObject.getTracks()[0]; globalThis.old.stop(); globalThis.old.dispatchEvent(new Event("ended")); });
      await pages[0].waitForFunction(() => { const t = [...document.querySelectorAll("video")].at(-1)?.srcObject?.getTracks()[0]; return t && t !== globalThis.old && t.readyState === "live"; }, null, { timeout: 8000 });
      const at = await pages[1].evaluate(() => { const v = document.querySelector("video"); return v.getVideoPlaybackQuality().totalVideoFrames; });
      await pages[1].waitForFunction((n) => document.querySelector("video")?.getVideoPlaybackQuality().totalVideoFrames > n + 10, at, { timeout: 8000 });
      // Turned off while it is still opening: nothing stays on.
      await pages[0].evaluate(() => { const g = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices); navigator.mediaDevices.getUserMedia = async (c) => { const s = await g(c); globalThis.late = s.getTracks()[0]; await new Promise((r) => setTimeout(r, 1000)); return s; }; });
      await pages[0].getByRole("button", { name: "Turn off camera" }).click();
      await pages[0].getByRole("button", { name: "Turn on camera" }).click();
      await pages[0].getByRole("button", { name: "Turn off camera" }).click();
      await pages[0].waitForFunction(() => globalThis.late?.readyState === "ended", null, { timeout: 8000 });
    }
    for (const p of pages) {
      await p.getByRole("button", { name: "Leave", exact: true }).click();
      const menu = p.getByRole("menuitem", { name: "Leave the meeting" });
      await menu.or(p.getByText("You left the meeting")).first().waitFor();
      if (await menu.count()) await menu.click();
      await p.getByText("You left the meeting").waitFor({ timeout: 5000 });
    }
    assert.deepEqual(errors, [], "errors in the page");
  } finally {
    await browser.close();
  }
  console.log(`round ${round}: both saw each other and left`);
}
