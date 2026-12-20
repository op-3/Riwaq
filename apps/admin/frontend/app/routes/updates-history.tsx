import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Badge, Card, IconTile, StateMessage, Table } from "@riwaq/ui";
import empty from "@riwaq/assets/illustrations/empty-list.svg";
import { NoAgent, Stale, steady, useAgentNames } from "../components/monitoring-parts";
import { UPDATE_KINDS, UpdateResult, UpdatesTop } from "../components/updates-parts";
import { api, type Operation, type UpdatesView } from "../lib/api";
import type { Route } from "./+types/updates-history";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return steady("updates-history", async () => {
    const view = await api.get<UpdatesView>("/updates", undefined, request.signal);
    if (view.agent.state !== "connected") return { view, items: [] as Operation[] };
    const lists = await Promise.all(UPDATE_KINDS.map((kind) => api.get<{ items: Operation[] }>("/agent/operations", { kind, limit: 100 }, request.signal)));
    return { view, items: lists.flatMap((l) => l.items).sort((a, b) => b.createdAt.localeCompare(a.createdAt)) };
  }, request.signal);
}

export default function UpdatesHistory({ loaderData: { data: { view, items }, stale } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const names = useAgentNames();
  return (
    <>
      <title>{`${t("updates.tabs.history")} · Riwaq Admin`}</title>
      <UpdatesTop />
      <Stale stale={stale} />
      {view.agent.state !== "connected" ? <Card><NoAgent agent={view.agent} /></Card> : (
        <Table<Operation, string> label={t("updates.tabs.history")} rows={items} rowKey={(o) => o.id}
          empty={<StateMessage art={empty} title={t("updates.noHistory")}>{t("updates.noHistoryHint")}</StateMessage>}
          columns={[
            { key: "v", header: t("updates.version"), cell: (o) => (
              <span className="flex items-center gap-12"><IconTile icon="package" size={36} />
                <span><span className="block font-medium"><bdi dir="ltr">{o.params?.version ?? "–"}</bdi></span><span className="block text-caption text-muted">{format.date(o.createdAt)}</span></span>
              </span>
            ) },
            { key: "source", header: t("updates.source"), cell: (o) => o.kind === "release.import" ? <Badge tone="dark">{t("updates.sources.offline")}</Badge> : <Badge tone="info">{t("updates.sources.update")}</Badge> },
            { key: "result", header: t("updates.result"), cell: (o) => <UpdateResult op={o} /> },
            { key: "took", header: t("updates.took"), secondary: true, cell: (o) => o.endedAt ? names.took(o.startedAt ?? o.createdAt, o.endedAt) : "–" },
            { key: "by", header: t("updates.by"), secondary: true, cell: (o) => o.actor.name || t("updates.byAgent") },
            { key: "log", header: <span className="sr-only">{t("updates.log")}</span>, cell: (o) => <Link className="font-medium underline" to={o.kind === "update.apply" ? `/updates/operations/${o.id}` : `/monitoring/agent/operations/${o.id}`}>{t("updates.log")}</Link> },
          ]} />
      )}
    </>
  );
}
