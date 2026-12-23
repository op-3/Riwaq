import { describe, expect, it } from "vitest";
import { divide, layers } from "./limits";

describe("the upload limit", () => {
  it("holds for everything one person sends", () => {
    for (const max of [300, 500, 1000, 2500, 4000, 8000]) for (const on of [false, true]) for (const n of [1, 2, 3]) {
      const d = divide(max, on, n);
      const video = (d.camera + (on ? d.screen : 0)) * n;
      expect(video + 64 * n, `${max} ${on} ${n}`).toBeLessThanOrEqual(Math.max(max, 214 * n) + 3);
    }
  });
  it("holds for all the sizes sent to a server together", () => {
    for (const max of [500, 1000, 1500, 2500, 4000, 8000]) {
      const l = layers(divide(max, false).camera, 720, 2500, true);
      expect(l.reduce((a, x) => a + x.kbps, 0), String(max)).toBeLessThanOrEqual(max);
      expect(l.every((x, i) => i === 0 || x.kbps > l[i - 1]!.kbps && x.height > l[i - 1]!.height), JSON.stringify(l)).toBe(true);
    }
  });
  it("gives the default the full quality measured: three sizes, 720p at 2.5 Mbit/s", () => {
    expect(layers(divide(4000, false).camera, 720, 2500, true)).toEqual([{ height: 180, kbps: 200 }, { height: 360, kbps: 900 }, { height: 720, kbps: 2500 }]);
  });
  it("sends one size when several are turned off", () => {
    expect(layers(3000, 720, 2500, false)).toEqual([{ height: 720, kbps: 2500 }]);
  });
});
