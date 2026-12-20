import { expect, test, type Page } from "@playwright/test";
import { signIn, sound, watchErrors } from "./helpers.ts";

const run = Date.now().toString(36);
const x = (s: string) => new RegExp(s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/ /g, "[\\s\\u2068\\u2069]*"));
type Net = { id: string; name: string; cidr: string };
type Nets = { trusted: Net[]; blocked: Net[]; yourAddress: string };
const call = <T,>(page: Page, method: string, path: string) => page.evaluate(async ([m, p]) => {
  const r = await fetch(`/admin/api/v1${p}`, { method: m, headers: { "X-Riwaq-Request": "1" } });
  if (!r.ok) throw new Error(`${m} ${p}: ${r.status}`);
  return (r.status === 204 ? null : await r.json()) as unknown;
}, [method, path] as const) as Promise<T>;

/** Removes what an earlier run of this test left behind. */
async function clean(page: Page) {
  const n = await call<Nets>(page, "GET", "/security/networks");
  for (const net of [...n.trusted, ...n.blocked]) if (net.name.startsWith("E2E ")) await call(page, "DELETE", `/security/networks/${net.id}`);
}

test("trusted networks and blocked addresses", async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, "");
  await clean(page);
  try {
    const mine = (await call<Nets>(page, "GET", "/security/networks")).yourAddress;
    const blocked = `198.51.${Math.floor(Math.random() * 250)}.${1 + Math.floor(Math.random() * 250)}`;

    await page.getByRole("link", { name: "Security" }).click();
    await expect(page.getByRole("heading", { name: "Security", level: 1 })).toBeVisible();
    await page.getByRole("link", { name: "Networks" }).click();
    await expect(page.getByText(x(`Your address is ${mine}`))).toBeVisible();
    await sound(page, "networks-empty-en");

    const add = async (kind: "Trusted" | "Blocked", name: string, address: string) => {
      await page.getByRole("button", { name: "Add network" }).first().click();
      const dialog = page.getByRole("dialog");
      await dialog.getByRole("group", { name: "Kind" }).getByRole("button", { name: kind }).click();
      await dialog.getByLabel(kind === "Trusted" ? "Name" : "Note").fill(name);
      await dialog.getByLabel("Address or range").fill(address);
      await dialog.getByRole("button", { name: "Add network" }).click();
      return dialog;
    };
    // What the server refuses is explained at the field.
    let dialog = await add("Trusted", `E2E office ${run}`, "the office");
    await expect(dialog.getByText("Enter an address or a range, such as 10.20.0.0/16")).toBeVisible();
    await dialog.getByLabel("Address or range").fill(mine);
    await dialog.getByRole("button", { name: "Add network" }).click();
    await expect(dialog).toBeHidden();
    const trusted = page.getByRole("region", { name: "Trusted" });
    await expect(trusted.getByRole("listitem").filter({ hasText: `E2E office ${run}` })).toBeVisible();
    await expect(page.getByText(x(`It is inside E2E office ${run}`))).toBeVisible();

    dialog = await add("Trusted", `E2E again ${run}`, mine);
    await expect(dialog.getByText("Already in use")).toBeVisible();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    // Nobody blocks the address they are sitting at.
    dialog = await add("Blocked", `E2E me ${run}`, mine);
    await expect(dialog.getByText("This contains your own address")).toBeVisible();
    await dialog.getByLabel("Address or range").fill("0.0.0.0/0");
    await dialog.getByRole("button", { name: "Add network" }).click();
    await expect(dialog.getByText(/too wide to block|your own address/)).toBeVisible();
    await dialog.getByLabel("Address or range").fill(blocked);
    await dialog.getByRole("button", { name: "Add network" }).click();
    await expect(dialog).toBeHidden();
    const blockedCard = page.getByRole("region", { name: "Blocked" });
    await expect(blockedCard.getByRole("listitem").filter({ hasText: blocked })).toContainText(`E2E me ${run}`);
    await sound(page, "networks-en");

    await trusted.getByRole("switch", { name: x(`Trust E2E office ${run}`) }).click();
    await expect(trusted.getByRole("switch", { name: x(`Trust E2E office ${run}`) })).toHaveAttribute("aria-checked", "false");
    await expect(page.getByText("It is not inside a trusted network.")).toBeVisible();

    await blockedCard.getByRole("listitem").filter({ hasText: blocked }).getByRole("button", { name: "Remove" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Remove" }).click();
    await expect(blockedCard.getByRole("listitem").filter({ hasText: blocked })).toBeHidden();

    await page.getByRole("button", { name: "Your account" }).click();
    await page.getByRole("menuitem", { name: "العربية" }).click();
    await expect(page.getByRole("heading", { name: "الأمان", level: 1 })).toBeVisible();
    await page.setViewportSize({ width: 390, height: 844 });
    await sound(page, "networks-ar-phone");

    await page.goto("audit?action=network.add");
    await expect(page.getByRole("row").filter({ hasText: mine }).first()).toBeVisible();
  } finally {
    await clean(page);
  }
  expect(errors).toEqual([]);
});
