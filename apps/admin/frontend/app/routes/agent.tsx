import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Card, IconTile, Progress } from "@riwaq/ui";
import { AgentTop, NoAgent, OperationState, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { api, type AgentView, type Operation } from "../lib/api";
import type { Route } from "./+types/agent";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("agent", async () => {
    const view = await api.get<AgentView>("/agent", undefined, request.signal);
    const recent = view.agent.state === "connected" ? (await api.get<{ items: Operation[] }>("/agent/operations", { limit: 5 }, request.signal)).items : [];
    return { view, recent };
  }, request.signal);
}

export default function Agent({ loaderData: { data: { view, recent }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  useRefresh(view.running ? 2000 : 10_000);
  const a = view.agent, now = view.running;
  const done = now ? now.steps.filter((s) => s.state === "done").length : 0;
  const step = now?.steps.find((s) => s.state === "running");
  return (
    <>
      <title>{`${t("monitor.agentName")} · Riwaq Admin`}</title>
      <AgentTop />
      <Stale stale={stale} />
      {a.state !== "connected" ? <Card><NoAgent agent={a} /></Card> : (
        <div className="grid items-start gap-16 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.6fr)]">
          <Card dark className="p-28">
            <IconTile icon="bot" tone="strong" size={44} />
            <h2 className="mt-16 text-section">{t("monitor.looksAfter")}</h2>
            <p className="mt-4 text-small text-on-dark-muted">{t("monitor.builtIn")}</p>
            <dl className="mt-24 grid grid-cols-2 gap-16">
              <div><dt className="text-caption text-on-dark-muted">{t("about.version")}</dt><dd className="mt-2 font-medium"><bdi dir="ltr">{a.version}</bdi></dd></div>
              <div><dt className="text-caption text-on-dark-muted">{t("monitor.runningSince")}</dt><dd className="mt-2 font-medium">{a.startedAt ? format.dateTime(a.startedAt) : ""}</dd></div>
            </dl>
          </Card>
          <div className="grid gap-16">
            <Card title={t("monitor.now")}>
              {now ? (
                <div>
                  <div className="flex items-center justify-between gap-12">
                    <Link to={`/monitoring/agent/operations/${now.id}`} className="font-medium hover:underline"><bdi>{names.operation(now)}</bdi></Link>
                    <span className="text-small text-muted">{t("monitor.stepOf", { n: format.number(Math.min(done + 1, now.steps.length)), total: format.number(now.steps.length) })}</span>
                  </div>
                  <Progress className="mt-12" tone="lav" label={names.operation(now)} value={now.steps.length ? (done / now.steps.length) * 100 : 0} />
                  <p className="mt-10 text-small text-muted">{step ? names.step(step.name) : t("monitor.states.waiting")} · <bdi>{now.actor.name}</bdi></p>
                </div>
              ) : <p className="text-small text-muted">{t("monitor.idle")}</p>}
            </Card>
            <Card title={t("monitor.recent")} action={<ButtonLink kind="ghost" to="/monitoring/agent/operations">{t("monitor.all")}</ButtonLink>}>
              {recent.length === 0 ? <p className="text-small text-muted">{t("monitor.noOperations")}</p> : (
                <ul className="divide-y divide-line">
                  {recent.map((o) => (
                    <li key={o.id} className="flex items-center justify-between gap-12 py-10 first:pt-0 last:pb-0">
                      <div className="min-w-0">
                        <Link to={`/monitoring/agent/operations/${o.id}`} className="block truncate font-medium hover:underline"><bdi>{names.operation(o)}</bdi></Link>
                        <p className="truncate text-caption text-muted">{format.ago(o.createdAt)} · <bdi>{o.actor.name}</bdi></p>
                      </div>
                      <OperationState state={o.state} />
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          </div>
        </div>
      )}
      <p className="mt-16 text-small text-muted">{t("monitor.notYet")}</p>
    </>
  );
}
