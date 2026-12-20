import { describe, expect, it } from "vitest";
import { kindOf } from "./kinds";

describe("kindOf", () => {
  it("names a file by its type", () => {
    expect(kindOf({ kind: "file", mime: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" }).key).toBe("spreadsheet");
    expect(kindOf({ kind: "file", mime: "application/pdf" }).key).toBe("pdf");
    expect(kindOf({ kind: "file", mime: "text/csv" }).key).toBe("spreadsheet");
    expect(kindOf({ kind: "file", mime: "text/plain" }).key).toBe("text");
    expect(kindOf({ kind: "file", mime: "image/png" }).key).toBe("image");
    expect(kindOf({ kind: "file", mime: "application/octet-stream" }).key).toBe("other");
  });
  it("draws a folder as a folder whatever its type says", () => {
    expect(kindOf({ kind: "folder", mime: "" }).key).toBe("folder");
  });
});
