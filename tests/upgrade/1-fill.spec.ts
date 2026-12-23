import { writeFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { api, env, openAdmin, site, snapshot } from "./shared";

// An organization at work on the published version: what it has must be the same after the update.
test("the published version is filled with an organization's data", async ({ page }) => {
  const A = "/admin/api/v1";
  type Id = { id: string };
  await openAdmin(page);
  const list = async (p: string) => { const r = await api<{ items: (Id & Record<string, unknown>)[] } | (Id & Record<string, unknown>)[]>(page, "GET", A + p); return Array.isArray(r) ? r : r.items; };
  await api(page, "POST", `${A}/departments`, { nameEn: "Digital Affairs", nameAr: "الشؤون الرقمية", parentId: null, managerId: null, quotaBytes: 50e9 });
  const dept = (await list("/departments")).find((d) => d.nameEn === "Digital Affairs")!;
  await api(page, "POST", `${A}/departments`, { nameEn: "Service Desk", nameAr: "مكتب الخدمة", parentId: dept.id, managerId: null, quotaBytes: null });
  for (const [firstName, lastName, email] of [["Omar", "Haddad", "omar@wahat.example"], ["ليلى", "منصور", "layla@wahat.example"], ["Mariam", "Saleh", "mariam@wahat.example"]])
    await api(page, "POST", `${A}/people`, { firstName, lastName, email, jobTitle: "Engineer", departmentId: dept.id });
  const people = await list("/people"), omar = people.find((p) => p.email === "omar@wahat.example")!;
  const group = await api<Id>(page, "POST", `${A}/groups`, { name: "مخططو المشاريع", description: "Planners", kind: "manual" });
  await api(page, "POST", `${A}/groups/${group.id}/members`, { users: [omar.id], role: "member" });
  const role = await api<Id>(page, "POST", `${A}/roles`, { name: "Help desk", requireFreshSignin: false, trustedNetworkOnly: false, permissions: [{ area: "people", action: "view", scope: "department" }] });
  await api(page, "POST", `${A}/role-assignments`, { roleId: role.id, userId: omar.id, groupId: null, departmentId: null, endsAt: null, reason: "Phones" });
  await api(page, "POST", `${A}/directories`, { name: "Head office", kind: "ldap", host: "ldap.wahat.test", port: 636, tls: true, startTls: false, baseDn: "dc=wahat,dc=example", bindDn: "cn=admin,dc=wahat,dc=example", filter: "",
    enabled: true, syncMinutes: 60, suspendMissing: false, useDepartments: false, password: "dir-test", groups: [] });
  const policy = await api<Record<string, unknown>>(page, "GET", `${A}/drive/policy`);
  const { outsideLinks, linkPassword, linkDownload, maxFileBytes, blockedExtensions, versionDays, scan } = policy as Record<string, never>;
  await api(page, "PUT", `${A}/drive/policy`, { outsideLinks, linkDays: 21, linkPassword, linkDownload, maxFileBytes, blockedExtensions, trashDays: 45, versionsKept: 12, versionDays, scan });

  // Drive: folders, a large file in parts, versions, a share and a link.
  await expect(async () => { await page.goto(`${site}/drive/`); await expect(page.getByRole("heading", { level: 1 })).toBeVisible({ timeout: 3_000 }); }).toPass({ timeout: 90_000 });
  const D = "/drive/api/v1";
  const put = (name: string, size: number, seed: number, folderId?: string, replaceId?: string) => page.evaluate(async ([name, size, seed, folderId, replaceId]) => {
    const h = { "X-Riwaq-Request": "1", "Content-Type": "application/json" };
    const data = new Uint8Array(size as number); for (let i = 0; i < data.length; i++) data[i] = (i * 31 + (seed as number) * 7 + (i >> 9)) & 255;
    const say = async (r: Response) => { if (!r.ok) throw new Error(`${r.url} ${r.status} ${await r.text()}`); return r.json(); };
    const v = await say(await fetch("/drive/api/v1/uploads", { method: "POST", headers: h, body: JSON.stringify({ folderId, name, size, replaceId, conflict: replaceId ? undefined : "fail" }) }));
    for (let n = 1; n <= v.parts; n++) {
      const part = data.slice((n - 1) * v.partSize, n * v.partSize);
      const sum = btoa(String.fromCharCode(...new Uint8Array(await crypto.subtle.digest("SHA-256", part))));
      const r = await fetch(`/drive/api/v1/uploads/${v.id}/parts/${n}`, { method: "PUT", headers: { "X-Riwaq-Request": "1", "X-Riwaq-Checksum": sum }, body: part });
      if (!r.ok) throw new Error(`part ${n}: ${r.status} ${await r.text()}`);
    }
    return (await say(await fetch(`/drive/api/v1/uploads/${v.id}/complete`, { method: "POST", headers: h }))) as { id: string };
  }, [name, size, seed, folderId, replaceId] as const);
  const folder = await api<Id>(page, "POST", `${D}/folders`, { name: "مشاريع 2026" });
  const plan = await put("خطة العمل.bin", 30_000, 1, folder.id);
  await put("خطة العمل.bin", 31_000, 2, folder.id, plan.id);
  await put("report.bin", 90_000, 3);
  const report = await api<{ items: (Id & { name: string })[] }>(page, "GET", `${D}/items`).then((r) => r.items.find((i) => i.name === "report.bin")!);
  await api(page, "PUT", `${D}/items/${report.id}/link`, { audience: "organization", download: true, expiresAt: new Date(Date.now() + 14 * 86_400_000).toISOString() });
  // Sharing needs somebody with Drive: the directory brings Omar's access within a minute.
  await openAdmin(page);
  await api(page, "PUT", `${A}/apps/drive/people/${omar.id}`, { allow: true, until: null });
  await page.goto(`${site}/drive/`);
  await expect(async () => { await api(page, "POST", `${D}/items/${folder.id}/shares`, { to: [{ kind: "person", id: omar.id }], role: "editor", until: null }); }).toPass({ timeout: 90_000, intervals: [3_000] });

  // A backup made by the published version.
  await openAdmin(page);
  const op = await api<Id>(page, "POST", `${A}/backups`, { scope: "everything", key: crypto.randomUUID() });
  await expect(async () => expect((await api<{ state: string }>(page, "GET", `${A}/agent/operations/${op.id}`)).state).toBe("done")).toPass({ timeout: 5 * 60_000, intervals: [3_000] });
  const before = await snapshot(page);
  expect(Object.keys(before.drive as object).sort()).toEqual(["report.bin", "خطة العمل.bin", "مشاريع 2026"]);
  writeFileSync(env("RIWAQ_BEFORE"), JSON.stringify({ ...before, backups: await api(page, "GET", `${A}/backups`), audit: await api(page, "GET", `${A}/audit`) }));
});
