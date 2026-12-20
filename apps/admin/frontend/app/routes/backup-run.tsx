import restored from "@riwaq/assets/illustrations/restore-complete.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Card, DataList, PageTitle, Progress, StateMessage } from "@riwaq/ui";
import { Header } from "../components/header";
import { OperationState, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { OperationLog, OperationSteps, progressOf, useStepName } from "../components/operation-parts";
import { api, type Operation } from "../lib/api";
import type { Route } from "./+types/backup-run";

/** Follows a backup, a restore or a deletion. A restore stops Admin for a while: the page waits for it (see steady). */
export function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  return steady(`backup-op:${params.id}`, () => api.get<Operation>(`/agent/operations/${params.id}`, undefined, request.signal), request.signal);
}

export default function BackupRun({ loaderData: { data: o, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const step = useStepName(o.kind);
  const open = o.state === "waiting" || o.state === "running";
  useRefresh(open ? 2000 : 60_000);
  const { done, current, percent } = progressOf(o);
  const restoring = o.kind === "backup.restore";
  const title = names.operation(o);
  const made = restoring ? undefined : o.steps.find((s) => s.name === "verify")?.detail;
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <Header><PageTitle title={title} parent={{ to: "/backup", label: t("backup.title") }} badge={<OperationState state={o.state} />} /></Header>
      <Stale stale={stale} />
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,2.2fr)]">
        <Card><OperationSteps o={o} /></Card>
        <div className="flex flex-col gap-16">
          {o.state === "done" ? (
            restoring ? <Card><StateMessage art={restored} title={t("backup.restoredTitle")}>{t("backup.restoredHint")}</StateMessage></Card>
              : <Alert tone="ok" title={t(o.kind === "backup.delete" ? "backup.deletedTitle" : "backup.madeTitle")} action={made ? <Link className="text-small font-medium" to={`/backup/${made}`}>{t("backup.details")}</Link> : undefined} />
          ) : o.state === "failed" ? (
            <Alert tone="bad" title={o.failure ? names.failure(o.failure) : t("monitor.states.failed")}><bdi>{o.failure?.detail}</bdi></Alert>
          ) : (
            <Card>
              <div className="flex items-start justify-between gap-16">
                <div>
                  <h2 className="text-section">{current ? step(current.name) : t("monitor.states.waiting")}</h2>
                  <p className="text-small text-muted">{t("updates.stepOf", { n: format.number(done + 1), total: format.number(o.steps.length) })}</p>
                </div>
                <p className="text-number tabular-nums">{format.percent(percent / 100)}</p>
              </div>
              <Progress className="mt-16" tone="lav" value={percent} label={t("updates.progress")} />
              {restoring && <div className="mt-16"><Alert tone="info" title={t("updates.goingOffline")}>{t("backup.restoreOfflineHint")}</Alert></div>}
            </Card>
          )}
          <Card>
            <DataList rows={[
              [t("monitor.askedBy"), o.actor.name || t("backup.schedule")],
              [t("monitor.started"), format.dateTime(o.createdAt)],
              ...(o.endedAt ? [[t("monitor.took"), names.took(o.startedAt ?? o.createdAt, o.endedAt)] as [string, string]] : []),
            ]} />
          </Card>
          <OperationLog o={o} />
        </div>
      </div>
    </>
  );
}
