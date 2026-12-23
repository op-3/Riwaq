// Runs one participant: opens the harness page in a browser with fake devices and writes what the page records,
// once a second, as JSON lines.
//   node agent.mjs <url> <seconds> <out.jsonl> [chromium|firefox]
import { chromium, firefox } from "playwright-core";
import { appendFileSync, writeFileSync } from "node:fs";

const [url, seconds, out, which = "chromium"] = process.argv.slice(2);
const video = process.env.FAKE_VIDEO;
// The test server is plain HTTP on a test address; cameras need a secure context, so that origin is treated as one.
const origin = new URL(url).origin;
const browser = which === "firefox"
  ? await firefox.launch({ firefoxUserPrefs: { "media.navigator.streams.fake": true, "media.navigator.permission.disabled": true,
      "media.devices.insecure.enabled": true, "media.getusermedia.insecure.enabled": true } })
  // The full Chromium build (its new headless mode): the separate headless shell ignores the secure-origin flag.
  : await chromium.launch({ channel: "chromium", args: ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--enable-features=RunVideoCaptureServiceInBrowserProcess", "--autoplay-policy=no-user-gesture-required",
      `--unsafely-treat-insecure-origin-as-secure=${origin}`, ...(video ? [`--use-file-for-fake-video-capture=${video}`] : [])] });
const page = await browser.newPage();
writeFileSync(out, "");
page.on("console", (m) => { if (m.type() === "error") appendFileSync(out, JSON.stringify({ console: m.text() }) + "\n"); });
await page.goto(url);
await page.waitForFunction(() => window.bench || window.benchError, null, { timeout: 30_000 });
const err = await page.evaluate(() => window.benchError);
if (err) { appendFileSync(out, JSON.stringify({ error: err }) + "\n"); process.exit(1); }
const end = Date.now() + Number(seconds) * 1000;
while (Date.now() < end) {
  await new Promise((r) => setTimeout(r, 1000));
  try {
    appendFileSync(out, JSON.stringify(await page.evaluate(() => window.bench.take())) + "\n");
  } catch (e) {
    appendFileSync(out, JSON.stringify({ error: String(e) }) + "\n");
  }
}
await page.evaluate(() => window.bench.leave()).catch(() => {});
await new Promise((r) => setTimeout(r, 500));
await browser.close();
