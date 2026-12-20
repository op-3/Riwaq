import { useId } from "react";
import { cx } from "./cx";

export type Slice = { label: string; value: number; tone: "lav" | "ink" | "pink" | "rest" | "dim" };
const STROKE = { lav: "stroke-lav-deep", ink: "stroke-ink", pink: "stroke-pink", rest: "stroke-line", dim: "stroke-ink-3" }; // dim: the rest, on a dark card

export function Donut({ slices, label, children, size = 156 }: { slices: Slice[]; label: string; children?: React.ReactNode; size?: number }) {
  const total = slices.reduce((n, s) => n + s.value, 0) || 1;
  const shown = slices.filter((s) => s.value > 0);
  const gap = shown.length > 1 ? 0.8 : 0;
  let at = 0;
  return (
    <div className="relative mx-auto" style={{ width: size, height: size }}>
      <svg viewBox="0 0 42 42" role="img" aria-label={label} className="-rotate-90">
        {shown.length === 0 && <circle cx="21" cy="21" r="18" fill="none" strokeWidth="5" className="stroke-line" />}
        {shown.map((s) => {
          const share = (s.value / total) * 100, start = at;
          at += share;
          return <circle key={s.label} cx="21" cy="21" r="18" fill="none" strokeWidth="5" pathLength={100} className={STROKE[s.tone]} strokeDasharray={`${Math.max(0.4, share - gap)} 100`} strokeDashoffset={-start} />;
        })}
      </svg>
      <div className="absolute inset-0 flex flex-col items-center justify-center text-center">{children}</div>
    </div>
  );
}

export type Point = { at: number; value: number };

/** Time runs left to right in both languages. Gaps in the data stay gaps. */
export function AreaChart({ points, max, label, height = 110, stepMs }: { points: Point[]; max?: number; label: string; height?: number; stepMs: number }) {
  const id = useId();
  const W = 600, H = 100;
  const top = max ?? Math.max(1, ...points.map((p) => p.value)) * 1.15;
  const from = points[0]?.at ?? 0, span = Math.max(1, (points.at(-1)?.at ?? 1) - from);
  const runs: Point[][] = [];
  points.forEach((p, i) => { if (i === 0 || p.at - points[i - 1]!.at > stepMs * 2.5) runs.push([]); runs.at(-1)!.push(p); });
  const x = (p: Point) => ((p.at - from) / span) * W, y = (p: Point) => H - (Math.min(p.value, top) / top) * H;
  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={label} className="block w-full" style={{ height }}>
      {[0.2, 0.5, 0.8].map((f) => <line key={f} x1="0" x2={W} y1={H * f} y2={H * f} className="stroke-line" vectorEffect="non-scaling-stroke" />)}
      {runs.map((run, i) => {
        const line = run.map((p, j) => `${j ? "L" : "M"}${x(p).toFixed(1)} ${y(p).toFixed(1)}`).join("");
        return (
          <g key={`${id}${i}`}>
            <path d={`${line}L${x(run.at(-1)!)} ${H}L${x(run[0]!)} ${H}Z`} className="fill-lav-soft" />
            <path d={line} fill="none" strokeWidth="2" vectorEffect="non-scaling-stroke" strokeLinejoin="round" className="stroke-[#8e7fd0]" />
          </g>
        );
      })}
    </svg>
  );
}

export function Bars({ bars, label, height = 80, dark, highlight }: { bars: { label: string; value: number }[]; label: string; height?: number; dark?: boolean; highlight?: number }) {
  const max = Math.max(1, ...bars.map((b) => b.value));
  return (
    <div role="img" aria-label={`${label}: ${bars.map((b) => `${b.label} ${b.value}`).join(", ")}`} className="flex items-end gap-8" style={{ height: height + 24 }}>
      {bars.map((b, i) => (
        <div key={i} className="flex min-w-0 flex-1 flex-col items-center gap-8">
          <div title={`${b.label}: ${b.value}`} className={cx("w-full rounded-sm", i === highlight ? "bg-lav-deep" : dark ? "bg-ink-3" : "bg-lav-soft")} style={{ height: Math.max(4, (b.value / max) * height) }} />
          <span className={cx("text-caption leading-none", dark ? "text-on-dark-muted" : "text-muted")}>{b.label}</span>
        </div>
      ))}
    </div>
  );
}

/** One bar per interval. "none" means no measurement was taken, which is not the same as up. */
export function UptimeBars({ states, label }: { states: ("ok" | "warn" | "bad" | "none")[]; label: string }) {
  const tone = { ok: "bg-lav-deep", warn: "bg-warn-dot", bad: "bg-bad-dot", none: "bg-line" };
  return <div dir="ltr" role="img" aria-label={label} className="flex h-20 min-w-0 flex-1 gap-2">{states.map((s, i) => <span key={i} className={cx("min-w-0 flex-1 rounded-[2px]", tone[s])} />)}</div>;
}
