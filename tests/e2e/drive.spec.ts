import { createHash, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { crc32 } from "node:zlib";
import { expect, test, type Page } from "@playwright/test";
import { call, newPerson, owner, signIn, sound, watchErrors } from "./helpers";

// Drive runs beside Admin in development (scripts/dev.sh), its pages on their own Vite server under /drive/.
const drive = "http://localhost:5183/drive/";
const run = Date.now().toString(36);
// Inserted names are isolated with invisible direction marks, as in every message.
const iso = (s: string) => `\u2068?${s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\u2069?`;

/** Drive reads Admin's directory every few seconds: a change in access shows after a reload or two. */
async function until(page: Page, path: string, check: () => Promise<unknown>) {
  await expect(async () => {
    await page.goto(new URL(path, drive).href);
    await check();
  }).toPass({ timeout: 30_000, intervals: [1_000, 2_000] });
}

// Each test gives the owner Drive and takes that decision back afterwards, so that the other tests find the owner
// without any app (Portal's "No apps yet").
test.afterEach(async ({ page }) => {
  await page.goto("http://localhost:5181/admin/apps");
  const me = (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!;
  await call(page, "DELETE", `/apps/drive/people/${me.id}`).catch(() => undefined);
});

const card = (page: Page, name: string) => page.getByRole("grid", { name: "Files and folders" }).locator(`[data-item]`, { hasText: name }).first();

test("A person keeps files in Drive: folders, uploads in parts, versions, moves, trash and downloads", async ({ page }) => {
  test.setTimeout(300_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  const me = (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!;
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: true, until: null });

  // The sign-in session from Admin carries over: Drive opens without the form.
  await until(page, "", () => expect(page.getByRole("heading", { level: 1, name: /^Hello, / })).toBeVisible({ timeout: 2_000 }));
  await sound(page, "drive-home-en");

  // A folder of this run's own, made from the New menu, then opened.
  const top = `E2E ${run}`;
  await page.goto(`${drive}my-drive`);
  await page.getByRole("button", { name: "New", exact: true }).click();
  await page.getByRole("menuitem", { name: "New folder" }).click();
  const dialog = page.getByRole("dialog", { name: "New folder" });
  await dialog.getByLabel("Name").fill(top);
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(page.getByText("Folder created")).toBeVisible();
  // The same name again is refused, and a free one is offered.
  await page.getByRole("button", { name: "New", exact: true }).click();
  await page.getByRole("menuitem", { name: "New folder" }).click();
  await dialog.getByLabel("Name").fill(top.toLowerCase());
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog.getByText("Something with this name is already here.")).toBeVisible();
  await expect(dialog.getByRole("button", { name: new RegExp(`^Use “${iso(`${top.toLowerCase()} (2)`)}”$`) })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await card(page, top).dblclick();
  await expect(page.getByRole("heading", { level: 1, name: top })).toBeVisible();
  await expect(page.getByRole("heading", { name: "This folder is empty" })).toBeVisible();
  await sound(page, "drive-empty-folder-en");

  // Uploads: a small file, and one of 20 MiB that goes up in three parts, each checked by its SHA-256.
  const big = randomBytes(20 * 1024 * 1024 + 123);
  await page.locator('input[type=file]:not([webkitdirectory])').setInputFiles([
    { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("first version\n") },
    { name: "تقرير الربع.bin", mimeType: "application/octet-stream", buffer: big },
  ]);
  const panel = page.getByRole("region", { name: "Uploads" });
  await expect(panel.getByRole("heading", { name: "2 items uploaded" })).toBeVisible({ timeout: 120_000 });
  await expect(card(page, "notes.txt")).toBeVisible();
  await expect(card(page, "تقرير الربع.bin")).toBeVisible();
  await sound(page, "drive-folder-grid-en");
  // Finished uploads stay listed until the panel is closed.
  await panel.getByRole("button", { name: "Close" }).click();
  await expect(panel).toBeHidden();

  // The same name again asks first; replacing makes a second version of the same file.
  await page.locator('input[type=file]:not([webkitdirectory])').setInputFiles([{ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("second version\n") }]);
  await expect(panel.getByText("A file with this name is already there.")).toBeVisible();
  await panel.getByRole("button", { name: "Replace" }).click();
  await expect(panel.getByRole("heading", { name: "1 item uploaded" })).toBeVisible({ timeout: 60_000 });
  await panel.getByRole("button", { name: "Close" }).click();

  // Details: two versions, the older one still downloadable as it was.
  await card(page, "notes.txt").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Details", exact: true }).click();
  const details = page.getByRole("complementary", { name: "Details" });
  await expect(details.getByRole("heading", { name: "notes.txt" })).toBeVisible();
  await details.getByRole("tab", { name: "Versions" }).click();
  await expect(details.getByText("Version 2")).toBeVisible();
  const [old] = await Promise.all([page.waitForEvent("download"), details.getByRole("link", { name: /Download version 1 of/ }).click()]);
  expect(readFileSync((await old.path())!, "utf8")).toBe("first version\n");
  await details.getByRole("tab", { name: "Activity" }).click();
  await expect(details.getByText(/added a version of/)).toBeVisible();
  await sound(page, "drive-details-en");
  await details.getByRole("button", { name: "Close details" }).click();

  // The large file comes back byte for byte, with its Arabic name.
  await card(page, "تقرير الربع.bin").click({ button: "right" });
  const [got] = await Promise.all([page.waitForEvent("download"), page.getByRole("menuitem", { name: "Download", exact: true }).click()]);
  expect(got.suggestedFilename()).toBe("تقرير الربع.bin");
  expect(createHash("sha256").update(readFileSync((await got.path())!)).digest("hex")).toBe(createHash("sha256").update(big).digest("hex"));

  // Rename from the keyboard.
  await card(page, "notes.txt").click();
  await page.keyboard.press("F2");
  const rename = page.getByRole("dialog", { name: "Rename" });
  // Only the name is selected, not its extension: typing replaces "notes" and keeps ".txt".
  await expect(rename.getByLabel("Name")).toBeFocused();
  await page.keyboard.type("minutes");
  await expect(rename.getByLabel("Name")).toHaveValue("minutes.txt");
  await rename.getByRole("button", { name: "Rename" }).click();
  await expect(card(page, "minutes.txt")).toBeVisible();

  // Move into a new folder, then undo it.
  await page.getByRole("button", { name: "New", exact: true }).click();
  await page.getByRole("menuitem", { name: "New folder" }).click();
  await dialog.getByLabel("Name").fill("Archive");
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(card(page, "Archive")).toBeVisible();
  await card(page, "minutes.txt").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Move", exact: true }).click();
  const picker = page.getByRole("dialog", { name: /^Move/ });
  await picker.getByRole("button", { name: top }).click();
  await picker.getByRole("button", { name: "Archive" }).click();
  await picker.getByRole("button", { name: "Move here" }).click();
  await expect(page.getByText("Moved 1 item")).toBeVisible();
  await expect(card(page, "minutes.txt")).toBeHidden();
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(card(page, "minutes.txt")).toBeVisible();

  // The list view says the same.
  await page.getByRole("button", { name: "List" }).click();
  await expect(page.getByRole("row", { name: /minutes\.txt/ })).toBeVisible();
  await sound(page, "drive-folder-list-en");
  await page.getByRole("button", { name: "Grid" }).click();

  // Search finds it by part of its name.
  await page.goto(`${drive}search?q=${encodeURIComponent("minutes")}`);
  await expect(card(page, "minutes.txt")).toBeVisible();

  // Trash: the folder and all inside it, restored, then deleted for good.
  await page.goto(`${drive}my-drive`);
  await card(page, top).click();
  await page.keyboard.press("Delete");
  await page.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
  await expect(card(page, top)).toBeHidden();
  await page.getByRole("link", { name: "Trash" }).click();
  const row = page.getByRole("row", { name: new RegExp(top) });
  await expect(row).toBeVisible();
  await sound(page, "drive-trash-en");
  await row.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("Restored 1 item")).toBeVisible();
  await page.goto(`${drive}my-drive`);
  await card(page, top).click();
  await page.keyboard.press("Delete");
  await page.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
  await expect(card(page, top)).toBeHidden();
  await page.goto(`${drive}trash`);
  await row.getByRole("checkbox").check();
  await page.getByRole("toolbar").getByRole("button", { name: "Delete for good" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete for good" }).click();
  await expect(page.getByText("Deleted 1 item for good")).toBeVisible();
  await expect(row).toBeHidden();

  await page.goto(`${drive}storage`);
  await expect(page.getByRole("heading", { level: 1, name: "Storage" })).toBeVisible();
  await sound(page, "drive-storage-en");

  // Arabic, the same pages from right to left.
  await page.getByRole("button", { name: "Account" }).click();
  await page.getByRole("menuitem", { name: /^Language/ }).click();
  await expect(page.locator("html")).toHaveAttribute("dir", "rtl");
  await page.goto(drive);
  await expect(page.getByRole("heading", { level: 1, name: /^مرحبًا، / })).toBeVisible();
  await sound(page, "drive-home-ar");
  await page.goto(`${drive}my-drive`);
  await expect(page.getByRole("heading", { level: 1, name: "ملفاتي" })).toBeVisible();
  await sound(page, "drive-my-drive-ar");
  await page.getByRole("button", { name: "الحساب" }).click();
  await page.getByRole("menuitem", { name: /^اللغة/ }).click();

  expect(errors).toEqual([]);
});

test("Drive refuses a person whose access is taken away, on the next request", async ({ page }) => {
  test.setTimeout(120_000);
  await signIn(page, "apps");
  const me = (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!;
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: true, until: null });
  await until(page, "my-drive", () => expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 2_000 }));
  // Admin's API is called from Admin's own pages.
  await page.goto("http://localhost:5181/admin/apps");
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: false, until: null });
  await until(page, "my-drive", () => expect(page.getByRole("heading", { level: 1, name: "You don’t have Drive" })).toBeVisible({ timeout: 2_000 }));
  // The API refuses too, not only the page.
  const status = await page.evaluate(async () => (await fetch("/drive/api/v1/items", { headers: { "X-Riwaq-Request": "1" } })).status);
  expect(status).toBe(403);
});

test("People share files and folders, ask for access, use links, and keep files in a Shared Drive", async ({ page, browser }) => {
  test.setTimeout(420_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  const people = async (email: string) => (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(email)}`)).items.find((p) => p.email === email)!;
  const me = await people(owner.email);
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: true, until: null });
  // Someone else, with Drive too.
  const email = `share-${run}@wahat.example`;
  const other = await newPerson(page, browser, email, `Share${run}`);
  const them = await people(email);
  await call(page, "PUT", `/apps/drive/people/${them.id}`, { allow: true, until: null });
  const theirs = other.page;
  const otherErrors = watchErrors(theirs);
  // Signing up does not sign them in to Drive: Drive sends them to Riwaq's sign-in first.
  await theirs.goto(`${drive}shared`);
  await theirs.locator("#username").fill(email);
  await theirs.locator("#password").fill(other.password);
  await theirs.locator("#kc-login").click();
  await theirs.waitForURL(new RegExp(`^${drive}`));

  // The owner makes a folder with a file in it, and a second folder kept to herself.
  const shared = `Shared ${run}`, kept = `Kept ${run}`;
  await until(page, "my-drive", () => expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 2_000 }));
  for (const name of [shared, kept]) {
    await page.getByRole("button", { name: "New", exact: true }).click();
    await page.getByRole("menuitem", { name: "New folder" }).click();
    await page.getByRole("dialog", { name: "New folder" }).getByLabel("Name").fill(name);
    await page.getByRole("dialog", { name: "New folder" }).getByRole("button", { name: "Create" }).click();
    await expect(card(page, name)).toBeVisible();
  }
  const keptId = await card(page, kept).getAttribute("data-item");
  await card(page, shared).dblclick();
  await expect(page.getByRole("heading", { level: 1, name: shared })).toBeVisible();
  await page.locator('input[type=file]:not([webkitdirectory])').setInputFiles([{ name: "plan.txt", mimeType: "text/plain", buffer: Buffer.from("the plan\n") }]);
  await expect(page.getByRole("region", { name: "Uploads" }).getByRole("heading", { name: "1 item uploaded" })).toBeVisible({ timeout: 60_000 });
  await page.getByRole("region", { name: "Uploads" }).getByRole("button", { name: "Close" }).click();

  // Shared with the other person, who can view: found by email in the directory.
  await page.getByRole("link", { name: "My Drive" }).first().click();
  await card(page, shared).click({ button: "right" });
  await page.getByRole("menuitem", { name: "Share" }).click();
  let dialog = page.getByRole("dialog", { name: new RegExp(`^Share .${iso(shared)}.$`) });
  await expect(dialog.getByText("Who has access")).toBeVisible();
  await expect(dialog.getByText("Owner", { exact: true })).toBeVisible();
  await dialog.getByRole("button", { name: "Add people or groups" }).click();
  dialog = page.getByRole("dialog", { name: new RegExp(`^Share .${iso(shared)}.$`) });
  // Their name or, until the directory has it, their email. Drive lists only people who may use Drive, as it last read the directory: their access arrives within seconds.
  await expect(async () => {
    await dialog.getByRole("textbox", { name: "Add people or groups" }).fill("");
    await dialog.getByRole("textbox", { name: "Add people or groups" }).fill(email);
    await dialog.getByRole("button", { name: new RegExp(email.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")) }).click({ timeout: 1_500 });
  }).toPass({ timeout: 30_000 });
  await dialog.getByLabel("They can").selectOption("viewer");
  await sound(page, "drive-share-add-en");
  await dialog.getByRole("button", { name: "Share", exact: true }).click();
  await expect(page.getByText(/^Shared with /)).toBeVisible();
  await expect(dialog.getByText(email).first()).toBeVisible();
  await sound(page, "drive-share-dialog-en");
  await dialog.getByRole("button", { name: "Done" }).click();

  // They find it under Shared with me, open the file, and can't change it.
  await until(theirs, "shared", () => expect(card(theirs, shared)).toBeVisible({ timeout: 2_000 }));
  await sound(theirs, "drive-shared-with-me-en");
  await card(theirs, shared).dblclick();
  await expect(theirs.getByRole("heading", { level: 1, name: shared })).toBeVisible();
  // The path starts at what was shared: the owner's My Drive is not named.
  await expect(theirs.getByRole("navigation", { name: "Where this folder is" }).getByRole("link", { name: "Shared with me" })).toBeVisible();
  await expect(card(theirs, "plan.txt")).toBeVisible();
  const [got] = await Promise.all([theirs.waitForEvent("download"), (async () => { await card(theirs, "plan.txt").click({ button: "right" }); await theirs.getByRole("menuitem", { name: "Download", exact: true }).click(); })()]);
  expect(readFileSync((await got.path())!, "utf8")).toBe("the plan\n");
  await card(theirs, "plan.txt").click({ button: "right" });
  await expect(theirs.getByRole("menuitem", { name: "Rename" })).toHaveCount(0);
  await expect(theirs.getByRole("menuitem", { name: "Who has access" })).toBeVisible();
  await theirs.keyboard.press("Escape");

  // The folder kept to herself looks like nothing at all; they ask for access with a message.
  await theirs.goto(`${drive}folders/${keptId}`);
  await expect(theirs.getByRole("heading", { name: "You can\u2019t open this" })).toBeVisible();
  await theirs.getByRole("button", { name: "Request access" }).click();
  await theirs.getByRole("dialog", { name: "Request access" }).getByLabel("Message (optional)").fill("For the review, please");
  await theirs.getByRole("dialog", { name: "Request access" }).getByRole("button", { name: "Send request" }).click();
  await expect(theirs.getByRole("heading", { name: "Request sent" })).toBeVisible();
  // The folder answered 404 while it was hidden from them, as it should; only those are dropped.
  expect(otherErrors.every((e) => /status of 404/.test(e))).toBe(true);
  otherErrors.length = 0;

  // The owner sees the request where shared items are, and gives them the role of editor.
  await page.goto(`${drive}shared`);
  const requests = page.getByRole("region", { name: /request for access/ });
  await expect(requests.getByText("For the review, please")).toBeVisible();
  await sound(page, "drive-requests-en");
  await requests.getByLabel(/^Access for /).selectOption("editor");
  await requests.getByRole("button", { name: "Give access" }).click();
  await expect(page.getByText(/ has access now$/)).toBeVisible();
  await theirs.goto(`${drive}folders/${keptId}`);
  await expect(theirs.getByRole("heading", { level: 1, name: kept })).toBeVisible();

  // A link for the organization: they open it after signing in, and download the file.
  await page.goto(`${drive}my-drive`);
  await card(page, shared).dblclick();
  await card(page, "plan.txt").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Share" }).click();
  dialog = page.getByRole("dialog", { name: new RegExp(`^Share .${iso("plan.txt")}.$`) });
  await dialog.getByRole("button", { name: "Make a link" }).click();
  const settings = page.getByRole("dialog", { name: "Link settings" });
  // The organization does not allow links for people outside it: that choice is shown, and can't be taken.
  await expect(settings.getByRole("radio", { name: /Anyone with the link/ })).toBeDisabled();
  await sound(page, "drive-link-settings-en");
  await settings.getByRole("button", { name: "Save" }).click();
  dialog = page.getByRole("dialog", { name: new RegExp(`^Share .${iso("plan.txt")}.$`) });
  await expect(dialog.getByText(/^Anyone at .* with the link$/)).toBeVisible();
  const fileId = (await card(page, "plan.txt").getAttribute("data-item"))!;
  const token = await page.evaluate(async (id) => (await (await fetch(`/drive/api/v1/items/${id}/access`)).json()).link.token as string, fileId);
  await dialog.getByRole("button", { name: "Done" }).click();
  await theirs.goto(`${drive}l/${token}`);
  await expect(theirs.getByRole("heading", { name: "plan.txt" })).toBeVisible();
  await expect(theirs.getByText(/^Shared by \W*Noura/)).toBeVisible();
  await sound(theirs, "drive-link-page-en");
  const [linked] = await Promise.all([theirs.waitForEvent("download"), theirs.getByRole("link", { name: "Download" }).click()]);
  expect(readFileSync((await linked.path())!, "utf8")).toBe("the plan\n");
  // Signed out, the link asks to sign in; an address that is not a link says it doesn't work.
  const stranger = await browser.newContext();
  const out = await stranger.newPage();
  await out.goto(`${drive}l/${token}`);
  await expect(out.locator("#kc-page-title, h1")).toBeVisible();
  expect(out.url()).not.toContain(`/l/${token}`);
  await out.goto(`${drive}l/not-a-link`);
  await expect(out.getByRole("heading", { name: "This link doesn\u2019t work" })).toBeVisible();
  await stranger.close();

  // A Shared Drive: the owner makes it and adds the other person, who adds a file to it.
  await page.goto(`${drive}drives`);
  await page.getByRole("button", { name: "New shared drive" }).first().click();
  const create = page.getByRole("dialog", { name: "New shared drive" });
  const team = `Team ${run}`;
  await create.getByLabel("Name").fill(team);
  await create.getByRole("button", { name: "Create" }).click();
  await expect(page.getByRole("heading", { level: 1, name: team })).toBeVisible();
  await expect(page.getByRole("heading", { name: "This shared drive is empty" })).toBeVisible();
  await page.getByRole("link", { name: "Members" }).click();
  await page.getByRole("button", { name: "Add members" }).click();
  const add = page.getByRole("dialog", { name: new RegExp(`^Add members to ${iso(team)}$`) });
  await add.getByRole("textbox", { name: "Add people or groups" }).fill(email);
  await add.getByRole("button", { name: new RegExp(email.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")) }).click();
  await add.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByRole("table", { name: "Members" }).getByText(email).first()).toBeVisible();
  await sound(page, "drive-members-en");
  await until(theirs, "drives", () => expect(theirs.getByRole("link", { name: new RegExp(team) })).toBeVisible({ timeout: 2_000 }));
  await theirs.getByRole("link", { name: new RegExp(team) }).click();
  await expect(theirs.getByRole("heading", { name: "This shared drive is empty" })).toBeVisible();
  await theirs.locator('input[type=file]:not([webkitdirectory])').setInputFiles([{ name: "minutes.txt", mimeType: "text/plain", buffer: Buffer.from("minutes\n") }]);
  await expect(theirs.getByRole("region", { name: "Uploads" }).getByRole("heading", { name: "1 item uploaded" })).toBeVisible({ timeout: 60_000 });
  await expect(card(theirs, "minutes.txt")).toBeVisible();
  // As a contributor they see no settings and no trash of the drive.
  await expect(theirs.getByRole("link", { name: "Settings" })).toHaveCount(0);

  // The owner sees it in the drive's activity; the drive is deleted only once empty.
  await page.getByRole("link", { name: "Activity" }).click();
  await expect(page.getByText("minutes.txt")).toBeVisible();
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByRole("button", { name: "Delete drive" }).click();
  let del = page.getByRole("dialog", { name: new RegExp(`^Delete ${iso(team)}\\?$`) });
  await del.getByRole("textbox").fill(team);
  await del.getByRole("button", { name: "Delete drive" }).click();
  await expect(del.getByText("This drive is not empty")).toBeVisible();
  await del.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("link", { name: "Files", exact: true }).click();
  await card(page, "minutes.txt").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Move to trash" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
  await page.getByRole("link", { name: "Trash" }).last().click();
  await page.getByRole("button", { name: "Empty trash" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /Empty trash|Delete/ }).last().click();
  await page.getByRole("link", { name: "Settings" }).click();
  await page.getByRole("button", { name: "Delete drive" }).click();
  del = page.getByRole("dialog", { name: new RegExp(`^Delete ${iso(team)}\\?$`) });
  await del.getByRole("textbox").fill(team);
  await del.getByRole("button", { name: "Delete drive" }).click();
  await expect(page.getByText(new RegExp(`^${iso(team)} was deleted$`))).toBeVisible();
  await expect(page).toHaveURL(/\/drives$/);

  expect(errors).toEqual([]);
  expect(otherErrors).toEqual([]);
  await call(page, "DELETE", `/apps/drive/people/${them.id}`).catch(() => undefined);
  await other.context.close();
});

/** A ZIP of stored entries: enough for a Word document made in the test. */
function zip(entries: Record<string, string>) {
  const parts: Buffer[] = [], central: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of Object.entries(entries)) {
    const data = Buffer.from(text), file = Buffer.from(name), crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0); local.writeUInt16LE(20, 4); local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(data.length, 18); local.writeUInt32LE(data.length, 22); local.writeUInt16LE(file.length, 26);
    const head = Buffer.alloc(46);
    head.writeUInt32LE(0x02014b50, 0); head.writeUInt16LE(20, 4); head.writeUInt16LE(20, 6); head.writeUInt32LE(crc, 16);
    head.writeUInt32LE(data.length, 20); head.writeUInt32LE(data.length, 24); head.writeUInt16LE(file.length, 28); head.writeUInt32LE(offset, 42);
    parts.push(local, file, data);
    central.push(head, file);
    offset += 30 + file.length + data.length;
  }
  const dir = Buffer.concat(central), end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0); end.writeUInt16LE(central.length / 2, 8); end.writeUInt16LE(central.length / 2, 10);
  end.writeUInt32LE(dir.length, 12); end.writeUInt32LE(offset, 16);
  return Buffer.concat([...parts, dir, end]);
}

const docx = (text: string) => zip({
  "[Content_Types].xml": '<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>',
  "_rels/.rels": '<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>',
  "word/document.xml": `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>${text}</w:t></w:r></w:p></w:body></w:document>`,
});

// A 2 by 2 PNG.
const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEklEQVR4nGMId18W7r6MAUIBACJCBRFptQMlAAAAAElFTkSuQmCC", "base64");

test("Files are previewed, office documents through the converter, and earlier versions restored", async ({ page }) => {
  test.setTimeout(300_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  const me = (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!;
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: true, until: null });
  await until(page, "my-drive", () => expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 2_000 }));
  const folder = `Previews ${run}`;
  await page.getByRole("button", { name: "New", exact: true }).click();
  await page.getByRole("menuitem", { name: "New folder" }).click();
  await page.getByRole("dialog", { name: "New folder" }).getByLabel("Name").fill(folder);
  await page.getByRole("dialog", { name: "New folder" }).getByRole("button", { name: "Create" }).click();
  await card(page, folder).dblclick();
  await expect(page.getByRole("heading", { level: 1, name: folder })).toBeVisible();
  await page.locator('input[type=file]:not([webkitdirectory])').setInputFiles([
    { name: "a-offer.docx", mimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", buffer: docx("Offer summary") },
    { name: "b-log.txt", mimeType: "text/plain", buffer: Buffer.from("Import started\nسطر عربي\nFinished\n") },
    { name: "c-site.png", mimeType: "image/png", buffer: png },
    { name: "d-invoices.zip", mimeType: "application/zip", buffer: zip({ "a.txt": "a" }) },
  ]);
  const panel = page.getByRole("region", { name: "Uploads" });
  await expect(panel.getByRole("heading", { name: "4 items uploaded" })).toBeVisible({ timeout: 60_000 });
  await panel.getByRole("button", { name: "Close" }).click();

  // The Word document is converted to PDF by the converter, then shown page by page.
  await card(page, "a-offer.docx").dblclick();
  const viewer = page.getByRole("dialog", { name: "a-offer.docx" });
  await expect(viewer.getByText("View only, download to edit")).toBeVisible();
  await expect(viewer.getByText("Page 1 of 1 · View only, download to edit")).toBeVisible({ timeout: 60_000 });
  await expect(viewer.getByRole("img", { name: "Page 1 of 1" })).toBeVisible();
  await viewer.getByRole("button", { name: "Zoom in" }).click();
  await expect(viewer.getByText("125%")).toBeVisible();
  await sound(page, "drive-preview-office-en");
  // The arrows go to the next file: text with its lines numbered.
  await viewer.getByRole("button", { name: "Next file" }).click();
  const text = page.getByRole("dialog", { name: "b-log.txt" });
  await expect(text.getByText("سطر عربي")).toBeVisible();
  await expect(text.getByText("UTF-8")).toBeVisible();
  await sound(page, "drive-preview-text-en");
  await page.keyboard.press("ArrowRight");
  const image = page.getByRole("dialog", { name: "c-site.png" });
  await expect(image.getByRole("img", { name: "c-site.png" })).toBeVisible();
  expect(await image.getByRole("img", { name: "c-site.png" }).evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(2);
  await image.getByRole("button", { name: "Information" }).click();
  await expect(image.getByRole("complementary", { name: "Details" }).getByText("Version")).toBeVisible();
  await page.keyboard.press("ArrowRight");
  const none = page.getByRole("dialog", { name: "d-invoices.zip" });
  await expect(none.getByRole("heading", { name: "No preview for this file type" })).toBeVisible();
  await expect(none.getByRole("button", { name: "Next file" })).toBeDisabled();
  await sound(page, "drive-preview-none-en");
  await page.keyboard.press("Escape");
  await expect(none).toBeHidden();

  // Opened on its own, what a preview shows downloads and never runs in Drive's address.
  const [shown] = await Promise.all([page.waitForEvent("download"), page.evaluate(async (base) => {
    const items = (await (await fetch(`${base}api/v1/search?q=c-site.png`)).json()).items as { id: string }[];
    const a = document.createElement("a"); a.href = `${base}api/v1/items/${items[0]!.id}/show`; document.body.append(a); a.click();
  }, "/drive/")]);
  expect(shown.suggestedFilename()).toBe("c-site.png");

  // A new version from the details, then the first one restored: it becomes version 3, and the preview follows it.
  await card(page, "a-offer.docx").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Details", exact: true }).click();
  const details = page.getByRole("complementary", { name: "Details" });
  await details.getByRole("tab", { name: "Versions" }).click();
  await expect(details.getByText("Kept for 180 days, up to 50 versions.")).toBeVisible();
  await details.locator("input[type=file]").setInputFiles([{ name: "offer v2.docx", mimeType: "application/octet-stream", buffer: docx("Second draft") }]);
  await expect(panel.getByRole("heading", { name: "1 item uploaded" })).toBeVisible({ timeout: 60_000 });
  await panel.getByRole("button", { name: "Close" }).click();
  await expect(details.getByText("Version 2")).toBeVisible({ timeout: 10_000 });
  // The file kept its name and identity.
  await expect(card(page, "a-offer.docx")).toBeVisible();
  await expect(card(page, "offer v2.docx")).toHaveCount(0);
  await details.getByRole("listitem").filter({ hasText: "Version 1" }).getByRole("button", { name: "Restore" }).click();
  const restore = page.getByRole("dialog", { name: "Restore version 1?" });
  await expect(restore.getByText("It becomes version 3. Version 2 stays in the list.")).toBeVisible();
  await sound(page, "drive-restore-version-en");
  await restore.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("Version 1 restored")).toBeVisible();
  await expect(details.getByText("Version 3")).toBeVisible();
  await expect(details.getByText("3 versions", { exact: false })).toBeVisible();
  // Deleting version 2 for good.
  await details.getByRole("button", { name: "Delete version 2" }).click();
  await page.getByRole("dialog", { name: "Delete version 2?" }).getByRole("button", { name: "Delete version" }).click();
  await expect(page.getByText("Version 2 deleted")).toBeVisible();
  await expect(details.getByText("Version 2", { exact: true })).toHaveCount(0);
  await details.getByRole("button", { name: "Close details" }).click();

  // In Arabic on a phone: the next file is on the left.
  await page.getByRole("button", { name: "Account" }).click();
  await page.getByRole("menuitem", { name: "Language: العربية" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("grid", { name: "الملفات والمجلدات" }).locator("[data-item]", { hasText: "b-log.txt" }).dblclick();
  await expect(page.getByRole("dialog", { name: "b-log.txt" }).getByText("سطر عربي")).toBeVisible();
  await page.keyboard.press("ArrowLeft");
  const phone = page.getByRole("dialog", { name: "c-site.png" });
  await expect(phone.getByRole("button", { name: "المعلومات" })).toBeVisible();
  await sound(page, "drive-preview-ar-phone");
  await phone.getByRole("button", { name: "إغلاق المعاينة" }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "الحساب" }).click();
  await page.getByRole("menuitem", { name: "اللغة: English" }).click();

  expect(errors).toEqual([]);
});

test("Advanced search narrows by type, owner, dates, place, sharing and the trash", async ({ page }) => {
  test.setTimeout(180_000);
  const errors = watchErrors(page);
  await signIn(page, "apps");
  const me = (await call<{ items: { id: string; email: string }[] }>(page, "GET", `/people?search=${encodeURIComponent(owner.email)}`)).items.find((p) => p.email === owner.email)!;
  await call(page, "PUT", `/apps/drive/people/${me.id}`, { allow: true, until: null });
  await until(page, "my-drive", () => expect(page.getByRole("heading", { level: 1, name: "My Drive" })).toBeVisible({ timeout: 2_000 }));
  const folder = `Search ${run}`;
  // Only this test's files have this in their names: other tests of the same run share theirs.
  const tag = `-${run}.`;
  await page.getByRole("button", { name: "New", exact: true }).click();
  await page.getByRole("menuitem", { name: "New folder" }).click();
  await page.getByRole("dialog", { name: "New folder" }).getByLabel("Name").fill(folder);
  await page.getByRole("dialog", { name: "New folder" }).getByRole("button", { name: "Create" }).click();
  await card(page, folder).dblclick();
  await expect(page.getByRole("heading", { level: 1, name: folder })).toBeVisible();
  await page.locator('input[type=file]:not([webkitdirectory])').setInputFiles([
    { name: `minutes-${run}.txt`, mimeType: "text/plain", buffer: Buffer.from("minutes\n") },
    { name: `plan-${run}.pdf`, mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4\n%%EOF\n") },
    { name: `old-${run}.txt`, mimeType: "text/plain", buffer: Buffer.from("old\n") },
  ]);
  const panel = page.getByRole("region", { name: "Uploads" });
  await expect(panel.getByRole("heading", { name: "3 items uploaded" })).toBeVisible({ timeout: 60_000 });
  await panel.getByRole("button", { name: "Close" }).click();
  await card(page, `old-${run}.txt`).click();
  await page.keyboard.press("Delete");
  await page.getByRole("dialog").getByRole("button", { name: "Move to trash" }).click();
  await expect(card(page, `old-${run}.txt`)).toBeHidden();

  // Opened from the folder, the search starts in it: text files changed today, owned by the person.
  await page.getByRole("button", { name: "Advanced search" }).click();
  const dialog = page.getByRole("dialog", { name: "Advanced search" });
  await expect(dialog.getByLabel("Place")).toHaveValue(/^place:/);
  await dialog.getByRole("button", { name: "Text", exact: true }).click();
  await dialog.getByLabel("Owner").selectOption("me");
  const today = new Date(), iso10 = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, "0")}-${String(today.getDate()).padStart(2, "0")}`;
  await dialog.getByLabel("From").fill(iso10);
  await dialog.getByLabel("To").fill(iso10);
  await sound(page, "drive-search-advanced-en");
  await dialog.getByRole("button", { name: "Search", exact: true }).click();
  const results = page.getByRole("grid", { name: "Files and folders" });
  await expect(results.locator("[data-item]", { hasText: `minutes-${run}.txt` })).toBeVisible();
  await expect(results.locator("[data-item]")).toHaveCount(1);
  await expect(page.getByRole("button", { name: "Clear other filters (5)" })).toBeVisible();

  // With the trash: the trashed file is found, marked, and opens the trash.
  await page.getByRole("button", { name: "Advanced search" }).click();
  await dialog.getByLabel("Include trash").check();
  await dialog.getByRole("button", { name: "Search", exact: true }).click();
  const old = results.locator("[data-item]", { hasText: `old-${run}.txt` });
  await expect(old).toContainText("In trash");
  await old.dblclick();
  await expect(page).toHaveURL(/\/trash$/);

  // Created dates before today find nothing; a date range the wrong way round is refused in the form.
  await page.goto(`${drive}search?advanced=1&q=${tag}`);
  await dialog.getByRole("button", { name: "Created" }).click();
  await dialog.getByLabel("From").fill("2001-01-02");
  await dialog.getByLabel("To").fill("2001-01-01");
  await dialog.getByRole("button", { name: "Search", exact: true }).click();
  await expect(dialog.getByText("This is before the first day.")).toBeVisible();
  await dialog.getByLabel("From").fill("2001-01-01");
  await dialog.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Nothing found" })).toBeVisible();

  // Shared by me: nothing of this run is shared.
  await page.goto(`${drive}search?q=${tag}&sharing=by_me`);
  await expect(page.getByRole("heading", { name: "Nothing found" })).toBeVisible();
  await page.goto(`${drive}search?q=${tag}&sharing=not_shared`);
  await expect(results.locator("[data-item]")).toHaveCount(2);

  // On a phone the filters are a sheet.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Advanced search" }).click();
  await expect(dialog).toBeVisible();
  await sound(page, "drive-search-filters-phone-en");
  await dialog.getByRole("button", { name: "Close" }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  expect(errors).toEqual([]);
});
