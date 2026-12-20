import complete from "@riwaq/assets/illustrations/update-complete.svg";
import { useState } from "react";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, Card, DataList, PageTitle, Progress, StateMessage } from "@riwaq/ui";
import { Header } from "../components/header";
import { OperationLog, OperationSteps, progressOf, useStepName } from "../components/operation-parts";
import { Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { ConfirmUpdate, UpdateResult, useUpdatesMay } from "../components/updates-parts";
import { api, type Operation, type UpdatesView } from "../lib/api";
import type { Route } from "./+types/update-run";

/**
 * Follows an update or an offline import. During an update Admin itself is stopped for a few minutes: the page
 * keeps what it showed last, says so, and asks again until Admin answers (see steady).
 */
export function clientLoader({ params, request }: Route.ClientLoaderArgs) {
  return steady(`update:${params.id}`, async () => {
    const op = await api.get<Operation>(`/agent/operations/${params.id}`, undefined, request.signal);
    const view = op.kind === "release.import" && op.state === "done" ? await api.get<UpdatesView>("/updates", undefined, request.signal) : null;
    return { op, installed: view?.installed?.version ?? null, busy: Boolean(view?.running) };
  }, request.signal);
}

export default function UpdateRun({ loaderData: { data: { op: o, installed, busy }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  const may = useUpdatesMay()("change");
  const [asking, setAsking] = useState(false);
  const open = o.state === "waiting" || o.state === "running";
  useRefresh(open ? 2000 : 60_000);
  const imported = o.kind === "release.import";
  const version = imported ? o.steps.find((s) => s.name === "finish")?.detail : o.params?.version;
  const from = imported ? undefined : o.steps.find((s) => s.name === "check")?.detail;
  const failKey = `updates.failures.${o.failure?.code ?? ""}`, failText = t(failKey);
  const { done, current, percent } = progressOf(o);
  const step = useStepName(o.kind);
  const title = imported ? t("updates.importTitle") : t("updates.runTitle", { version: version ?? "" });
  return (
    <>
      <title>{`${title} · Riwaq Admin`}</title>
      <Header><PageTitle title={title} parent={{ to: "/updates", label: t("updates.title") }} badge={<UpdateResult op={o} />} /></Header>
      <Stale stale={stale} />
      <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,2.2fr)]">
        <Card>
          {from && <p dir="ltr" className="mb-16 text-card tabular-nums">{from} → {version}</p>}
          <OperationSteps o={o} />
        </Card>
        <div className="flex flex-col gap-16">
          {o.state === "done" ? (
            <Card>
              <StateMessage art={complete} title={imported ? t("updates.importDone", { version: version ?? "" }) : t("updates.doneTitle", { version: version ?? "" })}
                actions={imported && may && version && version !== installed && !busy ? <Button icon="arrow-up" onClick={() => setAsking(true)}>{t("updates.installNow")}</Button> : undefined}>
                {imported ? t("updates.importDoneHint") : t("updates.doneHint")}
              </StateMessage>
            </Card>
          ) : o.state === "failed" ? (
            <Alert tone={o.failure?.code === "rolled_back" ? "warn" : "bad"} title={failText === failKey ? t("updates.failures.other") : failText}>
              <bdi>{o.failure?.detail}</bdi>
            </Alert>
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
              {!imported && <div className="mt-16"><Alert tone="info" title={t("updates.goingOffline")}>{t("updates.goingOfflineHint")}</Alert></div>}
            </Card>
          )}
          <Card>
            <DataList rows={[
              [t("monitor.askedBy"), o.actor.name || t("updates.byAgent")],
              [t("monitor.started"), format.dateTime(o.createdAt)],
              ...(o.endedAt ? [[t("monitor.took"), names.took(o.startedAt ?? o.createdAt, o.endedAt)] as [string, string]] : []),
            ]} />
          </Card>
          <OperationLog o={o} />
        </div>
      </div>
      {asking && version && <ConfirmUpdate version={version} from={installed ?? undefined} onClose={() => setAsking(false)} />}
    </>
  );
}
