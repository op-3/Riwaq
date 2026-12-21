import { describe, expect, it } from "vitest";
import { Indicator, judge, type LegSample, type Sample } from "./quality";

const leg = (o: Partial<LegSample> = {}): LegSample => ({ peer: "p", connected: true, rttMs: 80, lossPct: 0, recvKbps: 1500, relayed: false, ...o });
const at = (sec: number, legs: LegSample[], o: Partial<Sample> = {}): Sample => ({
  at: sec * 1000, legs, sendKbps: 1500, availableSendKbps: 3000, limited: "none", serverMode: false, ...o,
});

describe("judge", () => {
  it("blames this side when every connection is bad", () => {
    expect(judge(at(0, [leg({ peer: "a", lossPct: 12 }), leg({ peer: "b", lossPct: 15 })]))).toEqual({ level: "poor", cause: "local" });
  });
  it("blames the other side when only one connection is bad", () => {
    expect(judge(at(0, [leg({ peer: "a" }), leg({ peer: "b", lossPct: 15, theirs: "poor" })]))).toEqual({ level: "good", cause: "remote" });
  });
  it("blames the relay when every bad connection goes through it", () => {
    expect(judge(at(0, [leg({ peer: "a", rttMs: 700, relayed: true })]))).toEqual({ level: "poor", cause: "relay" });
  });
  it("calls a busy device fair", () => {
    expect(judge(at(0, [leg()], { limited: "cpu" }))).toEqual({ level: "fair", cause: "device" });
  });
});

describe("Indicator", () => {
  it("waits 3 s before showing worse and 8 s before showing better", () => {
    const i = new Indicator();
    const bad = [leg({ lossPct: 12 })], ok = [leg()];
    expect(i.push(at(0, bad)).level).toBe("good");
    expect(i.push(at(2, bad)).level).toBe("good");
    expect(i.push(at(3, bad)).level).toBe("poor");
    expect(i.push(at(4, ok)).level).toBe("poor");
    expect(i.push(at(11, ok)).level).toBe("poor");
    expect(i.push(at(12, ok)).level).toBe("good");
  });
  it("ignores a single bad second", () => {
    const i = new Indicator();
    i.push(at(0, [leg({ lossPct: 20 })]));
    expect(i.push(at(1, [leg()])).level).toBe("good");
    expect(i.push(at(5, [leg()])).level).toBe("good");
  });
  it("shows losing the connection and getting it back at once", () => {
    const i = new Indicator();
    expect(i.push(at(0, [leg()])).level).toBe("good");
    expect(i.push(at(1, [leg({ connected: false })])).level).toBe("lost");
    expect(i.push(at(2, [leg()])).level).toBe("good");
  });
});
