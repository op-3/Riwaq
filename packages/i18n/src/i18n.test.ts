import { describe, expect, it } from "vitest";
import { createFormatters } from "./format";
import { translate } from "./translate";

const strip = (s: string) => s.replace(/[\u2066-\u2069\u200e\u200f]/g, "");

describe("translate", () => {
  const ar = { people: { zero: "لا أحد", one: "شخص واحد", two: "شخصان", few: "{count} أشخاص", many: "{count} شخصًا", other: "{count} شخص" } };
  it("uses every Arabic plural form with Western digits", () => {
    const f = (count: number) => translate(ar, "ar", "people", { count });
    expect([0, 1, 2, 5, 12, 1610].map(f)).toEqual(["لا أحد", "شخص واحد", "شخصان", "5 أشخاص", "12 شخصًا", "1,610 أشخاص"]);
  });
  it("isolates text parameters and leaves unknown keys visible", () => {
    expect(translate({ a: "Moved {name}" }, "en", "a", { name: "تقرير.pdf" })).toBe("Moved \u2068تقرير.pdf\u2069");
    expect(translate({}, "en", "x.y")).toBe("x.y");
  });
});

describe("formatters", () => {
  it("never prints Arabic-Indic digits", () => {
    const f = createFormatters("ar", "Asia/Muscat");
    const all = [f.number(1234.5), f.bytes(8.2 * 1024 ** 4), f.dateTime("2026-12-17T05:41:00Z"), f.percent(0.982, 1), f.ago(Date.now() - 7_200_000)].join(" ");
    expect(all).not.toMatch(/[٠-٩]/);
    expect(strip(f.time("2026-12-17T05:41:00Z"))).toBe("9:41");
  });
  it("formats bytes at unit boundaries", () => {
    const f = createFormatters("en");
    expect([0, 1023, 1024, 1024 ** 3, 1536 * 1024].map(f.bytes)).toEqual(["0 B", "1,023 B", "1 KB", "1 GB", "1.5 MB"]);
  });
  it("uses the organization's time zone to decide what today is", () => {
    const f = createFormatters("en", "Asia/Muscat");
    expect(f.when("2026-12-16T21:00:00Z", new Date("2026-12-17T10:00:00Z"))).toBe("1:00");
    expect(f.when("2026-12-16T19:00:00Z", new Date("2026-12-17T10:00:00Z"))).toBe("yesterday");
  });
});
