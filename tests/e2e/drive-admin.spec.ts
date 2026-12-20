import { expect, test, type Page } from "@playwright/test";
import { call, owner, signIn, sound, watchErrors } from "./helpers";

// Admin's Drive pages: the rules Admin keeps and Drive follows, Drive's figures from its private listener, and
// Drive's events in the organization's audit log.
const admin = "http://localhost:5181/admin/";
const drive = "http://localhost:5183/drive/";
const run = Date.now().toString(36);

type Policy = Record<string, unknown>;
let before: Policy | null = null;

async function ownerId(page: Page) {
  return (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!.id;
}

// The rules as they were, and the owner without Drive, for the tests that come after.
test.afterEach(async ({ page }) => {
  await page.goto(`${admin}apps`);
  if (before) {
    const { outsideLinks, linkDays, linkPassword, linkDownload, maxFileBytes, blockedExtensions, trashDays, versionsKept, versionDays, scan } = before;
    await call(page, "PUT", "/drive/policy", { outsideLinks, linkDays, linkPassword, linkDownload, maxFileBytes, blockedExtensions, trashDays, versionsKept, versionDays, scan });
  }
  await call(page, "DELETE", `/apps/drive/people/${await ownerId(page)}`).catch(() => undefined);
});

test("Drive's rules are set in Admin and followed by Drive; Admin sees Drive's figures and events, never contents", async ({ page }) => {
  test.setTimeout(240_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  before = await call<Policy>(page, "GET", "/drive/policy");
  await call(page, "PUT", `/apps/drive/people/${await ownerId(page)}`, { allow: true, until: null });

  // Sharing: links for anyone, each with a password, and no downloads by link.
  await page.goto(`${admin}drive/sharing`);
  await expect(page.getByRole("heading", { level: 1, name: "Riwaq Drive" })).toBeVisible();
  await page.getByRole("radio", { name: /Anyone with the link/ }).check();
  const expire = page.getByRole("switch", { name: "Must expire" });
  if ((await expire.getAttribute("aria-checked")) !== "true") await expire.click();
  const password = page.getByRole("switch", { name: "Must have a password" });
  if ((await password.getAttribute("aria-checked")) !== "true") await password.click();
  const download = page.getByRole("switch", { name: "Allow download" });
  if ((await download.getAttribute("aria-checked")) === "true") await download.click();
  await sound(page, "admin-drive-sharing-en");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved")).toBeVisible();

  // Files: a blocked type, and the retention.
  await page.goto(`${admin}drive/files`);
  await page.getByLabel("File type, such as exe").fill(".SH");
  await page.getByRole("button", { name: "Add" }).click();
  await expect(page.getByText(".sh", { exact: true })).toBeVisible();
  await page.getByLabel("Delete for good after").selectOption("60");
  await sound(page, "admin-drive-files-en");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved")).toBeVisible();
  const saved = await call<Policy>(page, "GET", "/drive/policy");
  expect(saved).toMatchObject({ outsideLinks: true, linkPassword: true, linkDownload: false, trashDays: 60 });
  expect(saved.blockedExtensions).toContain("sh");

  // Drive follows once it has read the directory: a link for anyone needs a password, and gives no download.
  const name = `policy-${run}.txt`;
  await expect(async () => {
    await page.goto(`${drive}my-drive`);
    await expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 30_000 });
  await page.locator("input[type=file]:not([webkitdirectory])").setInputFiles([{ name, mimeType: "text/plain", buffer: Buffer.from("the policy\n") }]);
  const item = page.getByRole("grid", { name: "Files and folders" }).locator("[data-item]", { hasText: name }).first();
  await expect(item).toBeVisible({ timeout: 30_000 });
  await expect(async () => {
    await page.reload();
    await item.click({ button: "right", timeout: 3_000 });
    await page.getByRole("menuitem", { name: "Share" }).click();
    await page.getByRole("button", { name: "Make a link" }).click();
    await expect(page.getByRole("dialog", { name: "Link settings" }).getByRole("radio", { name: /Anyone with the link/ })).toBeEnabled({ timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  const settings = page.getByRole("dialog", { name: "Link settings" });
  await settings.getByRole("radio", { name: /Anyone with the link/ }).check();
  await expect(settings.getByRole("switch", { name: "Allow download" })).toBeDisabled();
  await expect(settings.getByText(/does not allow downloading by link/)).toBeVisible();
  await expect(settings.getByText(/asks for a password on links for people outside/)).toBeVisible();
  // Links must end within the rules' days.
  await settings.getByLabel("Link ends on").fill(new Date(Date.now() + 7 * 86_400_000).toISOString().slice(0, 10));
  await settings.getByLabel("Password", { exact: true }).fill("a long enough password");
  await settings.getByRole("button", { name: "Save" }).click();
  const outside = page.getByRole("dialog", { name: "Share with people outside?" });
  await expect(outside.getByText("They also need the password.")).toBeVisible();
  await outside.getByRole("button", { name: "Make the link" }).click();
  await expect(page.getByRole("dialog", { name: /^Share / }).getByText("Anyone with the link")).toBeVisible();

  // Admin's figures come from Drive: the file is counted, the store answers, and the owner is listed.
  await page.goto(`${admin}drive`);
  await expect(page.getByRole("region", { name: "By type" })).toBeVisible();
  await expect(page.getByText("Not measured").first()).toBeVisible();
  await sound(page, "admin-drive-overview-en");
  await page.goto(`${admin}drive/storage`);
  await expect(page.getByText("In use")).toBeVisible();
  await sound(page, "admin-drive-storage-en");
  await page.goto(`${admin}drive/quotas`);
  await expect(page.getByRole("table").getByText(/^Noura/).first()).toBeVisible();
  await sound(page, "admin-drive-quotas-en");
  await page.goto(`${admin}drive/shared`);
  await expect(page.getByText("You see names and sizes, not contents")).toBeVisible();
  await sound(page, "admin-drive-shared-en");

  // The link reaches the organization's audit log, as Drive's event, with the file's name.
  await expect(async () => {
    await page.goto(`${admin}drive/activity?search=${encodeURIComponent(name)}`);
    await expect(page.getByRole("button", { name: new RegExp(`Set a link.*${name}`) })).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await sound(page, "admin-drive-activity-en");
  // Admin's own change of the rules is there too, under Drive.
  await page.goto(`${admin}drive/activity?action=drive.policy`);
  await expect(page.getByRole("button", { name: /Changed Drive's rules/ }).first()).toBeVisible();
  expect(errors).toEqual([]);
});

// The EICAR test file, which every scanner reports and which harms nothing. Put together here so that this source
// file is not itself reported by a scanner on the machine running the tests.
const eicar = ["X5O!P%@AP[4\\PZX54(P^)7CC)7}$", "EICAR-STANDARD-ANTIVIRUS", "-TEST-FILE!$H+H*"].join("");

test("With malware scanning required, a new file opens once found clean and malware is quarantined (real ClamAV)", async ({ page }) => {
  test.setTimeout(300_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  before = await call<Policy>(page, "GET", "/drive/policy");
  await call(page, "PUT", `/apps/drive/people/${await ownerId(page)}`, { allow: true, until: null });

  // Turned on in Admin. The development stack has no Agent, so Admin says it could not ask for the scanner; the
  // rule is saved all the same (scripts/dev.sh runs ClamAV itself with RIWAQ_DEV_SCANNER=1).
  await page.goto(`${admin}drive/files`);
  await page.getByRole("switch", { name: "Check every new file" }).click();
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText(/^Saved, but the Agent could not be asked to change the scanner/)).toBeVisible();
  expect(await call<Policy>(page, "GET", "/drive/policy")).toMatchObject({ scan: "required" });
  await expect(async () => {
    const r = await call<{ scan: { required: boolean; reachable: boolean } }>(page, "GET", "/drive/report");
    expect(r.scan).toMatchObject({ required: true, reachable: true });
  }).toPass({ timeout: 60_000 });

  const clean = `clean-${run}.txt`, bad = `invoice-${run}.txt`;
  await expect(async () => {
    await page.goto(`${drive}my-drive`);
    await expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 30_000 });
  await page.locator("input[type=file]:not([webkitdirectory])").setInputFiles([
    { name: clean, mimeType: "text/plain", buffer: Buffer.from("nothing wrong here\n") },
    { name: bad, mimeType: "text/plain", buffer: Buffer.from(eicar) },
  ]);
  const grid = page.getByRole("grid", { name: "Files and folders" });
  const row = (name: string) => grid.locator("[data-item]", { hasText: name }).first();
  await expect(row(bad)).toBeVisible({ timeout: 30_000 });

  // The scanner's verdicts: the clean file loses its mark, the other is quarantined.
  await expect(async () => {
    await page.reload();
    await expect(row(bad).getByText("Malware found")).toBeVisible({ timeout: 2_000 });
    await expect(row(clean).getByText("Being checked")).toHaveCount(0);
  }).toPass({ timeout: 90_000 });
  await sound(page, "drive-malware-list-en");
  // Not even its owner can open it.
  await row(bad).dblclick();
  const preview = page.getByRole("dialog", { name: bad });
  await expect(preview.getByRole("heading", { name: "Malware found" })).toBeVisible();
  await expect(preview.getByText(/found to contain malware/)).toBeVisible();
  await expect(preview.getByRole("button", { name: "Download" })).toBeDisabled();
  await sound(page, "drive-malware-preview-en");
  await page.keyboard.press("Escape");
  const refused = await page.request.get(`${drive}api/v1/items/${await row(bad).getAttribute("data-item")}/content`);
  expect(refused.status()).toBe(423);
  expect((await refused.json()).code).toBe("quarantined");

  // Admin: the scanner and its signatures, the counts, and the file by name only; and the audit event.
  await page.goto(`${admin}drive/files`);
  await expect(page.getByText("Answering")).toBeVisible();
  await expect(page.getByText(/^ClamAV 1\.5\.5\//)).toBeVisible();
  const locked = page.getByRole("region", { name: "Locked files" });
  await expect(locked.getByRole("row", { name: new RegExp(bad) }).getByText("Eicar-Test-Signature")).toBeVisible();
  await sound(page, "admin-drive-scan-en");
  await expect(async () => {
    await page.goto(`${admin}drive/activity?search=${encodeURIComponent(bad)}`);
    await expect(page.getByRole("button", { name: /Malware was found in a file/ })).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  expect(errors).toEqual([]);
});
