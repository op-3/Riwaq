import { execFileSync } from "node:child_process";
import { expect, test } from "@playwright/test";
import { env, guest, openAdmin, site, startMeeting } from "./meetings";

// Live captions on an installed server whose models were copied in by hand, as README describes for a server without
// internet: Admin checks them, turns captions on, and what somebody says is read by the others. Needs live captions
// installed, both recommended models in /data/models, and RIWAQ_SPEECH: a WAV of "Mister Quilter is the apostle of…".
test.skip(!process.env.RIWAQ_SPEECH, "RIWAQ_SPEECH is not set");
test.use({
  storageState: env("RIWAQ_SESSION"),
  launchOptions: async ({ launchOptions }, use) => { await use({ ...launchOptions, args: [...launchOptions.args!, `--use-file-for-fake-audio-capture=${process.env.RIWAQ_SPEECH}`] }); },
});
const network = (verb: "connect" | "disconnect") => {
  const docker = (...a: string[]) => execFileSync("docker", ["exec", env("RIWAQ_TEST_SERVER"), "docker", ...a], { encoding: "utf8" });
  const attached = Object.keys(JSON.parse(docker("inspect", "riwaq-meet-captions-1", "--format", "{{json .NetworkSettings.Networks}}")));
  if (verb === "disconnect") for (const n of attached) if (docker("network", "inspect", n, "--format", "{{.Internal}}").trim() === "false") { docker("network", "disconnect", n, "riwaq-meet-captions-1"); cut.push(n); }
  if (verb === "connect") for (const n of cut.splice(0)) docker("network", "connect", n, "riwaq-meet-captions-1");
};
const cut: string[] = [];
test.afterEach(() => network("connect"));

test("captions work with models that were copied in without internet", async ({ page, browser }) => {
  await openAdmin(page);
  network("disconnect");
  await page.goto(`${site}/admin/meet/captions`);
  for (const name of ["Audar ASR V1 Flash", "Whisper small"]) {
    const row = page.getByRole("listitem").filter({ hasText: name });
    await expect(row.getByText("Not checked", { exact: true })).toBeVisible();
    await row.getByRole("button", { name: "Add", exact: true }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Accept and add" }).click();
    await expect(row.getByText("Ready", { exact: true })).toBeVisible({ timeout: 120_000 });
  }
  await page.getByLabel(/^Model for \W*English/).selectOption({ label: "Whisper small" });
  await page.getByLabel(/^Model for \W*Arabic/).selectOption({ label: "Audar ASR V1 Flash" });
  await page.getByRole("switch", { name: "Live captions" }).click();
  await expect(page.getByText("Captions are available in meetings.")).toBeVisible({ timeout: 180_000 });
  await page.screenshot({ path: `${env("RIWAQ_SESSION")}-captions-admin.png`, fullPage: true });

  const code = await startMeeting(page);
  const omar = await guest(browser, page, code, "Omar");
  await page.getByRole("button", { name: "Turn on captions" }).click();
  await expect(omar.getByText("Captions on").first()).toBeVisible();
  await page.getByRole("button", { name: "More", exact: true }).click();
  await page.getByRole("menuitem", { name: "Captions" }).click();
  await page.getByLabel("Language people speak").selectOption({ label: "English" }); // the host chooses it for everyone
  await page.keyboard.press("Escape"); // captions show again when their settings close
  await expect(page.getByText(/apostle of the middle classes/i).first()).toBeVisible({ timeout: 60_000 });
  await page.screenshot({ path: `${env("RIWAQ_SESSION")}-captions-meeting.png` });
});
