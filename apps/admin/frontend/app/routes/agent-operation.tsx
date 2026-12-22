import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Card, DataList, Icon, PageTitle, cx } from "@riwaq/ui";
import { useAppNames } from "../components/apps-parts";
import { useStepName } from "../components/operation-parts";
import { Header } from "../components/header";
import { OperationState, Stale, requestKey, steady, useAgentNames, useRefresh, useWhole } from "../components/monitoring-parts";
import { api, type Operation } from "../lib/api";
import { useAction } from "../lib/use-action";
import type { Route } from "./+types/agent-operation";

export function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  return steady(`operation:${params.id}`, () => api.get<Operation>(`/agent/operations/${params.id}`, undefined, request.signal), request.signal);
}

export default function AgentOperation({ loaderData: { data: o, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames(), whole = useWhole(), apps = useAppNames(), step = useStepName(o.kind);
  const install = o.kind === "app.install", remove = o.kind === "app.remove";
  // An installation's failure is said in its own words; its earlier steps stay done, and a retry repeats them safely.
  const failureTitle = (f: { code: string; detail: string }) => {
    const k = `center.failures.${f.code}`, v = t(k);
    return install || remove ? (v === k ? f.detail : v) : names.failure(f);
  };
  const navigate = useNavigate();
  const { busy, run } = useAction();
  const [key] = useState(requestKey);
  const open = o.state === "waiting" || o.state === "running";
  useRefresh(open ? 1500 : 60_000);
  const retry = async () => {
    let next: Operation | undefined;
    if (await run(async () => { next = await api.post<Operation>(`/agent/operations/${o.id}/retry`, { key }); }, t("monitor.retried")) && next) void navigate(`/monitoring/agent/operations/${next.id}`);
  };
  const title = names.operation(o);
  const part = o.params?.app?.startsWith("meet-");
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <Header><PageTitle title={title} parent={{ to: "/monitoring/agent/operations", label: t("monitor.operations") }} badge={<OperationState state={o.state} />} /></Header>
      <Stale stale={stale} />
      {o.failure && (
        <div className="mb-16">
          <Alert tone="bad" title={failureTitle(o.failure)}
            action={whole("agent", "change") ? <Button kind="secondary" icon="rotate-ccw" loading={busy} onClick={() => void retry()}>{t("monitor.retry")}</Button> : undefined}>
            {t(install ? "center.failedHint" : remove ? "center.removeFailedHint" : "monitor.nothingElse")}
          </Alert>
        </div>
      )}
      {install && o.state === "done" && o.params?.app && (
        <div className="mb-16">
          <Alert tone="ok" title={t("center.done", { name: apps.app(o.params.app) })}
            action={part ? <ButtonLink kind="secondary" to="/apps/center">{t("center.title")}</ButtonLink> : <ButtonLink to={`/apps/${o.params.app}/access`}>{t("center.giveAccess")}</ButtonLink>}>
            {t(part ? "center.partDoneHint" : "center.doneHint")}
          </Alert>
        </div>
      )}
      {remove && o.state === "done" && o.params?.app && (
        <div className="mb-16">
          <Alert tone="ok" title={t("center.removed", { name: apps.app(o.params.app) })} action={<ButtonLink kind="secondary" to="/apps/center">{t("center.title")}</ButtonLink>}>
            {t(o.params.data === "delete" ? "center.removedDeleted" : "center.removedKept")}
          </Alert>
        </div>
      )}
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Card title={t("monitor.stepsTitle")}>
          <ol className="flex flex-col">
            {o.steps.map((s, i) => (
              <li key={s.name} aria-current={s.state === "running" ? "step" : undefined} className="relative flex items-start gap-12 pb-22 last:pb-0">
                {i < o.steps.length - 1 && <span aria-hidden className={cx("absolute start-12 top-26 bottom-0 w-2", s.state === "done" ? "bg-ink" : "bg-line")} />}
                <span className={cx("flex size-26 shrink-0 items-center justify-center rounded-pill text-caption font-medium",
                  s.state === "done" ? "bg-ink text-on-dark" : s.state === "failed" ? "bg-bad text-on-dark" : s.state === "running" ? "bg-lav text-violet" : "bg-surface text-muted ring-2 ring-inset ring-line")}>
                  {s.state === "done" ? <Icon name="check" size={14} /> : s.state === "failed" ? <Icon name="x" size={14} /> : format.number(i + 1)}
                </span>
                <div className="min-w-0 flex-1 pt-3">
                  <p className={cx("text-small", s.state === "running" || s.state === "failed" ? "font-medium" : s.state === "waiting" && "text-muted")}>
                    {step(s.name)}<span className="sr-only"> · {t(`monitor.states.${s.state}`)}</span>
                  </p>
                  {s.endedAt && <p className="text-caption text-muted">{names.took(s.startedAt, s.endedAt)}</p>}
                </div>
              </li>
            ))}
          </ol>
        </Card>
        <Card>
          <DataList rows={[
            [t("monitor.askedBy"), o.actor.name || t("monitor.agentName")],
            [t("monitor.started"), format.dateTime(o.createdAt)],
            ...(o.endedAt ? [[t("monitor.took"), names.took(o.startedAt ?? o.createdAt, o.endedAt)] as [string, string]] : []),
            ...(o.retryOf ? [[t("monitor.retryOf"), <Link key="r" to={`/monitoring/agent/operations/${o.retryOf}`} className="underline">{t("monitor.earlier")}</Link>] as [string, React.ReactNode]] : []),
          ]} />
        </Card>
      </div>
      <section aria-label={t("monitor.log")} className="mt-16 rounded-lg bg-ink p-20 text-on-dark">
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
        <p className="mt-14 text-caption text-on-dark-muted">{t("monitor.logHint")}</p>
      </section>
    </>
  );
}
