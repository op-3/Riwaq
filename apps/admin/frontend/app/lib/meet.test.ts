import { describe, expect, it } from "vitest";
import { meetingQuality, pctQuality, relayForm, relayUrls, shares } from "./meet";

describe("shares", () => {
  it("adds up to 100, giving the rest to the largest remainders", () => {
    expect(shares([1, 1, 1])).toEqual([34, 33, 33]);
    expect(shares([2, 1])).toEqual([67, 33]);
    expect(shares([0, 0])).toEqual([0, 0]);
  });
});

describe("quality", () => {
  it("is none when nothing was measured, never good", () => {
    expect(meetingQuality({ measured: 0, good: 0, poor: 0 })).toBeNull();
    expect(pctQuality(undefined)).toBeNull();
  });
  it("is poor when a third of the people have a poor connection", () => {
    expect(meetingQuality({ measured: 3, good: 2, poor: 1 })).toBe("poor");
    expect(meetingQuality({ measured: 10, good: 8, poor: 1 })).toBe("fair");
    expect(meetingQuality({ measured: 2, good: 2, poor: 0 })).toBe("good");
  });
});

describe("relay addresses", () => {
  it("go to a form and back", () => {
    const f = { host: "turn.example:3478", udp: true, tcp: true, tls: false };
    expect(relayForm(relayUrls(f))).toEqual(f);
    expect(relayUrls({ ...f, udp: false, tcp: false, tls: true })).toEqual(["turns:turn.example:3478?transport=tcp"]);
    expect(relayUrls({ ...f, host: " " })).toEqual([]);
  });
});
