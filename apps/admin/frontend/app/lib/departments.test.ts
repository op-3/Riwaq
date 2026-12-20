import { expect, it } from "vitest";
import type { Department } from "./api";
import { departmentTree, flatten, fold } from "./departments";

const d = (id: string, parentId: string | null): Department => ({ id, parentId, nameEn: id, nameAr: id, managerId: null, managerName: "", quotaBytes: null, people: 0, children: 0 });

it("orders parents before children and keeps departments whose parent is hidden", () => {
  const flat = flatten(departmentTree([d("b1", "b"), d("a", null), d("b", null), d("x", "hidden"), d("b2", "b1")]));
  expect(flat.map((n) => `${n.id}${n.level}`)).toEqual(["a1", "b1", "b12", "b23", "x1"]);
});

it("ignores Arabic marks and letter forms", () => {
  expect(fold("الإدارةُ")).toBe(fold("الاداره"));
  expect(fold("Finance ")).toBe("finance");
});
