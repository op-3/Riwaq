// A meeting encrypted end to end, in real browsers: directly between two, then through a real media server with
// three. Someone who controls that server listens in, and gets nothing they can decode; in an ordinary meeting the
// same listener sees everything, which shows that the listener works.
// Run by apps/meet/backend/internal/api/browser_test.go, which says how.
import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

const [url, code, encrypted, ...users] = process.argv.slice(2);
const secret = encrypted === "true";
// A hidden participant, as whoever holds the media server's keys can make.
const listenerToken = (room) => {
  const part = (v) => Buffer.from(JSON.stringify(v)).toString("base64url"), now = Math.floor(Date.now() / 1000);
  const body = `${part({ alg: "HS256", typ: "JWT" })}.${part({ iss: process.env.LIVEKIT_KEY, sub: "listener", nbf: now - 5, exp: now + 120,
    video: { room, roomJoin: true, canSubscribe: true, canPublish: false, hidden: true } })}`;
  return `${body}.${createHmac("sha256", process.env.LIVEKIT_SECRET).update(body).digest("base64url")}`;
};
const library = fileURLToPath(new URL("../../node_modules/livekit-client/dist/livekit-client.umd.js", import.meta.url));
const errors = [], wire = [], said = [];
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || undefined, args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--enable-features=RunVideoCaptureServiceInBrowserProcess",
  "--allow-loopback-in-peer-connection"] /* the test media server is on this machine */ });

async function person(user) {
  const page = await (await browser.newContext({ extraHTTPHeaders: { "X-Test-User": user } })).newPage();
  await page.addInitScript(() => {
    navigator.mediaDevices.getUserMedia = async (c) => {
      if (c.audio) {
        const ctx = new AudioContext(), tone = ctx.createOscillator(), out = ctx.createMediaStreamDestination();
        tone.connect(out);
        tone.start();
        return out.stream;
      }
      const canvas = Object.assign(document.createElement("canvas"), { width: 640, height: 360 }), g = canvas.getContext("2d");
      let n = 0;
      setInterval(() => { g.fillStyle = `hsl(${n++ * 7} 60% 50%)`; g.fillRect(0, 0, 640, 360); }, 50);
      return canvas.captureStream(20);
    };
  });
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (["error", "warning"].includes(m.type())) said.push(m.text()); });
  page.on("websocket", (ws) => {
    if (!ws.url().includes("/api/v1/live")) return; // Meet's own; the media server's carries no content
    for (const way of ["framesent", "framereceived"]) ws.on(way, ({ payload }) => wire.push(String(payload)));
  });
  await page.goto(`${url}/${code}`);
  await page.getByRole("button", { name: "Join now" }).click();
  return page;
}
// Every camera shown, moving, for `n` people.
const playing = async (page, n) => {
  await page.waitForFunction((k) => document.querySelectorAll("video").length === k, n, { timeout: 20000 });
  const at = await page.evaluate(() => [...document.querySelectorAll("video")].map((v) => v.getVideoPlaybackQuality().totalVideoFrames));
  await page.waitForFunction((was) => { const v = [...document.querySelectorAll("video")]; return v.length === was.length && v.every((x, i) => x.getVideoPlaybackQuality().totalVideoFrames > was[i] + 15); }, at, { timeout: 20000 });
};
const codeOf = (page) => page.getByTestId("security-code").innerText().then((x) => x.replace(/\D+/g, ""));

try {
  const pages = [await person(users[0]), await person(users[1])];
  for (const p of pages) await playing(p, 2);
  console.log("two: each sees the other");
  if (secret) {
    for (const p of pages) {
      await p.getByText("End-to-end encrypted").first().waitFor();
      await p.getByRole("button", { name: "Meeting information" }).click();
    }
    const [a, b] = await Promise.all(pages.map(codeOf));
    assert.match(a, /^\d{40}$/);
    assert.equal(a, b, "security codes differ");
    pages.first = a;
  }
  pages.push(await person(users[2]));
  await Promise.all(pages.map((p) => playing(p, 3)));
  console.log("three, through the media server: everyone sees everyone");
  if (secret) {
    await pages[2].getByRole("button", { name: "Meeting information" }).click();
    await pages[0].waitForFunction((was) => document.querySelector("[data-testid=security-code]").innerText.replace(/\D+/g, "") !== was, pages.first);
    const codes = await Promise.all(pages.map(codeOf));
    assert.equal(new Set(codes).size, 1, `security codes differ: ${codes}`);
  }

  // Chat reaches everyone.
  for (const p of pages) await p.getByRole("button", { name: "Chat", exact: true }).click();
  await pages[0].getByRole("textbox", { name: "Message everyone" }).fill("The budget is 5000");
  await pages[0].getByRole("button", { name: "Send" }).click();
  for (const p of pages) await p.getByText("The budget is 5000").waitFor({ timeout: 5000 });
  const all = wire.join("\n");
  assert.equal(all.includes("The budget is 5000"), !secret, "chat on the live connection");
  assert.equal(all.includes("a=fingerprint"), !secret, "connection fingerprints on the live connection");

  // The listener on the media server.
  const media = wire.map((x) => { try { return JSON.parse(x); } catch { return {}; } }).find((m) => m.mode?.token).mode;
  const lk = { url: media.url, token: listenerToken(JSON.parse(Buffer.from(media.token.split(".")[1], "base64url")).video.room) };
  const ear = await (await browser.newContext({ bypassCSP: true })).newPage();
  await ear.goto(`${url}/${code}`);
  await ear.addScriptTag({ path: library });
  const heard = await ear.evaluate(async ({ url, token }) => {
    const { Room, RoomEvent } = globalThis.LivekitClient;
    const r = new Room();
    const tracks = [];
    r.on(RoomEvent.TrackSubscribed, (t) => { tracks.push(t); document.body.append(t.attach()); });
    await r.connect(url, token);
    await new Promise((f) => setTimeout(f, 8000));
    return Promise.all(tracks.map(async (t) => {
      const s = [...(await t.receiver.getStats()).values()].find((x) => x.type === "inbound-rtp");
      return { kind: t.kind, bytes: s.bytesReceived, frames: s.framesDecoded ?? 0 };
    }));
  }, lk);
  console.log("the listener:", JSON.stringify(heard));
  const video = heard.filter((x) => x.kind === "video");
  assert.equal(video.length, 3);
  for (const v of video) {
    assert.ok(v.bytes > 10000, "the listener received nothing, which proves nothing");
    if (secret) assert.equal(v.frames, 0, "the listener decoded video");
    else assert.ok(v.frames > 30, "the listener can't decode even an ordinary meeting");
  }

  // Someone leaves: the others go on with new keys.
  await pages[2].close();
  await Promise.all(pages.slice(0, 2).map((p) => playing(p, 2).catch(() => playing(p, 3))));
  assert.deepEqual(errors, [], "errors in the page");
  if (process.env.SHOTS) await pages[0].screenshot({ path: `${process.env.SHOTS}/e2ee-${secret}.png` });
} catch (e) {
  console.log([...new Set(said)].slice(0, 20).join("\n")); // what the pages said, for whoever reads the failure
  throw e;
} finally {
  await browser.close();
}
