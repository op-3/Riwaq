import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
const x = (s: string) => new RegExp(s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/ /g, "[\\s\\u2068\\u2069]*"));

type State = { open: { id: string; items: { assignmentId: string; holder: string; decision: string | null }[] } | null };
const call = <T,>(page: Page, method: string, path: string, body?: unknown) => page.evaluate(async ([m, p, b]) => {
  const r = await fetch(`/admin/api/v1${p}`, { method: m, headers: { "Content-Type": "application/json", "X-Riwaq-Request": "1" }, body: b === undefined ? undefined : JSON.stringify(b) });
  if (!r.ok) throw new Error(`${m} ${p}: ${r.status} ${await r.text()}`);
  return (r.status === 204 ? null : await r.json()) as unknown;
}, [method, path, body] as const) as Promise<T>;

/** Ends an open review without removing anything, so a run that broke off can't leave one that removes roles later. */
async function closeKeepingAll(page: Page) {
  const state = await call<State>(page, "GET", "/reviews/current");
  if (!state.open) return;
  for (const i of state.open.items) if (i.decision !== "keep") await call(page, "PUT", `/reviews/${state.open.id}/items/${i.assignmentId}`, { decision: "keep" });
  await call(page, "POST", `/reviews/${state.open.id}/finish`);
}

test("a permission review keeps and removes roles", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "roles");
  await closeKeepingAll(page);
  try {
    // Someone whose role the review will remove.
    const person = await call<{ id: string }>(page, "POST", "/people", { email: `review-${run}@wahat.example`, firstName: "Hamad", lastName: `Saif ${run}`, jobTitle: "", departmentId: null, lang: null, quotaBytes: null });
    const roles = await call<{ items: { id: string; key: string | null }[] }>(page, "GET", "/roles");
    const auditor = roles.items.find((r) => r.key === "auditor")!;
    await call(page, "POST", "/role-assignments", { roleId: auditor.id, userId: person.id, groupId: null, departmentId: null, endsAt: null, reason: "" });

    await page.getByRole("link", { name: "Permission review" }).click();
    await expect(page.getByRole("heading", { name: "Review who holds which role" })).toBeVisible();
    await sound(page, "review-start-en");
    // A date too close is refused by the server, whatever the field allows.
    await page.getByLabel("Due date").fill(new Date(Date.now() + 2 * 86_400_000).toISOString().slice(0, 10));
    await page.locator("form").evaluate((f: HTMLFormElement) => { f.noValidate = true; });
    await page.getByRole("button", { name: "Start review" }).click();
    await expect(page.getByText("Choose a date between a week and a year from today")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Review who holds which role" })).toBeVisible();
    await page.getByLabel("Due date").fill(new Date(Date.now() + 30 * 86_400_000).toISOString().slice(0, 10));
    await page.getByRole("button", { name: "Start review" }).click();

    await expect(page.getByRole("heading", { name: /0 of \d+ decided/ })).toBeVisible();
    await expect(page.getByText(/Undecided access is removed after that date\./)).toBeVisible();
    const line = page.getByRole("row").filter({ hasText: `Hamad Saif ${run}` });
    await expect(line).toContainText("Auditor");
    await expect(line).toContainText("No use recorded");
    await expect(line).toContainText("Keep"); // nothing is known yet that speaks for removing it
    await sound(page, "review-open-en");

    // Finishing with undecided lines is refused before the date.
    await page.getByRole("button", { name: "Finish review" }).click();
    await expect(page.getByRole("dialog")).toContainText(/undecided\. Decide (it|them) first/);
    await expect(page.getByRole("dialog").getByRole("button", { name: "Finish review" })).toBeHidden();
    await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();

    await line.getByRole("button", { name: "Remove" }).click();
    await expect(line.getByRole("button", { name: "Remove" })).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("heading", { name: /1 of \d+ decided/ })).toBeVisible();
    // Pressing the same decision again takes it back.
    await line.getByRole("button", { name: "Remove" }).click();
    await expect(page.getByRole("heading", { name: /0 of \d+ decided/ })).toBeVisible();
    await line.getByRole("button", { name: "Remove" }).click();
    await expect(page.getByRole("heading", { name: /1 of \d+ decided/ })).toBeVisible();

    const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export" }).click()]);
    expect(readFileSync(await file.path(), "utf8")).toMatch(new RegExp(`Hamad Saif ${run},[^\\n]*Auditor,[^\\n]*,Remove\\r\\n`));

    // Everything else is kept. Decided through the API: the development database holds many administrators from other tests.
    const state = await call<State>(page, "GET", "/reviews/current");
    for (const i of state.open!.items) if (!i.decision) await call(page, "PUT", `/reviews/${state.open!.id}/items/${i.assignmentId}`, { decision: "keep" });
    await page.reload();
    await expect(page.getByRole("heading", { name: new RegExp(`${state.open!.items.length} of ${state.open!.items.length} decided`) })).toBeVisible();

    await page.getByRole("button", { name: "Finish review" }).click();
    await expect(page.getByRole("dialog")).toContainText(x("1 role is removed now."));
    await sound(page, "review-finish-en");
    await page.getByRole("dialog").getByRole("button", { name: "Finish review" }).click();
    await expect(page.getByRole("heading", { name: "Last review" })).toBeVisible();
    await expect(page.getByText(new RegExp(`${state.open!.items.length - 1}[\\s\\u2068\\u2069]*kept,[\\s\\u2068\\u2069]*1[\\s\\u2068\\u2069]*removed`))).toBeVisible();

    // The role is gone from the person, and the log says the review removed it.
    const left = await call<{ items: unknown[] }>(page, "GET", `/role-assignments?userId=${person.id}`);
    expect(left.items).toHaveLength(0);
    await page.goto("audit?action=review.finish");
    await expect(page.getByRole("button", { name: "Finished a permission review" }).first()).toBeVisible();

    await page.goto("reviews");
    await page.getByRole("button", { name: "Your account" }).click();
    await page.getByRole("menuitem", { name: "العربية" }).click();
    await expect(page.getByRole("heading", { name: "مراجعة من يحمل أي دور" })).toBeVisible();
    await page.getByRole("button", { name: "بدء المراجعة" }).click();
    await expect(page.getByRole("heading", { name: /تم البت في/ })).toBeVisible();
    await page.setViewportSize({ width: 390, height: 844 });
    await sound(page, "review-open-ar-phone");
  } finally {
    await closeKeepingAll(page);
  }
  expect(errors).toEqual([]);
});
