import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { ButtonLink, Card, IconTile, StateMessage, Table, TwoLine } from "@riwaq/ui";
import { AgentTop, NoAgent, OperationState, Stale, steady, useAgentNames, useRefresh } from "../components/monitoring-parts";
import { api, type AgentView, type Operation } from "../lib/api";
import type { Route } from "./+types/agent-operations";

const PAGE = 50;

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const before = new URL(request.url).searchParams.get("before") ?? undefined;
  return steady(`operations:${before ?? ""}`, async () => {
    const view = await api.get<AgentView>("/agent", undefined, request.signal);
    const items = view.agent.state === "connected" ? (await api.get<{ items: Operation[] }>("/agent/operations", { limit: PAGE, before }, request.signal)).items : [];
    return { view, items, before };
  }, request.signal);
}

export default function AgentOperations({ loaderData: { data: { view, items, before }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  useRefresh(view.running ? 2000 : 15_000);
  const last = items[items.length - 1];
  return (
    <>
      <title>{`${t("monitor.operations")} · Riwaq Admin`}</title>
      <AgentTop />
      <Stale stale={stale} />
      {view.agent.state !== "connected" ? <Card><NoAgent agent={view.agent} /></Card> : (
        <>
          <Table label={t("monitor.operations")} rows={items} rowKey={(o) => o.id}
            empty={<StateMessage art={empty} title={t("monitor.noOperations")}>{t("monitor.noOperationsHint")}</StateMessage>}
            columns={[
              { key: "what", header: t("monitor.operation"), className: "max-md:w-full max-md:max-w-0", cell: (o) => (
                <TwoLine lead={<IconTile icon={o.state === "failed" ? "circle-x" : "rotate-ccw"} tone={o.state === "failed" ? "bad" : "lav"} size={38} />}
                  title={<Link to={`/monitoring/agent/operations/${o.id}`} className="hover:underline"><bdi>{names.operation(o)}</bdi></Link>} sub={<bdi>{o.actor.name}</bdi>} />) },
              { key: "result", header: t("monitor.result"), cell: (o) => <OperationState state={o.state} /> },
              { key: "took", header: t("monitor.took"), secondary: true, cell: (o) => <span className="whitespace-nowrap text-muted">{o.endedAt ? names.took(o.startedAt, o.endedAt) : ""}</span> },
              { key: "started", header: t("monitor.started"), secondary: true, cell: (o) => <span className="whitespace-nowrap text-muted">{format.when(o.createdAt)}</span> },
            ]} />
          {(before || items.length === PAGE) && (
            <div className="mt-16 flex justify-end gap-10">
              {before && <ButtonLink kind="secondary" to="/monitoring/agent/operations">{t("monitor.newest")}</ButtonLink>}
              {items.length === PAGE && last && <ButtonLink kind="secondary" to={`/monitoring/agent/operations?before=${last.id}`}>{t("monitor.older")}</ButtonLink>}
            </div>
          )}
          <p className="mt-16 text-small text-muted">{t("monitor.kept")}</p>
        </>
      )}
    </>
  );
}
