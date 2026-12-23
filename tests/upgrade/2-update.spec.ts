import { expect, test } from "@playwright/test";
import { api, compare, env, openAdmin, saved, site, snapshot } from "./shared";

// An update started in the installed Admin, from the releases it finds itself. RIWAQ_TO is the version;
// RIWAQ_EXPECT=undone when it has to fail and be taken back by the installation.
const A = "/admin/api/v1", to = env("RIWAQ_TO"), undone = env("RIWAQ_EXPECT") === "undone";
type Release = { version: string; verified: boolean; problem?: string };
type Op = { id: string; state: string; steps: { name: string; state: string }[]; failure?: { code: string; detail: string } };

test(undone ? "an update that fails is taken back, and nothing is lost" : "the update is found, checked, installed, and nothing is lost", async ({ page }) => {
  await openAdmin(page, "/updates");
  await expect(async () => {
    await api(page, "POST", `${A}/updates/check`).catch(() => {});
    const v = await api<{ releases: Release[] }>(page, "GET", `${A}/updates`);
    expect(v.releases.find((r) => r.version === to)).toMatchObject({ verified: true });
    // A release that somebody else signed is shown for what it is, and can't be installed.
    const forged = v.releases.find((r) => r.version === env("RIWAQ_FORGED"));
    expect(forged).toMatchObject({ verified: false, problem: "not_authentic" });
  }).toPass({ timeout: 3 * 60_000, intervals: [10_000, 62_000] });
  await expect(api(page, "POST", `${A}/updates/${env("RIWAQ_FORGED")}/apply`, { key: crypto.randomUUID() })).rejects.toThrow(/4\d\d/);
  await page.reload();
  await page.screenshot({ path: `../../test-results/upgrade/found-${to}.png`, fullPage: true });
  await page.getByRole("button", { name: "Update now" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(to);
  await dialog.getByRole("button").last().click();
  await expect(page).toHaveURL(/\/operations\//);
  const id = page.url().split("/").at(-1)!.split("?")[0]!;
  // Admin itself is replaced on the way: the page is followed through that, and the Agent is asked at the end.
  let op: Op | undefined;
  await expect(async () => {
    // From the page: only the browser knows this server by its name.
    const r = await page.evaluate(async (u) => { const r = await fetch(u, { headers: { "X-Riwaq-Request": "1" } }); return { status: r.status, body: r.ok ? await r.json() : null }; }, `${A}/agent/operations/${id}`);
    if (r.status === 401) await openAdmin(page);
    expect(r.status).toBe(200);
    op = r.body as Op;
    expect(["done", "failed"]).toContain(op.state);
  }).toPass({ timeout: 15 * 60_000, intervals: [3_000] });
  await page.screenshot({ path: `../../test-results/upgrade/after-${to}.png`, fullPage: true });
  expect(op!.state, JSON.stringify(op!.failure)).toBe(undone ? "failed" : "done");

  await openAdmin(page);
  await expect(async () => { const v = await api<{ installed: { version: string } }>(page, "GET", `${A}/updates`); expect(v.installed.version).toBe(undone ? env("RIWAQ_FROM") : to); }).toPass({ timeout: 90_000 });
  // The same people, groups, roles, sources, rules, files, versions and shares as before, to the byte.
  await expect(async () => { await page.goto(`${site}/drive/`); await expect(page.getByRole("heading", { level: 1 })).toBeVisible({ timeout: 3_000 }); }).toPass({ timeout: 90_000 });
  // The Agent replaces itself last, and takes no other work until it has.
  await expect(async () => { expect((await api<{ running: unknown }>(page, "GET", `${A}/security/authorities`)).running).toBeNull(); }).toPass({ timeout: 90_000 });
  const before = saved(), after = await snapshot(page);
  const { backups, audit, ...rest } = before as Record<string, unknown> & { backups: { backups?: { id: string }[]; items?: { id: string }[] }; audit: { items: { id: string }[] } };
  expect(compare(rest, after)).toEqual([]);
  const now = await api<typeof backups>(page, "GET", `${A}/backups`);
  const ids = (b: typeof backups) => (b.backups ?? b.items ?? []).map((x) => x.id);
  expect(ids(backups).length).toBeGreaterThan(0);
  expect(ids(now)).toEqual(expect.arrayContaining(ids(backups)));
  const seen = await api<{ items: { id: string }[] }>(page, "GET", `${A}/audit?size=100`);
  expect(seen.items.map((x) => x.id)).toEqual(expect.arrayContaining(audit.items.slice(0, 10).map((x) => x.id)));
});
