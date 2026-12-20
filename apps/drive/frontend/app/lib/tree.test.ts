import { beforeEach, describe, expect, it, vi } from "vitest";

const made: { parentId: string | null; name: string }[] = [];
vi.mock("./api", () => ({
  api: {
    post: vi.fn(async (_path: string, body: { parentId: string | null; name: string }) => {
      made.push(body);
      return { id: `id-${made.length}`, name: body.name };
    }),
  },
}));

const { placeFiles } = await import("./tree");
const file = (name: string) => new File(["x"], name);

describe("placeFiles", () => {
  beforeEach(() => { made.length = 0; });

  it("makes each folder of a dropped tree once, under its parent", async () => {
    const out = await placeFiles([
      { file: file("a.pdf"), path: "Reports/a.pdf" },
      { file: file("b.pdf"), path: "Reports/2026/b.pdf" },
      { file: file("c.pdf"), path: "Reports/2026/c.pdf" },
    ], "top", "Top");
    expect(made).toEqual([
      { parentId: "top", name: "Reports", conflict: "rename" },
      { parentId: "id-1", name: "2026", conflict: "rename" },
    ]);
    expect(out.map((o) => [o.file.name, o.folderId, o.folderName])).toEqual([
      ["a.pdf", "id-1", "Reports"], ["b.pdf", "id-2", "2026"], ["c.pdf", "id-2", "2026"],
    ]);
  });

  it("puts loose files in the target folder without making any", async () => {
    const out = await placeFiles([{ file: file("a.txt"), path: "a.txt" }], null, null);
    expect(made).toEqual([]);
    expect(out[0]).toMatchObject({ folderId: null, folderName: null });
  });
});
