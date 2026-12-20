import { useI18n } from "@riwaq/i18n";
import { Icon, cx } from "@riwaq/ui";
import type { Operation } from "../lib/api";
import { useAgentNames } from "./monitoring-parts";

/** A step's name for this kind of operation, then the Agent's general name for it, then the name itself. */
export function useStepName(kind: string) {
  const { t } = useI18n();
  const names = useAgentNames();
  return (name: string) => { const k = `ops.${kind.replace(".", "_")}.${name}`, v = t(k); return v === k ? names.step(name) : v; };
}

export function OperationSteps({ o }: { o: Operation }) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const step = useStepName(o.kind);
  return (
    <ol className="flex flex-col">
      {o.steps.map((s, i) => (
        <li key={s.name} aria-current={s.state === "running" ? "step" : undefined} className="relative flex items-start gap-12 pb-22 last:pb-0">
          {i < o.steps.length - 1 && <span aria-hidden className={cx("absolute start-12 top-26 bottom-0 w-2", s.state === "done" ? "bg-ink" : "bg-line")} />}
          <span className={cx("flex size-26 shrink-0 items-center justify-center rounded-pill text-caption font-medium",
            s.state === "done" ? "bg-ink text-on-dark" : s.state === "failed" ? "bg-bad text-on-dark" : s.state === "running" ? "bg-lav text-violet" : "bg-surface text-muted ring-2 ring-inset ring-line")}>
            {s.state === "done" ? <Icon name="check" size={14} /> : s.state === "failed" ? <Icon name="x" size={14} /> : format.number(i + 1)}
          </span>
          <div className="min-w-0 flex-1 pt-3">
            <p className={cx("text-small", s.state === "waiting" ? "text-muted" : "font-medium")}>{step(s.name)}<span className="sr-only"> · {t(`monitor.states.${s.state}`)}</span></p>
            {s.endedAt && <p className="text-caption text-muted">{names.took(s.startedAt, s.endedAt)}</p>}
          </div>
        </li>
      ))}
    </ol>
  );
}

export function OperationLog({ o }: { o: Operation }) {
  const { t, format } = useI18n();
  return (
    <section aria-label={t("monitor.log")} className="rounded-lg bg-ink p-20 text-on-dark">
      <h2 className="mb-12 text-card">{t("monitor.log")}</h2>
      {(o.log ?? []).length === 0 ? <p className="text-small text-on-dark-muted">{t("monitor.noLog")}</p> : (
        <ol dir="ltr" className="grid gap-6 text-small">
          {(o.log ?? []).map((l, i) => (
            <li key={i} className="grid grid-cols-[auto_auto_1fr] gap-12">
              <time dateTime={l.at} className="tabular-nums text-on-dark-muted">{format.time(l.at)}</time>
              <span className={cx("uppercase", l.level === "error" ? "text-bad-dot" : l.level === "warn" ? "text-warn-dot" : "text-on-dark-muted")}>{l.level}</span>
              <span className="min-w-0 break-words">{l.text}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

/** Where a running operation is: the step, how many are done, and a share of the whole. */
export function progressOf(o: Operation) {
  const done = o.steps.filter((s) => s.state === "done").length;
  return { done, current: o.steps.find((s) => s.state === "running" || s.state === "failed"), percent: o.state === "done" ? 100 : (done / Math.max(1, o.steps.length)) * 100 };
}
