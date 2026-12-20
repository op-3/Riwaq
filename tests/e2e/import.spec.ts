import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
// The interface wraps inserted values in invisible direction marks.
const x = (s: string) => new RegExp(s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/ /g, "[\\s\\u2068\\u2069]*"));

test("people are imported from a file after a review", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "organization/departments");
  const dept = `الواردات ${run}`;
  await page.evaluate(async ([nameAr, nameEn]) => {
    const r = await fetch("/admin/api/v1/departments", { method: "POST", headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" },
      body: JSON.stringify({ nameEn, nameAr, parentId: null, managerId: null, quotaBytes: null }) });
    if (!r.ok) throw new Error(await r.text());
  }, [dept, `Imports ${run}`] as const);

  // A file as a spreadsheet saves it: a mark at the start, semicolons, a quoted name, Arabic headings mixed with English.
  const file = "\uFEFFEmail;Name;Job title;الإدارة\r\n" +
    `rami-${run}@wahat.example;"Rami ${run} Khalil";Planner;${dept}\r\n` +
    `lina-${run}@wahat.example;Lina ${run};;imports ${run}\r\n` +
    `zayd-${run}@wahat;Zayd ${run} Amin;;\r\n` +
    `RAMI-${run}@wahat.example;Rami ${run} Again;;\r\n` +
    `sara-${run}@wahat.example;Sara ${run} Adel;;Planing ${run}\r\n` +
    `=cmd-${run}@wahat.example;;;\r\n`;

  await page.goto("people");
  await page.getByRole("link", { name: "Import" }).click();
  await expect(page.getByRole("heading", { name: "Import people", level: 1 })).toBeVisible();
  await sound(page, "import-upload-en");

  // Something that is not a table of people is refused before anything is sent.
  await page.getByLabel("Choose file").setInputFiles({ name: "empty.csv", mimeType: "text/csv", buffer: Buffer.from("Email;Name\r\n") });
  await expect(page.getByText("This file has no rows under its heading.")).toBeVisible();
  await page.getByLabel("Choose file").setInputFiles({ name: "photo.csv", mimeType: "text/csv", buffer: Buffer.from([0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10]) });
  await expect(page.getByText(/not text in UTF-8/)).toBeVisible();

  await page.getByLabel("Choose file").setInputFiles({ name: "people.csv", mimeType: "text/csv", buffer: Buffer.from(file, "utf8") });
  await expect(page.getByText(x("people.csv has 6 people."))).toBeVisible();
  // The headings were recognised, in both languages.
  await expect(page.getByLabel("Email")).toHaveValue("0");
  await expect(page.getByLabel("Full name")).toHaveValue("1");
  await expect(page.getByLabel("Job title")).toHaveValue("2");
  await expect(page.getByLabel("Department")).toHaveValue("3");
  await page.getByLabel("Full name").selectOption("-1");
  await expect(page.getByRole("button", { name: "Check the file" })).toBeDisabled();
  await page.getByLabel("Full name").selectOption("1");
  await sound(page, "import-match-en");
  await page.getByRole("button", { name: "Check the file" }).click();

  await expect(page.getByRole("heading", { name: x("Review 6 people") })).toBeVisible();
  await expect(page.getByText(x("2 ready"))).toBeVisible();
  await expect(page.getByText(x("4 need fixing"))).toBeVisible();
  // A regular expression, because plain text would match without regard to case and find both Ramis.
  const row = (email: string) => page.getByRole("row").filter({ hasText: new RegExp(email.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")) });
  await expect(row(`zayd-${run}@wahat`)).toContainText("Email is incomplete");
  await expect(row(`RAMI-${run}@wahat.example`)).toContainText("Email is in the file twice");
  await expect(row(`sara-${run}@wahat.example`)).toContainText("Department not found");
  await expect(row(`=cmd-${run}@wahat.example`)).toContainText("First name is missing");
  await expect(row(`rami-${run}@wahat.example`)).toContainText("Ready");
  await expect(row(`lina-${run}@wahat.example`)).toContainText("Ready");
  await sound(page, "import-review-en");

  const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: x("Download the 4 rows") }).click()]);
  const toFix = readFileSync(await download.path(), "utf8");
  expect(toFix).toContain(`zayd-${run}@wahat,Zayd,${run} Amin,,,Email is incomplete`);
  expect(toFix).toContain(`'=cmd-${run}@wahat.example`); // would run as a formula otherwise
  expect(toFix).not.toContain(`lina-${run}`);

  await page.getByRole("button", { name: x("Import 2 people") }).click();
  await expect(page.getByRole("heading", { name: x("2 people were added") })).toBeVisible();
  await expect(page.getByText("They can't sign in yet.")).toBeVisible();
  await expect(page.getByText(x("4 rows were left out because they need fixing."))).toBeVisible();
  await sound(page, "import-done-en");

  await page.getByRole("link", { name: "Go to People" }).click();
  await page.getByRole("searchbox").fill(run);
  await expect(page.getByRole("row")).toHaveCount(3);
  await expect(page.getByRole("row").filter({ hasText: `rami-${run}@wahat.example` })).toContainText(`Rami ${run} Khalil`);
  await expect(page.getByRole("row").filter({ hasText: `lina-${run}@wahat.example` })).toContainText(`Imports ${run}`);

  // The same file again adds nobody.
  await page.goto("people/import");
  await page.getByLabel("Choose file").setInputFiles({ name: "people.csv", mimeType: "text/csv", buffer: Buffer.from(file, "utf8") });
  await page.getByRole("button", { name: "Check the file" }).click();
  await expect(page.getByText(x("0 ready"))).toBeVisible();
  await expect(row(`lina-${run}@wahat.example`)).toContainText("Email already in use");
  await expect(page.getByRole("button", { name: /^Import/ })).toBeDisabled();

  await page.goto("audit?action=user.import");
  await expect(page.getByRole("button", { name: "Imported people" }).first()).toBeVisible();

  await page.goto("people/import");
  await page.getByRole("button", { name: "Your account" }).click();
  await page.getByRole("menuitem", { name: "العربية" }).click();
  await expect(page.getByRole("heading", { name: "استيراد مستخدمين", level: 1 })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByLabel("اختيار ملف").setInputFiles({ name: "people.csv", mimeType: "text/csv", buffer: Buffer.from(file, "utf8") });
  await sound(page, "import-match-ar-phone");
  await page.getByRole("button", { name: "فحص الملف" }).click();
  await expect(page.getByText("البريد مستخدم من قبل").first()).toBeVisible();
  await sound(page, "import-review-ar-phone");
  expect(errors).toEqual([]);
});
