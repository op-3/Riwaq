import { describe, expect, it } from "vitest";
import { fromWallClock, wallClock } from "./time";

describe("wall clock in a time zone", () => {
  it("names the moment in a zone without daylight saving", () => {
    expect(fromWallClock("2026-12-21", "14:00", "Asia/Muscat").toISOString()).toBe("2026-12-21T10:00:00.000Z");
    expect(wallClock(new Date("2026-12-21T10:00:00Z"), "Asia/Muscat")).toEqual({ date: "2026-12-21", time: "14:00" });
  });
  it("follows daylight saving", () => {
    expect(fromWallClock("2026-07-01", "09:30", "Europe/London").toISOString()).toBe("2026-07-01T08:30:00.000Z");
    expect(fromWallClock("2026-12-01", "09:30", "Europe/London").toISOString()).toBe("2026-12-01T09:30:00.000Z");
  });
  it("moves a time skipped by the clock change forward", () => {
    // London skips 01:00–02:00 on 29 March 2026.
    expect(fromWallClock("2026-03-29", "01:30", "Europe/London").toISOString()).toBe("2026-03-29T01:30:00.000Z");
  });
  it("crosses the date line", () => {
    expect(fromWallClock("2026-12-21", "00:15", "Pacific/Auckland").toISOString()).toBe("2026-12-20T11:15:00.000Z");
  });
});
