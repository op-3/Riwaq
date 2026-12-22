import { expect, test, type Page } from "@playwright/test";
import { api, env, guest, openAdmin, seesOther, setMedia, startMeeting, site, watch } from "./meetings";

// What people do together in a meeting, and what its host decides, in three browsers on the installed server.
test.use({ storageState: env("RIWAQ_SESSION") });
test("a host runs a meeting: chat, hands, a poll, microphones, breakout rooms, the lock and removal", async ({ page, browser }) => {
  await openAdmin(page);
  await setMedia(page, { allowed: ["direct", "sfu"], default: "auto" });
  await watch(page);
  const code = await startMeeting(page);
  const omar = await guest(browser, page, code, "Omar"), layla = await guest(browser, page, code, "ليلى");
  await Promise.all([page, omar, layla].map((p) => seesOther(p, 3)));
  const panel = (p: Page, name: string) => p.getByRole("button", { name, exact: true }).first().click();

  await test.step("chat reaches everyone, as text", async () => {
    await panel(page, "Chat");
    await page.getByLabel("Message everyone").fill("مرحبًا <b>all</b>");
    await page.getByRole("button", { name: "Send", exact: true }).click();
    await panel(layla, "Chat");
    await expect(layla.getByText("مرحبًا <b>all</b>")).toBeVisible();
  });

  await test.step("a raised hand is seen and lowered by the host", async () => {
    await omar.getByRole("button", { name: "Raise hand" }).click();
    await page.getByRole("button", { name: /^People/ }).first().click();
    const row = page.getByRole("complementary").getByRole("listitem").filter({ hasText: "Omar" });
    await expect(row.getByLabel("Hand raised")).toBeVisible();
    await page.getByRole("button", { name: /Actions for \W*Omar/ }).click();
    await page.getByRole("menuitem", { name: "Lower hand" }).click();
    await expect(omar.getByRole("button", { name: "Raise hand" })).toBeVisible();
  });

  await test.step("a poll is asked, answered and shared", async () => {
    await page.getByRole("button", { name: "More", exact: true }).click();
    await page.getByRole("menuitem", { name: "Polls" }).click();
    await page.getByRole("button", { name: "Create a poll" }).click();
    await page.getByLabel("Question").fill("Which day?");
    await page.getByLabel("Option 1").fill("Sunday");
    await page.getByLabel("Option 2").fill("الإثنين");
    await page.getByRole("button", { name: "Ask", exact: true }).click();
    for (const [p, choice] of [[omar, "Sunday"], [layla, "الإثنين"]] as const) {
      await p.getByRole("button", { name: "Polls" }).first().click();
      await p.getByLabel(choice).check();
      await p.getByRole("button", { name: "Answer", exact: true }).click();
    }
    await expect(page.getByText("2 answered")).toBeVisible();
    await expect(omar.getByText("Results show here if a host shares them.")).toBeVisible();
    await page.getByRole("button", { name: "End poll" }).click();
    await page.getByRole("button", { name: "Share results" }).click();
    await expect(omar.getByText("Results show here if a host shares them.")).toHaveCount(0);
  });

  await test.step("the host turns a microphone off, and only its owner turns it on", async () => {
    await page.getByRole("button", { name: /^People/ }).first().click();
    await page.getByRole("button", { name: /Actions for \W*Omar/ }).click();
    await page.getByRole("menuitem", { name: "Mute", exact: true }).click();
    await expect(omar.getByText("A host turned your microphone off.")).toBeVisible();
    await page.getByRole("button", { name: /Actions for \W*Omar/ }).click();
    await page.getByRole("menuitem", { name: "Ask to unmute" }).click();
    const asked = omar.getByRole("dialog");
    await expect(asked).toContainText("Turn on your microphone?");
    await asked.getByRole("button", { name: "Turn on", exact: true }).click();
    await expect(page.getByRole("complementary").getByRole("listitem").filter({ hasText: "Omar" }).getByLabel("Microphone on")).toBeVisible();
  });

  await test.step("breakout rooms open, carry media, and bring everyone back", async () => {
    await page.getByRole("button", { name: "More", exact: true }).click();
    await page.getByRole("menuitem", { name: "Breakout rooms" }).click();
    const create = page.getByRole("dialog");
    await create.getByLabel("Rooms").first().fill("1");
    await create.getByRole("button", { name: "Create rooms" }).click();
    // People who were given a room are taken there.
    for (const p of [omar, layla]) await expect(p.getByText(/You are in \W*Room 1/)).toBeVisible({ timeout: 20_000 });
    await Promise.all([seesOther(omar), seesOther(layla)]);
    await omar.getByRole("button", { name: "Ask for help" }).click();
    await expect(page.getByText("Asks for help").first()).toBeVisible();
    await page.getByRole("button", { name: "Close rooms" }).click();
    for (const p of [omar, layla]) await expect(p.getByText("The breakout rooms closed. You're back in the main room.")).toBeVisible({ timeout: 90_000 });
    await Promise.all([page, omar, layla].map((p) => seesOther(p, 3)));
    for (const p of [omar, layla]) await expect(p.getByText(/Breakout rooms are open/)).toHaveCount(0);
  });

  await test.step("a locked meeting takes nobody new, and a removed person stays out", async () => {
    await panel(page, "Host controls");
    await page.getByRole("switch", { name: "Lock meeting" }).click();
    const late = await (await browser.newContext({ storageState: { cookies: [], origins: [] } })).newPage();
    await late.goto(`${site}/meet/${code}`);
    await late.getByLabel("Your name").fill("Late");
    await late.getByRole("button", { name: "Ask to join" }).click();
    await expect(late.getByText("The meeting is locked")).toBeVisible({ timeout: 20_000 });
    await page.getByRole("button", { name: /^People/ }).first().click();
    await page.getByRole("button", { name: /Actions for \W*Omar/ }).click();
    await page.getByRole("menuitem", { name: "Remove from the meeting" }).click();
    await expect(omar.getByRole("heading", { level: 1 })).toContainText(/removed/i);
    await expect(page.getByRole("button", { name: /Actions for \W*Omar/ })).toHaveCount(0);
  });

  await page.getByRole("button", { name: "Leave", exact: true }).click();
  await page.getByRole("menuitem", { name: "End for everyone" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "End for everyone" }).click();
  await expect(layla.getByText("The host ended the meeting")).toBeVisible();
  // Afterwards the host sees who came, and the chat, as the organization keeps it.
  await expect(async () => {
    const h = await api(page, "GET", "/meet/api/v1/history");
    expect(h.body.items[0]).toMatchObject({ people: 3 });
  }).toPass({ timeout: 20_000 });
});
