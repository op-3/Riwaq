import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState, type ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { I18nProvider } from "@riwaq/i18n";
import { AppLinks, Dialog, Field, PageTitle, Pagination, Table, Tabs, TextInput } from "./index";
import ui from "./messages";

// jsdom has no modal dialogs.
HTMLDialogElement.prototype.showModal = function () { this.open = true; };
HTMLDialogElement.prototype.close = function () { this.open = false; };
afterEach(cleanup);

const wrap = (node: ReactNode, lang: "en" | "ar" = "en") =>
  render(<MemoryRouter><I18nProvider lang={lang} messages={{ ui: ui[lang] }} onLangChange={() => {}}>{node}</I18nProvider></MemoryRouter>);

it("ties field errors to the input for screen readers", () => {
  wrap(<Field label="Email" error="Not a full address"><TextInput ltr defaultValue="reem@wahat" /></Field>);
  const input = screen.getByLabelText("Email");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(document.getElementById(input.getAttribute("aria-describedby")!)?.textContent).toBe("Not a full address");
});

it("selects rows, keeps selections from other pages and shows the mixed state", async () => {
  const rows = [{ id: "a" }, { id: "b" }];
  let latest = new Set<string>();
  function Demo() {
    const [selected, set] = useState(new Set(["other-page", "a"]));
    latest = selected;
    return <Table label="People" rows={rows} rowKey={(r) => r.id} columns={[{ key: "n", header: "Name", cell: (r) => r.id }]} selection={{ selected, onChange: set, label: (k) => `Select ${k}` }} />;
  }
  wrap(<Demo />);
  const all = screen.getByLabelText("Select all") as HTMLInputElement;
  expect(all.indeterminate).toBe(true);
  await userEvent.click(all);
  expect([...latest].sort()).toEqual(["a", "b", "other-page"]);
  await userEvent.click(screen.getByLabelText("Select all"));
  expect([...latest]).toEqual(["other-page"]);
});

it("submits a dialog with Enter and closes with the labelled button", async () => {
  const onSubmit = vi.fn(), onClose = vi.fn();
  wrap(<Dialog title="Rename" onClose={onClose} onSubmit={onSubmit} footer={<button type="submit">Save</button>}><Field label="Name"><TextInput /></Field></Dialog>, "ar");
  await userEvent.type(screen.getByLabelText("Name"), "x{Enter}");
  expect(onSubmit).toHaveBeenCalledOnce();
  await userEvent.click(screen.getByLabelText("إغلاق"));
  expect(onClose).toHaveBeenCalledOnce();
});

it("stops paging at the ends", () => {
  wrap(<Pagination page={3} pageSize={8} total={24} summary={(a, b) => `${a}-${b}`} onPage={() => {}} />);
  expect(screen.getByText("17-24")).toBeTruthy();
  expect((screen.getByLabelText("Next page") as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByLabelText("Page 3").getAttribute("aria-current")).toBe("page");
});

it("lets a page's name decide at which end it is cut off", () => {
  // dir="auto" skips what is inside a <bdi>: an Arabic name in one was cut at its beginning on narrow screens.
  wrap(<PageTitle title={<bdi>اجتماعات رِواق</bdi>} />, "ar");
  const h1 = screen.getByRole("heading", { level: 1 });
  expect(h1.getAttribute("dir")).toBe("auto");
  expect(h1.querySelector("bdi")).toBeNull();
  expect(h1.textContent).toBe("اجتماعات رِواق");
});

it("scrolls the open tab into view only once the page has its direction", () => {
  // Scrolled while the page still ran left to right, an Arabic page showed the wrong end of its tabs.
  document.documentElement.dir = "ltr";
  const seen: string[] = [];
  Element.prototype.scrollIntoView = function () { seen.push(document.documentElement.dir); };
  wrap(<Tabs items={[{ to: "/", label: "الأشخاص" }]} label="الأقسام" />, "ar");
  expect(seen).toEqual(["rtl"]);
});

it("shows the other apps a person may open, and one they are given while the page is open", async () => {
  const drive = { id: "drive", url: "/drive/" };
  const refresh = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue([drive, { id: "notes", url: "/notes/" }]);
  const view = wrap(<AppLinks current="meet" apps={[drive]} portal="/" refresh={refresh} />);
  const links = () => screen.getAllByRole("link").map((l) => [l.getAttribute("aria-label"), l.getAttribute("href")]);
  expect(links()).toEqual([["Drive", "/drive/"], ["All apps", "/"]]);
  expect(view.container.querySelector("[aria-current=page]")?.getAttribute("title")).toBe("Meet");
  document.dispatchEvent(new Event("visibilitychange")); // no answer: the rail keeps what it had
  await vi.waitFor(() => expect(refresh).toHaveBeenCalledTimes(1));
  expect(links()).toHaveLength(2);
  document.dispatchEvent(new Event("visibilitychange"));
  await screen.findByLabelText("notes");
  expect(links()).toEqual([["Drive", "/drive/"], ["notes", "/notes/"], ["All apps", "/"]]);
  cleanup();
  wrap(<AppLinks current="drive" apps={[{ id: "meet", url: "/meet/" }]} portal="/" refresh={refresh} />, "ar");
  expect(links()).toEqual([["الاجتماعات", "/meet/"], ["كل التطبيقات", "/"]]);
});
