// The meeting room as people use it: layouts, pin and spotlight, a shared screen, connection details, sound only,
// backgrounds and shortcuts, on a desktop and on a phone, in both languages. Seven people, through a media server.
// Run by apps/meet/backend/internal/api/browser_test.go, which says how. SHOTS=folder keeps pictures of each state.
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { chromium } from "playwright-core";

const [url, code, ...users] = process.argv.slice(2);
const shots = process.env.SHOTS;
if (shots) mkdirSync(shots, { recursive: true });
const args = ["--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", "--enable-features=RunVideoCaptureServiceInBrowserProcess", "--allow-loopback-in-peer-connection", "--disable-features=WebRtcHideLocalIpsWithMdns"];
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || undefined, args });
const errors = [];
const HUES = [260, 330, 210, 30, 150, 90, 0];
const DESKTOP = { width: 1440, height: 900 }, PHONE = { width: 390, height: 844 };

async function person(i, viewport, lang = "en") {
  const context = await browser.newContext({ viewport, hasTouch: viewport === PHONE, extraHTTPHeaders: { "X-Test-User": users[i] }, locale: lang === "ar" ? "ar-OM" : "en-GB" });
  await context.addCookies([{ name: "riwaq_lang", value: lang, url }]);
  const page = await context.newPage();
  await page.addInitScript(([hue, lang]) => {
    localStorage.setItem("riwaq.lang", lang);
    const picture = (w, h, draw) => {
      const c = Object.assign(document.createElement("canvas"), { width: w, height: h }), g = c.getContext("2d");
      let n = 0;
      const f = () => draw(g, n++);
      f();
      setInterval(f, 66);
      return c.captureStream(15);
    };
    navigator.mediaDevices.getUserMedia = async (c) => {
      if (c.audio) return new AudioContext().createMediaStreamDestination().stream;
      return picture(1280, 720, (g, n) => { g.fillStyle = `hsl(${hue} 45% 78%)`; g.fillRect(0, 0, 1280, 720); g.fillStyle = `hsl(${hue} 40% 40%)`; g.beginPath(); g.arc(640, 300, 120, 0, 7); g.fill(); g.fillRect(430, 440 + (n % 20), 420, 300); });
    };
    navigator.mediaDevices.getDisplayMedia = async (c) => { globalThis.asked = c; return picture(1920, 1080, (g, n) => { g.fillStyle = "#fff"; g.fillRect(0, 0, 1920, 1080); g.fillStyle = "#5746a6"; for (let i = 0; i < 6; i++) g.fillRect(200 + i * 270, 300 + i * 60, 180, 640 - i * 60); g.fillRect(200, 180, 400 + (n % 60), 30); }); };
    const Real = RTCPeerConnection;
    globalThis.pcs = [];
    globalThis.RTCPeerConnection = class extends Real { constructor(...a) { super(...a); globalThis.pcs.push(this); } };
  }, [HUES[i % 7], lang]);
  page.on("pageerror", (e) => errors.push(`${i}: ${e.message}`));
  page.on("console", (m) => { if (/Content Security Policy/.test(m.text())) errors.push(`${i}: ${m.text()}`); });
  await page.goto(`${url}/${code}`);
  return page;
}

const shot = async (page, name) => {
  // No picture covers another or the buttons, except one's own, small in a corner. A phone's list scrolls under them.
  if (!name.includes("phone")) assert.equal(await page.evaluate(() => {
    const boxes = [...document.querySelectorAll("[data-tile], footer")].filter((e) => !e.parentElement.classList.contains("absolute")).map((e) => {
      const b = e.getBoundingClientRect(), list = e.parentElement.getBoundingClientRect(); // what a list has scrolled away isn't seen
      return { left: b.left, right: b.right, top: Math.max(b.top, list.top), bottom: Math.min(b.bottom, list.bottom) };
    });
    return boxes.flatMap((a, i) => boxes.slice(i + 1).filter((b) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 2 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 2)).length;
  }), 0, `${name}: pictures overlap`);
  const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
  assert.ok(wide <= 0, `${name}: the page is ${wide}px too wide`);
  if (shots) { await page.waitForTimeout(400); await page.screenshot({ path: `${shots}/${name}.png` }); }
};
const playing = (page, n, what) => page.waitForFunction((n) => [...document.querySelectorAll("[data-tile]:not([data-tile=self]) video")].filter((v) => v.currentTime > 0 && v.videoWidth).length === n, n, { timeout: 25_000 })
  .catch(async () => assert.fail(`${what}: expected ${n} videos playing, got ${JSON.stringify(await page.evaluate(() => [...document.querySelectorAll("[data-tile]")].map((t) => [t.dataset.tile.slice(-4), t.querySelector("video")?.currentTime, t.querySelector("video")?.videoWidth])))}`));
const button = (page, name) => page.getByRole("button", { name, exact: true });
const more = async (page, name) => { await button(page, "More").click(); await page.getByRole("menuitem", { name }).click(); };
const videoIn = (page) => page.evaluate(async () => {
  let n = 0;
  for (const pc of globalThis.pcs) if (pc.connectionState === "connected") (await pc.getStats()).forEach((s) => { if (s.type === "inbound-rtp" && s.kind === "video") n += s.bytesReceived; });
  return n;
});

try {
  const host = await person(0, DESKTOP);
  // Before joining: a drawing behind the person, made on the device under the page's own policy.
  await host.waitForFunction(() => document.querySelector("video")?.videoWidth === 1280);
  await button(host, "Background").click();
  await button(host, "Sand").click();
  await host.waitForFunction(() => {
    const v = document.querySelector("dialog video");
    if (!v?.videoWidth || !(v.currentTime > 0)) return false;
    const c = Object.assign(document.createElement("canvas"), { width: 1, height: 1 }), g = c.getContext("2d");
    g.drawImage(v, 4, 4, 20, 20, 0, 0, 1, 1);
    const [r, , b] = g.getImageData(0, 0, 1, 1).data;
    return r > b + 8; // the drawing's sand, not the camera's violet
  }, null, { timeout: 40_000 });
  await shot(host, "prejoin-background");
  await button(host, "No change").click();
  await button(host, "Done").click();
  await host.waitForFunction(() => { const v = document.querySelector("video"); return v?.videoWidth === 1280 && v.currentTime > 0; });
  await shot(host, "prejoin");
  await button(host, "Join now").click();

  // Two people: the other large, oneself in the corner, on a desktop and on a phone.
  const phone = await person(1, PHONE);
  await shot(phone, "phone-prejoin");
  await button(phone, "Join now").click();
  await playing(host, 1, "two people");
  await playing(phone, 1, "two people, phone");
  const inset = await host.evaluate(() => { const a = document.querySelector("[data-tile=self]").getBoundingClientRect(), b = document.querySelector("[data-tile]:not([data-tile=self])").getBoundingClientRect(); return a.width < b.width / 3 && a.right <= b.right && a.bottom <= b.bottom && a.left > (b.left + b.right) / 2; });
  assert.ok(inset, "one's own picture is small in the corner");
  await shot(host, "two");
  await shot(phone, "phone-two");

  const others = [];
  for (let i = 2; i < users.length; i++) { const p = await person(i, { width: 1000, height: 640 }, i === 2 ? "ar" : "en"); await p.locator("form button[type=submit]").click(); others.push(p); }
  const all = users.length - 1;
  await playing(host, all, "grid");
  await playing(phone, all, "grid, phone");
  await shot(host, "grid");
  await shot(phone, "phone-grid");
  await others[0].setViewportSize(DESKTOP);
  await playing(others[0], all, "grid, Arabic");
  await shot(others[0], "ar-grid");

  // The person speaking large, and the rest below.
  await more(host, "Layout");
  await shot(host, "layout");
  await host.getByRole("radio", { name: /Speaker/ }).check();
  await button(host, "Close").click();
  await playing(host, all, "speaker");
  await shot(host, "speaker");
  await more(host, "Layout");
  await host.getByRole("radio", { name: /Grid/ }).check();
  await button(host, "Close").click();

  // Pinned for oneself; the other pages stay as they are. A spotlight reaches everyone.
  const third = host.locator("[data-tile]:not([data-tile=self])").nth(2);
  await third.hover();
  await third.getByRole("button", { name: /^Pin / }).click();
  await host.getByText(/pinned for you only/).waitFor();
  await playing(host, all, "pinned");
  await shot(host, "pinned");
  assert.equal(await phone.getByText(/pinned for you only/).count(), 0);
  await host.getByRole("button", { name: /^Unpin/ }).click();
  await button(host, "People").click();
  await shot(host, "people");
  await host.getByRole("button", { name: /^Actions for/ }).nth(2).click();
  await host.getByRole("menuitem", { name: "Spotlight for everyone" }).click();
  await phone.getByText(/in the spotlight for everyone/).waitFor();
  // Only the one person shown is received now, which spares everyone's connection.
  await playing(phone, 1, "spotlight");
  await shot(host, "spotlight");
  await shot(phone, "phone-spotlight");
  await host.getByRole("button", { name: /^Actions for/ }).nth(2).click();
  await host.getByRole("menuitem", { name: "End the spotlight" }).click();
  await playing(phone, all, "after the spotlight");

  // A shared screen, within the organization's limits.
  await button(others[1], "Share screen").click();
  const asked = await others[1].evaluate(() => globalThis.asked.video);
  assert.ok(asked.height.max <= 1080 && asked.frameRate.max <= 30, JSON.stringify(asked));
  for (const p of [host, phone]) await p.waitForFunction(() => { const v = document.querySelector("[data-pip=screen] video"); return v?.videoWidth >= 1280 && v.currentTime > 0; }, null, { timeout: 15_000 });
  await shot(host, "presentation");
  await shot(phone, "phone-presentation");
  await phone.setViewportSize({ width: 844, height: 390 });
  await shot(phone, "phone-presentation-turned");
  await phone.setViewportSize(PHONE);
  await button(host, "Show the shared screen in full").click();
  await button(host, "Exit full screen").waitFor();
  await shot(host, "presentation-full");
  await button(host, "Exit full screen").click();
  await button(others[1], "Stop sharing").click();
  await playing(host, all, "after sharing");

  // What the connection really does, and sound only: no video arrives any more, and it comes back.
  await more(host, "Connection details");
  await host.getByText("Through your organization's server").waitFor();
  await host.getByText("Receiving video").waitFor({ timeout: 15_000 });
  await shot(host, "connection");
  await button(host, "Audio only").click();
  await playing(host, 0, "audio only");
  await host.waitForTimeout(2500);
  const before = await videoIn(host);
  await host.waitForTimeout(3000);
  const got = (await videoIn(host)) - before;
  assert.ok(got < 20_000, `sound only, yet ${got} bytes of video came in`);
  await shot(host, "audio-only");
  await playing(phone, all, "the others keep their video");
  await button(host, "Automatic").click();
  await playing(host, all, "video again");
  await host.locator("aside").getByRole("button", { name: "People" }).click();
  await shot(host, "connection-people");

  // Shortcuts, by the key's place on the board.
  await host.keyboard.press("Control+KeyD");
  await button(host, "Turn on microphone").waitFor();
  await host.keyboard.press("Control+Alt+KeyC");
  await host.getByRole("textbox", { name: "Message everyone" }).fill("What? A question");
  assert.equal(await host.getByRole("dialog").count(), 0, "typing a question mark opens nothing");
  await host.keyboard.press("Enter");
  await host.keyboard.press("Tab");
  await host.locator("body").press("Shift+?");
  await host.getByRole("heading", { name: "Keyboard shortcuts" }).waitFor();
  await shot(host, "shortcuts");
  await button(host.getByRole("dialog"), "Close").first().click();

  // The phone's sheets.
  await button(phone, "More").click();
  await shot(phone, "phone-more");
  for (const [name, file, see] of [[/^People/, "people", /People \(/], [/^Chat/, "chat", "What? A question"], ["Connection details", "connection", "Connection type"], ["Layout", "layout", "Tiles on screen"], ["Meeting information", "info", "Code"]]) {
    await phone.getByRole("dialog").getByRole("button", { name }).click();
    await phone.getByRole("dialog").getByText(see).first().waitFor();
    await shot(phone, `phone-${file}`);
    await phone.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
    await button(phone, "More").click();
  }
  await phone.getByRole("dialog").getByRole("button", { name: "Reactions" }).click();
  await button(phone, "Clap").click();
  await shot(phone, "phone-reactions");
  await button(phone, "Raise hand").click();
  await button(phone, "Lower hand").waitFor();
  // Made a co-host during the meeting: their controls appear without joining again.
  await host.locator("footer").getByRole("button", { name: "People" }).click();
  await host.getByRole("button", { name: /^Actions for\W*Omar/ }).click();
  await host.getByRole("menuitem", { name: "Make co-host" }).click();
  await button(phone, "More").click();
  await phone.getByRole("dialog").getByRole("button", { name: "Host controls" }).click();
  await phone.getByRole("dialog").getByText("Lock meeting").waitFor();
  await shot(phone, "phone-host");
  await phone.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
  await host.locator("aside").getByRole("button", { name: "Close" }).click();
  await host.setViewportSize(PHONE);
  await button(host, "Leave").click();
  await host.getByText("Leave the meeting?").waitFor();
  await shot(host, "phone-leave");
  await others[0].setViewportSize(PHONE);
  await others[0].getByRole("button", { name: "المزيد" }).click();
  await shot(others[0], "ar-phone-more");
  await host.getByRole("button", { name: "End for everyone" }).click();
  await phone.getByText(/ended/i).first().waitFor();
  assert.deepEqual(errors, [], "errors in the pages");
  console.log("the room works on a desktop and a phone");
} catch (e) {
  if (shots) for (const [i, c] of browser.contexts().entries()) for (const p of c.pages()) await p.screenshot({ path: `${shots}/failed-${i}.png` }).catch(() => {});
  console.error(errors.join("\n"));
  throw e;
} finally {
  await browser.close();
}
