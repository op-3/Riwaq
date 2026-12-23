// Two Chromium windows in one meeting: one speaks a recording into its microphone, the other turns captions on.
// Run by apps/meet/backend/internal/api/browser_test.go, which says how.
// CHROMIUM: a browser to use instead of the one this Playwright downloads.
import assert from "node:assert/strict";
import { chromium } from "playwright-core";

const [url, code, viewerId, speakerId, wav, lang] = process.argv.slice(2);
// The viewer's interface is in `lang`; the speaker's is in English.
const T = {
  en: { mute: "Turn off microphone", join: "Join now", on: "Turn on captions", off: "Turn off captions", more: "More", title: "Captions", larger: "Larger", top: "Top" },
  ar: { mute: "إيقاف الميكروفون", join: "الانضمام الآن", on: "تشغيل الترجمة النصية", off: "إيقاف الترجمة النصية", more: "المزيد", title: "الترجمة النصية", larger: "أكبر", top: "الأعلى" },
}[lang];
const shots = process.env.SHOTS;
const say = (...a) => console.log(((Date.now() - t0) / 1000).toFixed(1) + "s", ...a);
const t0 = Date.now();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const refused = [], errors = [];
async function open(user, locale, args) {
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || undefined, args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--enable-features=RunVideoCaptureServiceInBrowserProcess", ...args] });
  const context = await browser.newContext({ locale, viewport: { width: 1280, height: 800 }, extraHTTPHeaders: { "X-Test-User": user } });
  const page = await context.newPage();
  // The camera is a drawn picture: Chromium's own fake camera drops out for a moment after a cold start, on any page.
  await page.addInitScript(() => {
    const real = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = async (c) => {
      if (c.audio) return real(c);
      const canvas = Object.assign(document.createElement("canvas"), { width: 640, height: 360 }), g = canvas.getContext("2d");
      let n = 0;
      setInterval(() => { g.fillStyle = `hsl(${n++ * 7} 60% 50%)`; g.fillRect(0, 0, 640, 360); }, 50);
      return canvas.captureStream(20);
    };
  });
  const speech = { frames: 0, bytes: 0 };
  page.on("websocket", (ws) => ws.on("framesent", ({ payload }) => { if (typeof payload !== "string") { speech.frames++; speech.bytes += payload.length; } }));
  page.on("response", (r) => { if (r.status() >= 400) refused.push(`${r.request().method()} ${r.url()} ${r.status()}`); });
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error") say("console:", m.text()); });
  await page.goto(`${url}/${code}`);
  return { browser, page, speech };
}

const [viewer, speaker] = await Promise.all([open(viewerId, lang, []), open(speakerId, "en", [`--use-file-for-fake-audio-capture=${wav}`])]);
try {
  await viewer.page.getByRole("button", { name: T.mute }).first().click();
  await viewer.page.getByRole("button", { name: T.join }).click();
  await speaker.page.getByRole("button", { name: "Join now" }).click();
  await viewer.page.getByText("Omar").first().waitFor();
  await sleep(2000);
  assert.deepEqual([await viewer.page.locator("video").count(), await speaker.page.locator("video").count()], [2, 2], "each sees both cameras");
  assert.equal(speaker.speech.frames + viewer.speech.frames, 0, "speech sent before captions were on");

  await viewer.page.getByRole("button", { name: T.on }).click();
  await speaker.page.getByText("Live captions are on.").waitFor({ timeout: 5000 });
  await speaker.page.getByText("Captions on", { exact: true }).waitFor();
  say("captions on; the speaker is told");
  const bar = viewer.page.locator('[aria-live="polite"]').filter({ hasText: /[\u0600-\u06ff]{3,}/ });
  await bar.waitFor({ timeout: 45000 });
  say("first caption:", (await bar.innerText()).replaceAll("\n", " | "));
  assert.match(await bar.innerText(), /^Omar/);
  assert.equal(await bar.evaluate((e) => getComputedStyle(e).direction), "rtl", "the bar follows the Arabic it shows");
  if (shots) await viewer.page.screenshot({ path: `${shots}/captions-bar-${lang}.png` });
  assert.equal(await speaker.page.locator('[aria-live="polite"]').filter({ hasText: /[\u0600-\u06ff]{3,}/ }).count(), 0, "the speaker didn't ask for captions");
  assert.equal(viewer.speech.frames, 0, "a muted page sent speech");
  const a = speaker.speech.bytes, at = Date.now();
  await sleep(5000);
  const rate = (speaker.speech.bytes - a) / ((Date.now() - at) / 1000);
  say("speech:", Math.round(rate), "bytes/s (32000 is 16 kHz)");
  assert.ok(rate > 28000 && rate < 36000, `rate ${rate}`);

  await viewer.page.getByRole("button", { name: T.more, exact: true }).click();
  await viewer.page.getByRole("menuitem", { name: T.title }).click();
  const box = viewer.page.getByRole("dialog", { name: T.title });
  await box.getByRole("button", { name: T.larger }).click();
  await box.getByRole("button", { name: T.top }).click();
  if (shots) await viewer.page.screenshot({ path: `${shots}/captions-settings-${lang}.png` });
  await viewer.page.getByRole("button", { name: T.more, exact: true }).click();
  await viewer.page.getByRole("menuitem", { name: T.title }).click();
  await box.waitFor({ state: "hidden" });
  await bar.waitFor({ timeout: 30000 });
  if (shots) await viewer.page.screenshot({ path: `${shots}/captions-top-${lang}.png` });

  await speaker.page.getByRole("button", { name: "Turn off microphone" }).click();
  await sleep(1000);
  let n = speaker.speech.frames;
  await sleep(2000);
  assert.equal(speaker.speech.frames, n, "speech sent with the microphone off");
  await speaker.page.getByRole("button", { name: "Turn on microphone" }).click();
  await sleep(2000);
  assert.ok(speaker.speech.frames > n, "speech didn't come back with the microphone");
  await viewer.page.getByRole("button", { name: T.off }).click();
  await speaker.page.getByText("Captions on", { exact: true }).waitFor({ state: "hidden" });
  await sleep(1000);
  n = speaker.speech.frames;
  await sleep(2000);
  assert.equal(speaker.speech.frames, n, "speech sent after captions were turned off");
  say("off: no more speech is sent");
  await speaker.page.getByRole("button", { name: "Leave", exact: true }).click();
  await speaker.page.getByText("You left the meeting").waitFor({ timeout: 5000 });
  await viewer.page.getByText("Omar").first().waitFor({ state: "detached", timeout: 5000 });
  say("the speaker left, and is gone at once");
  assert.deepEqual(errors, [], "errors in the page");
  assert.deepEqual(refused, [], "requests the server refused");
} catch (e) {
  if (shots) await Promise.all([viewer.page.screenshot({ path: `${shots}/fail-viewer.png` }), speaker.page.screenshot({ path: `${shots}/fail-speaker.png` })]);
  throw e;
} finally {
  await Promise.all([viewer.browser.close(), speaker.browser.close()]);
}
