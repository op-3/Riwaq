import type { Department } from "./api";

export type Node = Department & { level: number; below: Node[] };

/** The tree that this person may see. A department whose parent is hidden from them becomes a root. */
export function departmentTree(all: Department[]): Node[] {
  const known = new Set(all.map((d) => d.id));
  const build = (parent: string | null, level: number): Node[] =>
    all.filter((d) => (parent ? d.parentId === parent : !d.parentId || !known.has(d.parentId))).map((d) => ({ ...d, level, below: build(d.id, level + 1) }));
  return build(null, 1);
}

/** Parents before children, so a list reads like the tree. */
export const flatten = (nodes: Node[]): Node[] => nodes.flatMap((n) => [n, ...flatten(n.below)]);

/** Same folding as riwaq_fold in the database: case, Arabic marks and letter forms do not matter. */
export const fold = (s: string) =>
  s.toLowerCase().replace(/[\u064B-\u065F\u0670\u0640]/g, "").replace(/[أإآٱ]/g, "ا").replace(/ى/g, "ي").replace(/ة/g, "ه").trim();
