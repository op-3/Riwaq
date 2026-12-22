import { useState } from "react";
import { Link } from "react-router";
import { useI18n } from "@riwaq/i18n";
import { Alert, Button, ButtonLink, Card, Icon, Progress, StatTile, StateMessage, Table } from "@riwaq/ui";
import emptyList from "@riwaq/assets/illustrations/empty-list.svg";
import { MeetProblem, MeetTop, ServerBadge, serverState, useMayMeet, useSpeed } from "../components/meet-parts";
import { useRefresh } from "../components/monitoring-parts";
import { EditServer, ServerEvents } from "../components/server-parts";
import { api } from "../lib/api";
import { fromMeet, type Activity, type Balancing, type Server } from "../lib/meet";
import type { Route } from "./+types/meet-servers";

export function clientLoader({ request: { signal } }: Route.ClientLoaderArgs) {
  return fromMeet(async () => {
    const [servers, balancing, activity] = await Promise.all([
      api.get<{ items: Server[] }>("/meet/servers", undefined, signal), api.get<Balancing>("/meet/balancing", undefined, signal), api.get<Activity>("/meet/servers/all/activity", undefined, signal),
    ]);
    return { servers: servers.items, groups: balancing.groups, events: activity.events };
  });
}

export default function MeetServers({ loaderData: { data, problem } }: Route.ComponentProps) {
  const { t, format } = useI18n();
  const may = useMayMeet();
  useRefresh(10_000);
  const [add, setAdd] = useState(false);
  if (!data) return (<><title>{`${t("meet.servers")} · Riwaq Admin`}</title><MeetTop title={t("meet.servers")} /><MeetProblem problem={problem} /></>);
  const { servers, groups, events } = data;
  const taking = servers.filter((s) => s.state === "active" && s.health?.up);
  const people = taking.reduce((n, s) => n + (s.health?.people ?? 0), 0), room = taking.reduce((n, s) => n + s.maxPeople, 0);
  const down = servers.filter((s) => serverState(s).key === "down");
  return (
    <>
      <title>{`${t("meet.servers")} · Riwaq Admin`}</title>
      <MeetTop title={t("meet.servers")} />
      <div className="flex flex-col gap-16">
        {down.map((s) => <Alert key={s.id} tone="bad" title={t("meet.s.stopped", { name: s.builtin ? t("meet.builtinServer") : s.name, when: s.health ? format.dateTime(s.health.since) : "" })}>{t(taking.length > 0 ? "meet.s.stoppedHint" : "meet.s.stoppedAll")}</Alert>)}
        <div className="grid gap-12 md:grid-cols-2 lg:grid-cols-4">
          <StatTile label={t("meet.tabs.servers")} value={format.number(servers.length)} note={t("meet.s.taking", { count: taking.length })} />
          <StatTile label={t("meet.s.capacity")} value={room > 0 ? format.percent(people / room) : "–"} note={t("meet.s.capacityNote", { people, room })} />
          <StatTile label={t("meet.s.onServers")} value={format.number(servers.reduce((n, s) => n + s.rooms, 0))} />
          <StatTile label={t("meet.s.failover")} value={t(taking.length > 1 ? "meet.s.ready" : "meet.s.notReady")} note={t(taking.length > 1 ? "meet.s.readyNote" : "meet.s.notReadyNote")} />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-8">
          <h2 className="text-card">{t("meet.tabs.servers")}</h2>
          <span className="flex gap-8"><ButtonLink kind="secondary" icon="sliders-horizontal" to="/meet/servers/balancing">{t("meet.balancing")}</ButtonLink>{may("create") && <Button icon="plus" onClick={() => setAdd(true)}>{t("meet.s.add")}</Button>}</span>
        </div>
        <ServerTable servers={servers} />
        {events.length > 0 && <Card title={t("meet.s.recent")}><ServerEvents events={events.slice(0, 12)} named /></Card>}
      </div>
      {add && <EditServer server={null} groups={groups} onClose={() => setAdd(false)} />}
    </>
  );
}

export function ServerTable({ servers }: { servers: Server[] }) {
  const { t, format } = useI18n();
  const speed = useSpeed();
  const none = <span className="text-muted" title={t("meet.notMeasured")}>–</span>;
  return (
    <Table label={t("meet.tabs.servers")} rows={servers} rowKey={(s) => s.id} empty={<StateMessage art={emptyList} title={t("meet.s.none")}>{t("meet.s.noneHint")}</StateMessage>} columns={[
      { key: "name", header: t("meet.server"), cell: (s) => <Link to={`/meet/servers/${s.id}`} className="flex min-w-0 items-center gap-10 font-medium hover:underline"><Icon name="server" size={18} className="text-muted" /><bdi className="truncate">{s.builtin ? t("meet.builtinServer") : s.name}</bdi></Link> },
      { key: "group", header: t("meet.group"), secondary: true, cell: (s) => <bdi>{s.group || "–"}</bdi> },
      { key: "state", header: t("meet.state"), cell: (s) => <ServerBadge server={s} /> },
      { key: "cpu", header: t("meet.cpu"), secondary: true, className: "w-150", cell: (s) => (s.health?.usage ? <Progress label={`${t("meet.cpu")}: ${format.percent(s.health.usage.cpuPct / 100)}`} value={s.health.usage.cpuPct} tone={s.health.usage.cpuPct >= 80 ? "bad" : "lav"} /> : none) },
      { key: "mem", header: t("meet.memory"), secondary: true, cell: (s) => (s.health?.usage ? format.bytes(s.health.usage.memoryBytes) : none) },
      { key: "net", header: t("meet.network"), secondary: true, cell: (s) => (s.health?.usage ? speed(s.health.usage.inBps + s.health.usage.outBps) : none) },
      { key: "rooms", header: t("meet.meetings"), secondary: true, cell: (s) => format.number(s.rooms) },
      { key: "people", header: t("meet.people"), cell: (s) => (s.health?.up ? format.number(s.health.people) : none) },
    ]} />
  );
}
