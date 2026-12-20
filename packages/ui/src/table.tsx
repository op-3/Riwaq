import type { ReactNode } from "react";
import { useI18n } from "@riwaq/i18n";
import { cx } from "./cx";
import { Skeleton } from "./display";
import { Checkbox } from "./form";

export type Column<R> = { key: string; header: ReactNode; cell: (row: R) => ReactNode; className?: string; /** Hidden on phones. */ secondary?: boolean };

type Selection<K> = { selected: Set<K>; onChange: (next: Set<K>) => void; label: (key: K) => string };

/** Table card with 60px rows. `flat` drops the card when it sits inside another card. */
export function Table<R, K extends string | number>({ label, columns, rows, rowKey, selection, loading, flat, empty }: {
  label: string; columns: Column<R>[]; rows: R[]; rowKey: (row: R) => K; selection?: Selection<K>; loading?: boolean; flat?: boolean; empty?: ReactNode;
}) {
  const { t } = useI18n();
  const keys = rows.map(rowKey);
  const chosen = selection ? keys.filter((k) => selection.selected.has(k)).length : 0;
  const toggle = (k: K, on: boolean) => { const next = new Set(selection!.selected); if (on) next.add(k); else next.delete(k); selection!.onChange(next); };
  const toggleAll = (on: boolean) => { const next = new Set(selection!.selected); for (const k of keys) if (on) next.add(k); else next.delete(k); selection!.onChange(next); };
  if (!loading && rows.length === 0 && empty) return <div className={flat ? "" : "rounded-lg bg-surface"}>{empty}</div>;
  return (
    <div className={cx("overflow-x-auto", !flat && "rounded-lg bg-surface")}>
      <table aria-label={label} aria-busy={loading} className="w-full text-small">
        <thead>
          <tr className="h-42 border-b border-line text-start text-caption text-muted">
            {selection && <th className="w-40 ps-20"><Checkbox hideLabel label={t("ui.selectAll")} checked={chosen > 0 && chosen === keys.length} mixed={chosen > 0 && chosen < keys.length} onChange={toggleAll} /></th>}
            {columns.map((c) => <th key={c.key} scope="col" className={cx("px-10 text-start font-normal first:ps-20 last:pe-20", c.secondary && "max-md:hidden", c.className)}>{c.header}</th>)}
          </tr>
        </thead>
        <tbody>
          {loading && rows.length === 0
            ? Array.from({ length: 6 }, (_, i) => <tr key={i} className="h-58 border-b border-line last:border-0"><td colSpan={columns.length + (selection ? 1 : 0)} className="px-20"><Skeleton className="h-14 w-full" /></td></tr>)
            : rows.map((row, i) => {
              const k = keys[i]!, on = selection?.selected.has(k);
              return (
                <tr key={k} aria-selected={selection ? on : undefined} className={cx("h-58 border-b border-line last:border-0", on && "bg-lav-soft")}>
                  {selection && <td className="ps-20"><Checkbox hideLabel label={selection.label(k)} checked={Boolean(on)} onChange={(v) => toggle(k, v)} /></td>}
                  {columns.map((c) => <td key={c.key} className={cx("px-10 py-8 first:ps-20 last:pe-20", c.secondary && "max-md:hidden", c.className)}>{c.cell(row)}</td>)}
                </tr>
              );
            })}
        </tbody>
      </table>
    </div>
  );
}

export function SelectionToolbar({ count, children, onClear }: { count: string; children: ReactNode; onClear: ReactNode }) {
  return <div role="toolbar" aria-label={count} className="mb-12 flex min-h-52 flex-wrap items-center gap-6 rounded-[26px] bg-ink py-7 ps-18 pe-8 text-small font-medium text-on-dark"><span className="me-12">{count}</span>{children}<span className="ms-auto flex gap-6">{onClear}</span></div>;
}
