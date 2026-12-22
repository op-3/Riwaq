import { useId, type ReactNode } from "react";
import { cx } from "./cx";
import { Icon, type IconName } from "./icon";

export type Tone = "neutral" | "ok" | "warn" | "bad" | "info" | "dark";
const BADGE: Record<Tone, [string, string]> = {
  neutral: ["bg-canvas text-muted", "bg-faint"],
  ok: ["bg-ok-bg text-ok", "bg-ok-dot"],
  warn: ["bg-warn-bg text-warn", "bg-warn-dot"],
  bad: ["bg-bad-bg text-bad", "bg-bad-dot"],
  info: ["bg-lav-soft text-violet", "bg-lav-deep"],
  dark: ["bg-ink text-on-dark", "bg-lav-deep"],
};
export function Badge({ tone = "neutral", children }: { tone?: Tone; children: ReactNode }) {
  const [box, dot] = BADGE[tone];
  return (
    <span className={cx("inline-flex h-24 shrink-0 items-center gap-6 rounded-pill px-10 text-caption whitespace-nowrap", box)}>
      <span aria-hidden className={cx("size-6 rounded-pill", dot)} />{children}
    </span>
  );
}

const AVATAR_TONES = ["bg-lav", "bg-blush", "bg-pink", "bg-lav-soft", "bg-line"];
/** A person's photo, or their initials. Sample people from the design are never shipped. */
export function Avatar({ name, src, size = 32, className }: { name: string; src?: string | null; size?: number; className?: string }) {
  const words = name.trim().split(/\s+/);
  const initials = [words[0], words.length > 1 ? words.at(-1) : ""].map((w) => [...(w ?? "")][0] ?? "").join(/[\u0600-\u06ff]/.test(name) ? "\u200c" : "");
  const tone = AVATAR_TONES[[...name].reduce((n, c) => n + c.codePointAt(0)!, 0) % AVATAR_TONES.length];
  return src
    ? <img src={src} alt="" width={size} height={size} loading="lazy" className={cx("shrink-0 rounded-pill object-cover", className)} style={{ width: size, height: size }} />
    : <span aria-hidden className={cx("inline-flex shrink-0 items-center justify-center rounded-pill font-medium uppercase text-ink", tone, className)} style={{ width: size, height: size, fontSize: size * 0.36 }}>{initials}</span>;
}

export function AvatarStack({ people, max = 4 }: { people: { name: string; photo?: string | null }[]; max?: number }) {
  return <span className="flex">{people.slice(0, max).map((p, i) => <Avatar key={i} name={p.name} src={p.photo} size={26} className={cx("ring-2 ring-surface", i > 0 && "-ms-8")} />)}</span>;
}

export function IconTile({ icon, tone = "lav", size = 36 }: { icon: IconName; tone?: "lav" | "blush" | "strong" | "neutral" | "warn" | "bad" | "ok"; size?: number }) {
  const t = { lav: "bg-lav-soft text-text", blush: "bg-blush text-text", strong: "bg-lav text-text", neutral: "bg-canvas text-text", warn: "bg-warn-bg text-warn", bad: "bg-bad-bg text-bad", ok: "bg-ok-bg text-ok" }[tone];
  return <span aria-hidden className={cx("inline-flex shrink-0 items-center justify-center rounded-md", t)} style={{ width: size, height: size }}><Icon name={icon} size={Math.round(size / 2)} /></span>;
}

export function Card({ title, action, children, className, dark }: { title?: ReactNode; action?: ReactNode; children?: ReactNode; className?: string; dark?: boolean }) {
  const id = useId();
  return (
    // Named by its heading, so it can be found as a region.
    <section aria-labelledby={title ? id : undefined} className={cx("min-w-0 rounded-lg p-20", dark ? "bg-ink text-on-dark" : "bg-surface", className)}>
      {(title || action) && <header className="mb-14 flex min-h-24 items-center justify-between gap-12"><h2 id={id} className="text-card">{title}</h2>{action}</header>}
      {children}
    </section>
  );
}

export function StatTile({ label, value, note, children }: { label: string; value: ReactNode; note?: ReactNode; children?: ReactNode }) {
  return (
    <section className="min-w-0 rounded-lg bg-surface p-20">
      <h3 className="text-small text-muted">{label}</h3>
      <p className="mt-6 text-number-md">{value}</p>
      {note && <p className="mt-6 text-caption text-muted">{note}</p>}
      {children && <div className="mt-8">{children}</div>}
    </section>
  );
}

// The text decides at which end it is cut off. The page decides which side it is aligned to.
const LINE = "block truncate [html[dir=ltr]_&]:text-left [html[dir=rtl]_&]:text-right";

/** Two-line cell: a name with a quieter line below it. */
export function TwoLine({ title, sub, lead }: { title: ReactNode; sub?: ReactNode; lead?: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-12">
      {lead}
      <span className="min-w-0"><span dir="auto" className={cx(LINE, "text-small font-medium")}>{title}</span>{sub && <span dir="auto" className={cx(LINE, "text-caption text-muted")}>{sub}</span>}</span>
    </span>
  );
}

export function SettingRow({ title, hint, children }: { title: ReactNode; hint?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-16 border-b border-line py-16 first:pt-0 last:border-0 last:pb-0">
      <div className="min-w-0"><p className="text-small font-medium">{title}</p>{hint && <p className="text-small text-muted">{hint}</p>}</div>
      {children}
    </div>
  );
}

export function DataList({ rows }: { rows: [ReactNode, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-16 gap-y-10 text-small">
      {rows.map(([k, v], i) => <div key={i} className="contents"><dt className="text-muted">{k}</dt><dd className="min-w-0 break-words"><bdi>{v}</bdi></dd></div>)}
    </dl>
  );
}

export function Progress({ value, tone, label, className }: { value: number; tone?: "ink" | "bad" | "lav"; label: string; className?: string }) {
  const v = Math.min(100, Math.max(0, value));
  const color = { ink: "bg-ink", bad: "bg-bad-dot", lav: "bg-lav-deep" }[tone ?? (v >= 90 ? "bad" : "ink")];
  return (
    <div role="progressbar" aria-label={label} aria-valuenow={Math.round(v)} aria-valuemin={0} aria-valuemax={100} className={cx("h-6 w-full overflow-hidden rounded-pill bg-line", className)}>
      <div className={cx("h-full rounded-pill transition-[width]", color)} style={{ width: `${v}%` }} />
    </div>
  );
}

export function Alert({ tone = "info", title, children, action }: { tone?: "info" | "ok" | "warn" | "bad"; title: ReactNode; children?: ReactNode; action?: ReactNode }) {
  const [box, color, icon] = ({ info: ["bg-lav-soft", "text-violet", "info"], ok: ["bg-ok-bg", "text-ok", "circle-check"], warn: ["bg-warn-bg", "text-warn", "triangle-alert"], bad: ["bg-bad-bg", "text-bad", "circle-alert"] } as const)[tone];
  return (
    <div role={tone === "bad" ? "alert" : "status"} className={cx("flex items-center gap-14 rounded-lg px-16 py-14", box)}>
      <Icon name={icon} size={20} className={color} />
      <div className="min-w-0 flex-1"><p className="text-body font-medium">{title}</p>{children && <div className="text-small">{children}</div>}</div>
      {action}
    </div>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <span aria-hidden className={cx("skeleton block rounded-sm", className)} />;
}

/** An illustration with a title. `page`: it is all the page says, so its title is the page's heading. */
export function StateMessage({ art, title, children, actions, page }: { art: string; title: string; children?: ReactNode; actions?: ReactNode; page?: boolean }) {
  const Title = page ? "h1" : "h2";
  return (
    <div className="flex flex-col items-center px-24 py-64 text-center">
      <img src={art} alt="" width={180} height={180} />
      <Title className="mt-28 text-section">{title}</Title>
      {children && <p className="mt-6 max-w-420 text-body text-muted">{children}</p>}
      {actions && <div className="mt-20 flex flex-wrap justify-center gap-10">{actions}</div>}
    </div>
  );
}

export function Stepper({ steps, current, failed }: { steps: string[]; current: number; failed?: boolean }) {
  return (
    <ol className="flex flex-col">
      {steps.map((label, i) => {
        const done = i < current, active = i === current;
        return (
          <li key={label} aria-current={active ? "step" : undefined} className="relative flex items-start gap-12 pb-22 last:pb-0">
            {i < steps.length - 1 && <span aria-hidden className={cx("absolute start-12 top-26 bottom-0 w-2", done ? "bg-ink" : "bg-line")} />}
            <span className={cx("flex size-26 shrink-0 items-center justify-center rounded-pill text-caption font-medium",
              done ? "bg-ink text-on-dark" : active && failed ? "bg-bad text-on-dark" : active ? "bg-lav text-violet" : "bg-surface text-muted ring-2 ring-inset ring-line")}>
              {done ? <Icon name="check" size={14} /> : active && failed ? <Icon name="x" size={14} /> : i + 1}
            </span>
            <span className={cx("pt-3 text-small", active ? "font-medium" : !done && "text-muted")}>{label}</span>
          </li>
        );
      })}
    </ol>
  );
}
