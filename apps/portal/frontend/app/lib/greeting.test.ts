import { describe, expect, it } from "vitest";
import { partOfDay } from "./greeting";

describe("partOfDay", () => {
  it("follows the hour", () => {
    expect([0, 4, 5, 11, 12, 17, 18, 23].map(partOfDay)).toEqual(["evening", "evening", "morning", "morning", "afternoon", "afternoon", "evening", "evening"]);
  });
});

