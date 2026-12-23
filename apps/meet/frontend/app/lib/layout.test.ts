import { describe, expect, it } from "vitest";
import { arrange, columns, type Person } from "./layout";

const crowd = (n: number, video: (i: number) => boolean = () => true): Person[] =>
  [...Array.from({ length: n }, (_, i) => ({ id: `p${i}`, video: video(i) })), { id: "me", self: true, video: true }];
const base = { layout: "auto" as const, perPage: 9, page: 0, presenting: false };

describe("who is on the stage", () => {
  it("shows the other person large when there are two, with oneself in the corner", () => {
    expect(arrange(crowd(1), base)).toMatchObject({ main: "p0", inset: "me", rest: [] });
    expect(arrange(crowd(1), { ...base, layout: "grid" })).toMatchObject({ main: undefined, rest: ["p0", "me"] });
  });
  it("shows oneself when alone, even when hidden from oneself", () => {
    expect(arrange(crowd(0), { ...base, hideSelf: true }).rest).toEqual(["me"]);
    expect(arrange(crowd(3), { ...base, hideSelf: true }).rest).toEqual(["p0", "p1", "p2"]);
  });
  it("puts people with video first and keeps oneself on the first page", () => {
    const a = arrange(crowd(20, (i) => i % 2 === 1), base);
    expect(a.rest).toEqual(["p1", "p3", "p5", "p7", "p9", "p11", "p13", "p15", "me"]);
    expect(a.pages).toBe(3);
  });
  it("shows everyone exactly once over the pages", () => {
    for (const n of [0, 1, 8, 9, 30, 100]) for (const layout of ["auto", "grid", "speaker"] as const) for (const presenting of [false, true]) {
      const seen: string[] = [];
      let page = 0, a;
      do {
        a = arrange(crowd(n), { ...base, layout, presenting, page });
        seen.push(...a.rest);
        page++;
      } while (page < a.pages);
      for (const x of [a.main, a.inset]) if (x) seen.push(x);
      expect(seen.sort(), `${n} ${layout} ${presenting}`).toEqual(crowd(n).map((p) => p.id).sort());
    }
  });
  it("goes back to a page that is still there when people leave", () => {
    expect(arrange(crowd(3), { ...base, page: 5 })).toMatchObject({ page: 0, pages: 1 });
  });
  it("puts one's own pin before the host's spotlight, and either beside a shared screen", () => {
    const o = { ...base, pinned: "p2", spotlight: "p1" };
    expect(arrange(crowd(4), o)).toMatchObject({ main: "p2", side: "beside", rest: ["p0", "p1", "p3", "me"] });
    expect(arrange(crowd(4), { ...base, spotlight: "p1" })).toMatchObject({ main: "p1", inset: "me" });
    expect(arrange(crowd(4), { ...o, presenting: true })).toMatchObject({ main: undefined, rest: ["p2", "p0", "p1", "p3", "me"] });
  });
  it("forgets a pin or spotlight of someone who left", () => {
    expect(arrange(crowd(3), { ...base, pinned: "gone", spotlight: "gone" })).toMatchObject({ main: undefined, rest: ["p0", "p1", "p2", "me"] });
  });
  it("follows whoever speaks, never oneself", () => {
    expect(arrange(crowd(4), { ...base, layout: "speaker", speaker: "p3" }).main).toBe("p3");
    expect(arrange(crowd(4), { ...base, layout: "speaker", speaker: "me" }).main).toBe("p0");
  });
  it("fits tiles to the space", () => {
    expect(columns(4, 1600, 900)).toBe(2);
    expect(columns(6, 1600, 700)).toBe(3);
    expect(columns(2, 600, 900)).toBe(1);
    expect(columns(1, 100, 100)).toBe(1);
  });
});
