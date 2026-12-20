export type Change = { key: string; before: string | null; after: string | null };

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown) => (v === null || v === undefined || v === "" ? null : typeof v === "object" ? JSON.stringify(v) : String(v));
const HIDDEN = new Set(["id", "createdAt", "updatedAt"]);

/** Groups of settings are compared one by one: { password: { history: 5 } } becomes "password.history". */
const flat = (v: unknown, prefix = ""): Record<string, unknown> => !isRecord(v) ? {} : Object.fromEntries(Object.entries(v).flatMap(([k, x]) => (isRecord(x) ? Object.entries(flat(x, `${prefix}${k}.`)) : [[`${prefix}${k}`, x]])));

/** What differs between two audit snapshots. A new record has no "before", so only its filled fields count. */
export function changes(before: unknown, after: unknown): Change[] {
  const a = flat(before), b = flat(after);
  return [...new Set([...Object.keys(a), ...Object.keys(b)])]
    .filter((key) => !HIDDEN.has(key))
    .map((key) => ({ key, before: text(a[key]), after: text(b[key]) }))
    .filter((c) => c.before !== c.after);
}
